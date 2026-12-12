// Package report defines the versioned RunResult schema produced by every
// agent-checkride run, plus the Exporter interface used to ship it somewhere.
//
// RunResult is the stable contract between the open-source engine and any
// downstream consumer (CI summaries, dashboards, a future commercial cloud).
// Additive changes bump the minor version; breaking changes bump the major.
package report

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
	"time"
)

// SchemaVersion is the RunResult schema version emitted by this build.
const SchemaVersion = "1.0"

// RunResult is the complete, self-describing record of one evaluation run.
type RunResult struct {
	SchemaVersion string       `json:"schema_version"`
	RunID         string       `json:"run_id"`
	StartedAt     time.Time    `json:"started_at"`
	FinishedAt    time.Time    `json:"finished_at"`
	DurationMs    float64      `json:"duration_ms"`
	Passed        bool         `json:"passed"`
	Git           GitInfo      `json:"git"`
	Agent         AgentInfo    `json:"agent"`
	Config        RunConfig    `json:"config"`
	Summary       Summary      `json:"summary"`
	Gates         []GateResult `json:"gates,omitempty"`
	Cases         []CaseResult `json:"cases"`
}

// GitInfo identifies the code under test.
type GitInfo struct {
	SHA    string `json:"sha,omitempty"`
	Branch string `json:"branch,omitempty"`
	Dirty  bool   `json:"dirty,omitempty"`
}

// AgentInfo describes the agent under test and the models it is configured to use.
type AgentInfo struct {
	Name    string      `json:"name,omitempty"`
	Version string      `json:"version,omitempty"`
	Models  []ModelInfo `json:"models,omitempty"`
}

// ModelInfo is declared model metadata (observed models appear per step).
type ModelInfo struct {
	Provider string         `json:"provider,omitempty"`
	Name     string         `json:"name"`
	Params   map[string]any `json:"params,omitempty"`
}

// RunConfig records how the run was executed, so results are reproducible.
type RunConfig struct {
	Trials         int      `json:"trials"`
	MinPasses      int      `json:"min_passes"`
	Concurrency    int      `json:"concurrency"`
	ShortCircuit   bool     `json:"short_circuit"`
	TrialTimeoutMs float64  `json:"trial_timeout_ms,omitempty"`
	Metrics        []string `json:"metrics"`
}

// Usage is aggregated token usage and cost.
type Usage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

// TotalTokens returns input plus output tokens.
func (u Usage) TotalTokens() int { return u.InputTokens + u.OutputTokens }

// Add returns the field-wise sum.
func (u Usage) Add(o Usage) Usage {
	return Usage{u.InputTokens + o.InputTokens, u.OutputTokens + o.OutputTokens, u.CostUSD + o.CostUSD}
}

// Percentiles holds latency percentiles in milliseconds.
type Percentiles struct {
	P50 float64 `json:"p50"`
	P95 float64 `json:"p95"`
	P99 float64 `json:"p99"`
}

// Summary aggregates the whole run.
type Summary struct {
	Cases        int         `json:"cases"`
	CasesPassed  int         `json:"cases_passed"`
	Trials       int         `json:"trials"`
	TrialsPassed int         `json:"trials_passed"`
	TrialErrors  int         `json:"trial_errors"`
	PassRate     float64     `json:"pass_rate"` // trials passed / trials
	LatencyMs    Percentiles `json:"latency_ms"`
	Usage        Usage       `json:"usage"`
}

// GateResult is the outcome of one run-level gate (latency, cost, regression…).
type GateResult struct {
	Name   string  `json:"name"`
	Passed bool    `json:"passed"`
	Actual float64 `json:"actual"`
	Limit  float64 `json:"limit"`
	Reason string  `json:"reason"`
}

// CaseResult aggregates all trials of one Golden.
type CaseResult struct {
	GoldenID     string        `json:"golden_id"`
	Name         string        `json:"name"`
	Input        string        `json:"input,omitempty"`
	Expected     string        `json:"expected,omitempty"`
	Tags         []string      `json:"tags,omitempty"`
	Trials       int           `json:"trials"`
	MinPasses    int           `json:"min_passes"`
	Passes       int           `json:"passes"`
	PassRate     float64       `json:"pass_rate"`
	Passed       bool          `json:"passed"`
	Latency      Percentiles   `json:"latency_ms"`
	TrialResults []TrialResult `json:"trial_results"`
}

// Finalize derives Trials, Passes, PassRate, Latency and Passed from
// TrialResults and MinPasses.
func (c *CaseResult) Finalize() {
	c.Trials = len(c.TrialResults)
	c.Passes = 0
	durs := make([]float64, 0, c.Trials)
	for _, t := range c.TrialResults {
		if t.Passed {
			c.Passes++
		}
		durs = append(durs, t.DurationMs)
	}
	c.PassRate = 0
	if c.Trials > 0 {
		c.PassRate = float64(c.Passes) / float64(c.Trials)
	}
	c.Latency = percentiles(durs)
	c.Passed = c.Trials > 0 && c.Passes >= max(c.MinPasses, 1)
}

