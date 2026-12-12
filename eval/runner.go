package eval

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/Dur09/agent-checkride/internal/id"
	"github.com/Dur09/agent-checkride/report"
	"github.com/Dur09/agent-checkride/trace"
)

const maxOutputChars = 4096

type config struct {
	metrics      []Metric
	trials       int
	minPasses    int
	concurrency  int
	timeout      time.Duration
	shortCircuit bool
	exporters    []report.Exporter
	agent        report.AgentInfo
	git          *report.GitInfo
	gates        Gates
}

// Option configures a Runner.
type Option func(*config)

// WithMetrics appends metrics. They run Tier 1 first, then Tier 2.
func WithMetrics(m ...Metric) Option { return func(c *config) { c.metrics = append(c.metrics, m...) } }

// WithTrials runs each golden n times; the case passes if at least minPasses
// trials pass (Pass@k semantics for flaky agents).
func WithTrials(n, minPasses int) Option {
	return func(c *config) { c.trials, c.minPasses = n, minPasses }
}

// WithConcurrency bounds the worker pool (default 8).
func WithConcurrency(n int) Option { return func(c *config) { c.concurrency = n } }

// WithTimeout bounds each target invocation (not metrics). Zero means none.
func WithTimeout(d time.Duration) Option { return func(c *config) { c.timeout = d } }

// WithShortCircuit controls whether a failing Tier 1 metric skips Tier 2
// (default true — this is what keeps CI cheap).
func WithShortCircuit(on bool) Option { return func(c *config) { c.shortCircuit = on } }

// WithExporters registers exporters invoked after the run.
func WithExporters(e ...report.Exporter) Option {
	return func(c *config) { c.exporters = append(c.exporters, e...) }
}

// WithAgent records agent/model metadata in the report.
func WithAgent(a report.AgentInfo) Option { return func(c *config) { c.agent = a } }

// WithGit overrides git auto-detection.
func WithGit(g report.GitInfo) Option { return func(c *config) { c.git = &g } }

// WithGates sets run-level gates.
func WithGates(g Gates) Option { return func(c *config) { c.gates = g } }

// Runner executes goldens against a Target.
type Runner struct {
	target Target
	cfg    config
}

// New validates the configuration and builds a Runner.
func New(target Target, opts ...Option) (*Runner, error) {
	if target == nil {
		return nil, errors.New("eval: target is nil")
	}
	cfg := config{trials: 1, minPasses: 1, concurrency: runtime.NumCPU() * 2, shortCircuit: true}
	if cfg.concurrency < 8 {
		cfg.concurrency = 8
	}
	for _, o := range opts {
		o(&cfg)
	}
	switch {
	case cfg.trials < 1:
		return nil, fmt.Errorf("eval: trials must be >= 1, got %d", cfg.trials)
	case cfg.minPasses < 1 || cfg.minPasses > cfg.trials:
		return nil, fmt.Errorf("eval: min_passes must be in [1, %d], got %d", cfg.trials, cfg.minPasses)
	case cfg.concurrency < 1:
		return nil, fmt.Errorf("eval: concurrency must be >= 1, got %d", cfg.concurrency)
	case cfg.timeout < 0:
		return nil, errors.New("eval: timeout must be >= 0")
	}
	seen := map[string]bool{}
	for _, m := range cfg.metrics {
		if m == nil || m.Name() == "" {
			return nil, errors.New("eval: metric is nil or has an empty name")
		}
		if seen[m.Name()] {
			return nil, fmt.Errorf("eval: duplicate metric name %q", m.Name())
		}
		seen[m.Name()] = true
	}
	sort.SliceStable(cfg.metrics, func(i, j int) bool { return cfg.metrics[i].Tier() < cfg.metrics[j].Tier() })
	return &Runner{target: target, cfg: cfg}, nil
}

// Run executes every golden for the configured number of trials and returns
// the RunResult. A failing evaluation is not an error: inspect result.Passed.
//
// If ctx is cancelled, unexecuted trials are recorded as errors and the
// partial result is returned together with ctx.Err(). Exporter failures are
// returned alongside the (complete) result.
func (r *Runner) Run(ctx context.Context, goldens []Golden) (*report.RunResult, error) {
	gs, err := normalize(goldens)
	if err != nil {
		return nil, err
	}
	cfg := r.cfg
	started := time.Now()

	git := report.GitInfo{}
	if cfg.git != nil {
		git = *cfg.git
	} else {
		git = report.DetectGit(ctx)
	}

	names := make([]string, len(cfg.metrics))
	for i, m := range cfg.metrics {
		names[i] = m.Name()
	}
	res := &report.RunResult{
		SchemaVersion: report.SchemaVersion,
		RunID:         id.New(),
		StartedAt:     started,
		Git:           git,
		Agent:         cfg.agent,
		Config: report.RunConfig{
			Trials: cfg.trials, MinPasses: cfg.minPasses, Concurrency: cfg.concurrency,
			ShortCircuit: cfg.shortCircuit, TrialTimeoutMs: report.Ms(cfg.timeout), Metrics: names,
		},
	}

	// Each (golden, trial) slot is written by exactly one goroutine.
	trials := make([][]report.TrialResult, len(gs))
	for i := range trials {
		trials[i] = make([]report.TrialResult, cfg.trials)
	}
	type job struct{ g, t int }
	jobs := make(chan job)
	var wg sync.WaitGroup
	for range min(cfg.concurrency, len(gs)*cfg.trials) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				trials[j.g][j.t] = r.runTrial(ctx, gs[j.g], j.t)
			}
		}()
	}
	// After cancellation runTrial returns immediately, so draining is cheap.
	for g := range gs {
		for t := 0; t < cfg.trials; t++ {
			jobs <- job{g, t}
		}
	}
	close(jobs)
	wg.Wait()

	for i, g := range gs {
		cr := report.CaseResult{
			GoldenID: g.ID, Name: g.DisplayName(), Input: g.Input, Expected: g.Expected, Tags: g.Tags,
			MinPasses: cfg.minPasses, TrialResults: trials[i],
		}
		cr.Finalize()
		res.Cases = append(res.Cases, cr)
	}
	res.FinishedAt = time.Now()
	res.DurationMs = report.Ms(res.FinishedAt.Sub(started))
	res.ComputeSummary()
	res.Gates = cfg.gates.Evaluate(res.Summary)
	res.ComputePassed()

	var exportErr error
	if len(cfg.exporters) > 0 {
		// Exporters must still run when the run itself was cancelled.
		exportErr = report.Multi(cfg.exporters).Export(context.WithoutCancel(ctx), res)
	}
	return res, errors.Join(ctx.Err(), exportErr)
}

