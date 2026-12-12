package eval_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Dur09/agent-checkride/assert"
	"github.com/Dur09/agent-checkride/eval"
	"github.com/Dur09/agent-checkride/report"
	"github.com/Dur09/agent-checkride/trace"
)

var gitStub = eval.WithGit(report.GitInfo{SHA: "deadbeef", Branch: "main"})

func okTarget() eval.Target {
	return eval.TargetFunc(func(ctx context.Context, g eval.Golden) (*trace.Trace, error) {
		return mkTrace("done: "+g.Input, "search", "answer"), nil
	})
}

func mustRunner(t *testing.T, tg eval.Target, opts ...eval.Option) *eval.Runner {
	t.Helper()
	r, err := eval.New(tg, append([]eval.Option{gitStub}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRunnerHappyPath(t *testing.T) {
	r := mustRunner(t, okTarget(),
		eval.WithMetrics(assert.CalledTool("search"), assert.MaxSteps(5)),
		eval.WithAgent(report.AgentInfo{Name: "demo", Models: []report.ModelInfo{{Provider: "x", Name: "test-model"}}}))
	res, err := r.Run(context.Background(), []eval.Golden{{ID: "a", Input: "x"}, {ID: "b", Name: "Bee", Input: "y"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Passed || len(res.Cases) != 2 || res.SchemaVersion != "1.0" || res.Git.SHA != "deadbeef" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.Cases[1].Name != "Bee" || res.Agent.Name != "demo" {
		t.Fatalf("metadata lost: %+v", res.Cases[1])
	}
	tr := res.Cases[0].TrialResults[0]
	if tr.Output != "done: x" || len(tr.Steps) != 3 || strings.Join(tr.ToolTrajectory, ",") != "search,answer" {
		t.Fatalf("trial capture wrong: %+v", tr)
	}
	if tr.Steps[0].Model != "test-model" || tr.Steps[0].Usage == nil || tr.Steps[0].LatencyMs != 10 {
		t.Fatalf("step capture wrong: %+v", tr.Steps[0])
	}
	if res.Summary.Usage.TotalTokens() != 240 || res.Summary.Trials != 2 || res.RunID == "" {
		t.Fatalf("summary wrong: %+v", res.Summary)
	}
	if got := res.Config.Metrics; len(got) != 2 {
		t.Fatalf("config metrics = %v", got)
	}
}

func flaky() eval.Target {
	var calls atomic.Int32
	return eval.TargetFunc(func(ctx context.Context, g eval.Golden) (*trace.Trace, error) {
		if calls.Add(1)%3 == 0 { // exactly one of every three calls misbehaves
			return mkTrace("bad"), nil
		}
		return mkTrace("good", "search"), nil
	})
}

func TestPassAtKRunner(t *testing.T) {
	g := []eval.Golden{{ID: "flaky", Input: "x"}}
	metrics := eval.WithMetrics(assert.CalledTool("search"))

	res, _ := mustRunner(t, flaky(), metrics, eval.WithTrials(3, 2), eval.WithConcurrency(1)).Run(context.Background(), g)
	c := res.Cases[0]
	if !c.Passed || c.Passes != 2 || c.Trials != 3 || !res.Passed {
		t.Fatalf("2/3 with min_passes=2 must pass: %+v", c)
	}
	if math.Abs(c.PassRate-2.0/3) > 1e-9 {
		t.Fatalf("pass rate = %v", c.PassRate)
	}

	res, _ = mustRunner(t, flaky(), metrics, eval.WithTrials(3, 3), eval.WithConcurrency(1)).Run(context.Background(), g)
	if res.Cases[0].Passed || res.Passed {
		t.Fatal("2/3 with min_passes=3 must fail")
	}
	if reasons := report.FailureReasons(res.Cases[0]); len(reasons) != 1 || !strings.Contains(reasons[0], "never called") {
		t.Fatalf("reasons = %q", reasons)
	}
}

func TestTierShortCircuit(t *testing.T) {
	var judgeCalls atomic.Int32
	judge := eval.NewMetric("judge", eval.TierJudge, func(context.Context, *eval.TestCase) (eval.Score, error) {
		judgeCalls.Add(1)
		return eval.Pass("looks good"), nil
	})
	run := func(tg eval.Target, opts ...eval.Option) *report.RunResult {
		t.Helper()
		// judge is registered FIRST to prove the runner orders by tier.
		opts = append([]eval.Option{eval.WithMetrics(judge, assert.CalledTool("search"))}, opts...)
		res, err := mustRunner(t, tg, opts...).Run(context.Background(), []eval.Golden{{ID: "a", Input: "x"}})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	bad := eval.TargetFunc(func(context.Context, eval.Golden) (*trace.Trace, error) { return mkTrace("no tools"), nil })

	res := run(bad)
	if judgeCalls.Load() != 0 {
		t.Fatal("tier 2 must not run when tier 1 fails")
	}
	ms := res.Cases[0].TrialResults[0].Metrics
	if ms[0].Name != "called_tool(search)" || ms[1].Name != "judge" || !ms[1].Skipped || res.Passed {
		t.Fatalf("metrics = %+v", ms)
	}

	run(bad, eval.WithShortCircuit(false))
	if judgeCalls.Load() != 1 {
		t.Fatal("tier 2 must run when short-circuit is disabled")
	}

	if res = run(okTarget()); !res.Passed || judgeCalls.Load() != 2 {
		t.Fatalf("tier 2 must run when tier 1 passes (calls=%d, passed=%v)", judgeCalls.Load(), res.Passed)
	}
}

func TestTrialFailureModes(t *testing.T) {
	tests := []struct {
		name   string
		target eval.TargetFunc
		opts   []eval.Option
		want   string
	}{
		{"error", func(context.Context, eval.Golden) (*trace.Trace, error) { return nil, errors.New("upstream 503") }, nil, "upstream 503"},
		{"panic", func(context.Context, eval.Golden) (*trace.Trace, error) { panic("kaboom") }, nil, "panicked: kaboom"},
		{"nil trace", func(context.Context, eval.Golden) (*trace.Trace, error) { return nil, nil }, nil, "nil trace"},
		{"timeout", func(ctx context.Context, _ eval.Golden) (*trace.Trace, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		}, []eval.Option{eval.WithTimeout(20 * time.Millisecond)}, "deadline exceeded"},
		{"partial trace kept", func(context.Context, eval.Golden) (*trace.Trace, error) {
			return mkTrace("half", "search"), errors.New("stream cut")
		}, nil, "stream cut"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res, err := mustRunner(t, tc.target, tc.opts...).Run(context.Background(), []eval.Golden{{ID: "a", Input: "x"}})
			if err != nil {
				t.Fatal(err)
			}
			tr := res.Cases[0].TrialResults[0]
			if tr.Passed || res.Passed || !strings.Contains(tr.Error, tc.want) || res.Summary.TrialErrors != 1 {
				t.Fatalf("trial = %+v", tr)
			}
			if tc.name == "partial trace kept" && len(tr.ToolTrajectory) != 1 {
				t.Fatal("partial trace should still be recorded")
			}
		})
	}
}

func TestMetricErrorAndPanicFailTheTrial(t *testing.T) {
	errM := eval.NewMetric("err", eval.TierDeterministic, func(context.Context, *eval.TestCase) (eval.Score, error) {
		return eval.Score{}, errors.New("judge unreachable")
	})
	panicM := eval.NewMetric("pan", eval.TierDeterministic, func(context.Context, *eval.TestCase) (eval.Score, error) { panic("x") })
	res, _ := mustRunner(t, okTarget(), eval.WithMetrics(errM, panicM)).Run(context.Background(), []eval.Golden{{ID: "a", Input: "x"}})
	ms := res.Cases[0].TrialResults[0].Metrics
	if res.Passed || !strings.Contains(ms[0].Reason, "judge unreachable") || !strings.Contains(ms[1].Reason, "panicked") {
		t.Fatalf("metrics = %+v", ms)
	}
}

func TestGates(t *testing.T) {
	g := []eval.Golden{{ID: "a", Input: "x"}}
	run := func(gates eval.Gates) *report.RunResult {
		res, err := mustRunner(t, okTarget(), eval.WithGates(gates)).Run(context.Background(), g)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	if res := run(eval.Gates{MaxTotalTokens: 100}); res.Passed || res.Gates[0].Name != "max_total_tokens" || res.Gates[0].Actual != 120 {
		t.Fatalf("token gate: %+v", res.Gates)
	}
	if res := run(eval.Gates{MaxTotalTokens: 120, MinPassRate: 1, MaxP99: time.Minute}); !res.Passed || len(res.Gates) != 3 {
		t.Fatalf("satisfied gates should pass: %+v", res.Gates)
	}

	base := &report.RunResult{Summary: report.Summary{Usage: report.Usage{InputTokens: 80, OutputTokens: 20}}} // 100 tokens
	if res := run(eval.Gates{Baseline: base, MaxRegression: 0.1}); res.Passed || res.Gates[0].Name != "regression.total_tokens" {
		t.Fatalf("+20%% tokens vs +10%% allowance must fail: %+v", res.Gates)
	}
	if res := run(eval.Gates{Baseline: base, MaxRegression: 0.5}); !res.Passed {
		t.Fatalf("+20%% tokens vs +50%% allowance must pass: %+v", res.Gates)
	}
}

func TestMinPassRateGate(t *testing.T) {
	tg := eval.TargetFunc(func(_ context.Context, g eval.Golden) (*trace.Trace, error) {
		if g.ID == "bad" {
			return mkTrace("x"), nil
		}
		return mkTrace("x", "search"), nil
	})
	r := mustRunner(t, tg, eval.WithMetrics(assert.CalledTool("search")), eval.WithGates(eval.Gates{MinPassRate: 0.9}))
	res, _ := r.Run(context.Background(), []eval.Golden{{ID: "ok", Input: "1"}, {ID: "bad", Input: "2"}})
	if res.Passed || res.Gates[0].Passed || res.Summary.PassRate != 0.5 {
		t.Fatalf("gates=%+v summary=%+v", res.Gates, res.Summary)
	}
}

func TestCancelledContextReturnsPartialResult(t *testing.T) {
	var calls atomic.Int32
	tg := eval.TargetFunc(func(context.Context, eval.Golden) (*trace.Trace, error) { calls.Add(1); return mkTrace("x"), nil })
	var exported atomic.Bool
	exp := report.ExporterFunc(func(ctx context.Context, _ *report.RunResult) error {
		if ctx.Err() != nil {
			t.Error("exporters must not inherit the cancelled context")
		}
		exported.Store(true)
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := mustRunner(t, tg, eval.WithTrials(2, 1), eval.WithExporters(exp)).Run(ctx, []eval.Golden{{ID: "a", Input: "x"}})
	if !errors.Is(err, context.Canceled) || res == nil || res.Passed || calls.Load() != 0 || !exported.Load() {
		t.Fatalf("err=%v res=%v calls=%d exported=%v", err, res != nil, calls.Load(), exported.Load())
	}
	if !strings.Contains(res.Cases[0].TrialResults[1].Error, "not executed") {
		t.Fatalf("trial = %+v", res.Cases[0].TrialResults[1])
	}
}

func TestConcurrencyIsBounded(t *testing.T) {
	const limit = 4
	var inflight, peak, total atomic.Int32
	tg := eval.TargetFunc(func(context.Context, eval.Golden) (*trace.Trace, error) {
		n := inflight.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(2 * time.Millisecond)
		inflight.Add(-1)
		total.Add(1)
		return mkTrace("x", "search"), nil
	})
	goldens := make([]eval.Golden, 40)
	for i := range goldens {
		goldens[i] = eval.Golden{ID: fmt.Sprintf("g%d", i), Input: "x"}
	}
	res, err := mustRunner(t, tg, eval.WithConcurrency(limit), eval.WithTrials(3, 1),
		eval.WithMetrics(assert.CalledTool("search"))).Run(context.Background(), goldens)
	if err != nil || !res.Passed || total.Load() != 120 {
		t.Fatalf("err=%v passed=%v total=%d", err, res != nil && res.Passed, total.Load())
	}
	if p := peak.Load(); p > limit || p < 2 {
		t.Fatalf("peak concurrency = %d, want 2..%d", p, limit)
	}
}

func TestExportersRun(t *testing.T) {
	var got *report.RunResult
	boom := errors.New("export failed")
	r := mustRunner(t, okTarget(), eval.WithExporters(
		report.ExporterFunc(func(_ context.Context, r *report.RunResult) error { got = r; return nil }),
		report.ExporterFunc(func(context.Context, *report.RunResult) error { return boom }),
	))
	res, err := r.Run(context.Background(), []eval.Golden{{ID: "a", Input: "x"}})
	if !errors.Is(err, boom) || got != res || res == nil {
		t.Fatalf("err=%v: result must be returned and every exporter invoked", err)
	}
}

func TestConfigAndDatasetValidation(t *testing.T) {
	if _, err := eval.New(nil); err == nil {
		t.Error("nil target accepted")
	}
	bad := map[string]eval.Option{
		"zero trials":      eval.WithTrials(0, 0),
		"min > trials":     eval.WithTrials(3, 4),
		"zero min":         eval.WithTrials(3, 0),
		"zero workers":     eval.WithConcurrency(0),
		"negative timout":  eval.WithTimeout(-1),
		"duplicate metric": eval.WithMetrics(assert.CalledTool("a"), assert.CalledTool("a")),
	}
	for name, opt := range bad {
		if _, err := eval.New(okTarget(), opt); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}

	r := mustRunner(t, okTarget())
	if _, err := r.Run(context.Background(), nil); err == nil {
		t.Error("empty dataset accepted")
	}
	if _, err := r.Run(context.Background(), []eval.Golden{{ID: "a"}, {ID: "a"}}); err == nil {
		t.Error("duplicate golden ids accepted")
	}
	res, err := r.Run(context.Background(), []eval.Golden{{Input: "x"}, {Input: "y"}})
	if err != nil || res.Cases[0].GoldenID != "golden-1" || res.Cases[1].GoldenID != "golden-2" {
		t.Fatalf("auto ids: %v %+v", err, res)
	}
}

func TestLoadGoldens(t *testing.T) {
	in := `{"id":"a","input":"hi","expected_tools":["search"],"tags":["smoke"]}
{"id":"b","name":"Bee","input":"yo","metadata":{"n":1}}
`
	gs, err := eval.LoadGoldens(strings.NewReader(in))
	if err != nil || len(gs) != 2 || gs[0].ExpectedTools[0] != "search" || gs[1].DisplayName() != "Bee" || gs[0].DisplayName() != "a" {
		t.Fatalf("gs=%+v err=%v", gs, err)
	}
	if _, err := eval.LoadGoldens(strings.NewReader(`{"id":"a","inptu":"typo"}`)); err == nil || !strings.Contains(err.Error(), "record 1") {
		t.Fatalf("unknown fields must be rejected with a record number, got %v", err)
	}
}

func TestPassAtK(t *testing.T) {
	cases := []struct {
		n, c, k int
		want    float64
	}{
		{5, 2, 1, 0.4}, // pass@1 == c/n
		{5, 0, 3, 0},
		{5, 5, 2, 1},
		{5, 4, 2, 1}, // n-c < k: at least one pass guaranteed
		{4, 2, 2, 1 - 1.0/6},
		{3, 1, 4, 0}, // invalid: k > n
	}
	for _, c := range cases {
		if got := eval.PassAtK(c.n, c.c, c.k); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("PassAtK(%d,%d,%d) = %v, want %v", c.n, c.c, c.k, got, c.want)
		}
	}
}