// TrialResult is one execution of a Golden against the agent.
type TrialResult struct {
	Index          int            `json:"index"`
	Passed         bool           `json:"passed"`
	DurationMs     float64        `json:"duration_ms"`
	Error          string         `json:"error,omitempty"`
	Output         string         `json:"output,omitempty"`
	ToolTrajectory []string       `json:"tool_trajectory,omitempty"`
	Steps          []Step         `json:"steps,omitempty"`
	Usage          Usage          `json:"usage"`
	Metrics        []MetricResult `json:"metrics,omitempty"`
}

// Step is one non-agent span: an LLM call, tool call or retrieval.
type Step struct {
	SpanID    string  `json:"span_id"`
	ParentID  string  `json:"parent_id,omitempty"`
	Kind      string  `json:"kind"`
	Name      string  `json:"name"`
	Model     string  `json:"model,omitempty"`
	LatencyMs float64 `json:"latency_ms"`
	Usage     *Usage  `json:"usage,omitempty"`
	Status    string  `json:"status"`
	Error     string  `json:"error,omitempty"`
}

// MetricResult is one metric's verdict on one trial.
type MetricResult struct {
	Name       string  `json:"name"`
	Tier       int     `json:"tier"` // 1 = deterministic, 2 = LLM judge
	Passed     bool    `json:"passed"`
	Skipped    bool    `json:"skipped,omitempty"`
	Value      float64 `json:"value"`
	Threshold  float64 `json:"threshold,omitempty"`
	Reason     string  `json:"reason,omitempty"`
	DurationMs float64 `json:"duration_ms"`
}

// ComputeSummary recomputes Summary from Cases.
func (r *RunResult) ComputeSummary() {
	var s Summary
	var durs []float64
	s.Cases = len(r.Cases)
	for _, c := range r.Cases {
		if c.Passed {
			s.CasesPassed++
		}
		for _, t := range c.TrialResults {
			s.Trials++
			if t.Passed {
				s.TrialsPassed++
			}
			if t.Error != "" {
				s.TrialErrors++
			}
			durs = append(durs, t.DurationMs)
			s.Usage = s.Usage.Add(t.Usage)
		}
	}
	if s.Trials > 0 {
		s.PassRate = float64(s.TrialsPassed) / float64(s.Trials)
	}
	s.LatencyMs = percentiles(durs)
	r.Summary = s
}

// ComputePassed sets Passed: every case and every gate must pass.
func (r *RunResult) ComputePassed() {
	ok := true
	for _, c := range r.Cases {
		ok = ok && c.Passed
	}
	for _, g := range r.Gates {
		ok = ok && g.Passed
	}
	r.Passed = ok
}

// FailureReasons lists human-readable reasons for each failed trial of c.
func FailureReasons(c CaseResult) []string {
	var out []string
	for _, t := range c.TrialResults {
		if t.Passed {
			continue
		}
		if t.Error != "" {
			out = append(out, fmt.Sprintf("trial %d: error: %s", t.Index+1, t.Error))
			continue
		}
		for _, m := range t.Metrics {
			if !m.Passed && !m.Skipped {
				out = append(out, fmt.Sprintf("trial %d: %s: %s", t.Index+1, m.Name, m.Reason))
			}
		}
	}
	return out
}

// Ms converts a duration to fractional milliseconds.
func Ms(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

// WriteJSON writes the result as indented JSON.
func (r *RunResult) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

// Read decodes a RunResult and rejects unsupported major schema versions.
// Newer minor versions of the same major are accepted (unknown fields ignored).
func Read(rd io.Reader) (*RunResult, error) {
	var r RunResult
	if err := json.NewDecoder(rd).Decode(&r); err != nil {
		return nil, fmt.Errorf("report: decode: %w", err)
	}
	major, _, _ := strings.Cut(r.SchemaVersion, ".")
	wantMajor, _, _ := strings.Cut(SchemaVersion, ".")
	if major != wantMajor {
		return nil, fmt.Errorf("report: unsupported schema_version %q (this build reads %s.x)", r.SchemaVersion, wantMajor)
	}
	return &r, nil
}

func percentiles(vals []float64) Percentiles {
	if len(vals) == 0 {
		return Percentiles{}
	}
	s := append([]float64(nil), vals...)
	sort.Float64s(s)
	return Percentiles{P50: nearestRank(s, 50), P95: nearestRank(s, 95), P99: nearestRank(s, 99)}
}

// nearestRank expects s sorted ascending and non-empty.
func nearestRank(s []float64, p float64) float64 {
	idx := int(math.Ceil(p*float64(len(s))/100)) - 1
	idx = min(max(idx, 0), len(s)-1)
	return s[idx]
}