func normalize(in []Golden) ([]Golden, error) {
	if len(in) == 0 {
		return nil, errors.New("eval: no goldens to run")
	}
	out := append([]Golden(nil), in...)
	seen := make(map[string]bool, len(out))
	for i := range out {
		if out[i].ID == "" {
			out[i].ID = fmt.Sprintf("golden-%d", i+1)
		}
		if seen[out[i].ID] {
			return nil, fmt.Errorf("eval: duplicate golden id %q", out[i].ID)
		}
		seen[out[i].ID] = true
	}
	return out, nil
}

func (r *Runner) runTrial(ctx context.Context, g Golden, idx int) (tr report.TrialResult) {
	tr.Index = idx
	if err := ctx.Err(); err != nil {
		tr.Error = "not executed: " + err.Error()
		return tr
	}

	start := time.Now()
	t, err := r.invoke(ctx, g)
	tr.DurationMs = report.Ms(time.Since(start))
	if t != nil {
		fillFromTrace(&tr, t)
	}
	if err != nil {
		tr.Error = err.Error()
		return tr
	}
	if t == nil {
		tr.Error = "target returned a nil trace"
		return tr
	}

	tc := &TestCase{Golden: g, Trace: t, Output: t.Output, Trial: idx}
	tr.Metrics = r.score(ctx, tc)
	tr.Passed = true
	for _, m := range tr.Metrics {
		if !m.Skipped && !m.Passed {
			tr.Passed = false
		}
	}
	return tr
}

func (r *Runner) invoke(ctx context.Context, g Golden) (t *trace.Trace, err error) {
	if r.cfg.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, r.cfg.timeout)
		defer cancel()
	}
	defer func() {
		if p := recover(); p != nil {
			t, err = nil, fmt.Errorf("target panicked: %v", p)
		}
	}()
	return r.target.Invoke(ctx, g)
}

// score runs Tier 1 metrics (all of them, so every reason is reported), then
// Tier 2 unless short-circuited.
func (r *Runner) score(ctx context.Context, tc *TestCase) []report.MetricResult {
	out := make([]report.MetricResult, 0, len(r.cfg.metrics))
	tier1Failed := false
	for _, m := range r.cfg.metrics {
		if r.cfg.shortCircuit && tier1Failed && m.Tier() > TierDeterministic {
			out = append(out, report.MetricResult{
				Name: m.Name(), Tier: int(m.Tier()), Skipped: true,
				Reason: "skipped: a tier 1 (deterministic) metric failed",
			})
			continue
		}
		s := measure(ctx, m, tc)
		if m.Tier() <= TierDeterministic && !s.Passed {
			tier1Failed = true
		}
		out = append(out, report.MetricResult{
			Name: s.Name, Tier: int(s.Tier), Passed: s.Passed, Skipped: s.Skipped, Value: s.Value,
			Threshold: s.Threshold, Reason: s.Reason, DurationMs: report.Ms(s.Duration),
		})
	}
	return out
}

func measure(ctx context.Context, m Metric, tc *TestCase) (s Score) {
	start := time.Now()
	defer func() {
		if p := recover(); p != nil {
			s = Score{Reason: fmt.Sprintf("metric panicked: %v", p)}
		}
		s.Name, s.Tier, s.Duration = m.Name(), m.Tier(), time.Since(start)
	}()
	var err error
	s, err = m.Measure(ctx, tc)
	if err != nil {
		s = Score{Reason: "metric error: " + err.Error()}
	}
	return s
}

func fillFromTrace(tr *report.TrialResult, t *trace.Trace) {
	tr.Output = truncate(t.Output)
	tr.ToolTrajectory = t.ToolNames()
	for _, s := range t.Steps() {
		st := report.Step{
			SpanID: s.ID, ParentID: s.ParentID, Kind: string(s.Kind), Name: s.Name, Model: s.Model,
			LatencyMs: report.Ms(s.Duration()), Status: string(s.Status), Error: s.Error,
		}
		if s.Usage != nil {
			st.Usage = &report.Usage{InputTokens: s.Usage.InputTokens, OutputTokens: s.Usage.OutputTokens, CostUSD: s.Usage.CostUSD}
		}
		tr.Steps = append(tr.Steps, st)
	}
	u := t.Usage()
	tr.Usage = report.Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, CostUSD: u.CostUSD}
}

func truncate(s string) string {
	r := []rune(s)
	if len(r) <= maxOutputChars {
		return s
	}
	return string(r[:maxOutputChars]) + "…"
}
