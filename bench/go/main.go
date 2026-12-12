// Command bench is the agent-checkride side of the DeepEval comparison harness.
// It prints one JSON object per invocation; bench/run.py orchestrates runs.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/Dur09/agent-checkride/assert"
	"github.com/Dur09/agent-checkride/eval"
	"github.com/Dur09/agent-checkride/report"
	"github.com/Dur09/agent-checkride/trace"
)

type row struct {
	ID       string   `json:"id"`
	Input    string   `json:"input"`
	Expected []string `json:"expected"`
	Called   []string `json:"called"`
	Category string   `json:"category"`
}

var epoch = time.Unix(1_700_000_000, 0)

func load(path string, n int) []row {
	f, err := os.Open(path)
	if err != nil {
		fatal(err)
	}
	defer f.Close()
	var rows []row
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() && (n <= 0 || len(rows) < n) {
		var r row
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			fatal(err)
		}
		rows = append(rows, r)
	}
	return rows
}

func fatal(err error) { fmt.Fprintln(os.Stderr, "bench:", err); os.Exit(1) }

func metricFor(mode string) eval.Metric {
	switch mode {
	case "exact":
		return assert.ExpectedTools(assert.MatchExact)
	case "inorder":
		return assert.ExpectedTools(assert.MatchInOrder)
	case "anyorder":
		return assert.ExpectedTools(assert.MatchAnyOrder)
	}
	fatal(fmt.Errorf("unknown mode %q", mode))
	return nil
}

func traceFor(called []string) *trace.Trace {
	t := &trace.Trace{Spans: make([]trace.Span, len(called))}
	for i, n := range called {
		t.Spans[i] = trace.Span{ID: fmt.Sprint(i), Kind: trace.KindTool, Name: n,
			Start: epoch.Add(time.Duration(i) * time.Millisecond), End: epoch.Add(time.Duration(i+1) * time.Millisecond)}
	}
	return t
}

func goldens(rows []row) []eval.Golden {
	gs := make([]eval.Golden, len(rows))
	for i, r := range rows {
		gs[i] = eval.Golden{ID: r.ID, Input: r.Input, ExpectedTools: r.Expected}
	}
	return gs
}

// runner builds a Runner whose target replays the recorded tool calls,
// optionally sleeping to simulate agent latency.
func runner(rows []row, mode string, workers int, latency time.Duration) *eval.Runner {
	byID := make(map[string][]string, len(rows))
	for _, r := range rows {
		byID[r.ID] = r.Called
	}
	tg := eval.TargetFunc(func(ctx context.Context, g eval.Golden) (*trace.Trace, error) {
		if latency > 0 {
			select {
			case <-time.After(latency):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return traceFor(byID[g.ID]), nil
	})
	r, err := eval.New(tg, eval.WithMetrics(metricFor(mode)), eval.WithConcurrency(workers), eval.WithGit(report.GitInfo{}))
	if err != nil {
		fatal(err)
	}
	return r
}

// vmhwmMB returns this process's peak resident set (VmHWM) in MB, or 0 if
// /proc is unavailable. Unlike wait4's ru_maxrss it is not inflated by the
// parent's memory at fork time.
func vmhwmMB() float64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "VmHWM:") {
			var kb float64
			fmt.Sscanf(strings.TrimPrefix(line, "VmHWM:"), "%f", &kb)
			return kb / 1024
		}
	}
	return 0
}

func out(v map[string]any) {
	v["vmhwm_mb"] = vmhwmMB()
	v["impl"] = "agent-checkride"
	v["go"] = runtime.Version()
	json.NewEncoder(os.Stdout).Encode(v)
}

func main() {
	if len(os.Args) < 2 {
		fatal(fmt.Errorf("usage: bench <parity|metric|e2e|latency|cold> [flags]"))
	}
	cmd := os.Args[1]
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	data := fs.String("data", "cases.jsonl", "dataset path")
	n := fs.Int("n", 10000, "number of cases")
	reps := fs.Int("reps", 5, "repetitions")
	mode := fs.String("mode", "exact", "exact|inorder|anyorder")
	workers := fs.Int("workers", 1, "runner concurrency")
	lat := fs.Duration("latency", 0, "simulated agent latency per call")
	fs.Parse(os.Args[2:])
	rows := load(*data, *n)
	ctx := context.Background()

	switch cmd {
	case "parity":
		res, err := runner(rows, *mode, 1, 0).Run(ctx, goldens(rows))
		if err != nil {
			fatal(err)
		}
		v := make([]bool, len(res.Cases))
		for i, c := range res.Cases {
			v[i] = c.Passed
		}
		out(map[string]any{"scenario": "parity", "mode": *mode, "n": len(rows), "verdicts": v})

	case "metric": // metric.Measure only, inputs pre-built
		m := metricFor(*mode)
		tcs := make([]*eval.TestCase, len(rows))
		for i, r := range rows {
			tcs[i] = &eval.TestCase{Golden: eval.Golden{ExpectedTools: r.Expected}, Trace: traceFor(r.Called)}
		}
		times := make([]float64, 0, *reps)
		sink := 0
		for rep := 0; rep < *reps+1; rep++ { // first rep is warm-up
			start := time.Now()
			for _, tc := range tcs {
				s, _ := m.Measure(ctx, tc)
				if s.Passed {
					sink++
				}
			}
			if rep > 0 {
				times = append(times, ms(time.Since(start)))
			}
		}
		out(map[string]any{"scenario": "metric", "mode": *mode, "n": len(rows), "reps_ms": times, "sink": sink})

	case "e2e", "cold": // construction + framework + metric
		times := make([]float64, 0, *reps)
		var allocs []float64
		for rep := 0; rep < *reps; rep++ {
			var m0, m1 runtime.MemStats
			runtime.ReadMemStats(&m0)
			start := time.Now()
			r := runner(rows, *mode, *workers, 0)
			res, err := r.Run(ctx, goldens(rows))
			if err != nil {
				fatal(err)
			}
			d := time.Since(start)
			runtime.ReadMemStats(&m1)
			_ = res
			times = append(times, ms(d))
			allocs = append(allocs, float64(m1.TotalAlloc-m0.TotalAlloc)/1e6)
		}
		out(map[string]any{"scenario": cmd, "mode": *mode, "n": len(rows), "reps_ms": times, "alloc_mb": allocs})

	case "latency":
		times := make([]float64, 0, *reps)
		for rep := 0; rep < *reps; rep++ {
			start := time.Now()
			if _, err := runner(rows, *mode, *workers, *lat).Run(ctx, goldens(rows)); err != nil {
				fatal(err)
			}
			times = append(times, ms(time.Since(start)))
		}
		sort.Float64s(times)
		out(map[string]any{"scenario": "latency", "mode": *mode, "n": len(rows), "workers": *workers,
			"latency_ms": ms(*lat), "reps_ms": times})
	default:
		fatal(fmt.Errorf("unknown command %q", cmd))
	}
}

func ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
