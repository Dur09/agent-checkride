package eval

import (
	"fmt"
	"time"

	"github.com/Dur09/agent-checkride/report"
)

// Gates are run-level quality bars. Zero values disable a gate.
type Gates struct {
	MinPassRate    float64       // minimum fraction of trials that must pass (0-1)
	MaxP50         time.Duration // trial latency ceilings
	MaxP95         time.Duration
	MaxP99         time.Duration
	MaxTotalTokens int
	MaxCostUSD     float64

	// Baseline regression gating: when Baseline is set and MaxRegression > 0
	// (0.2 = +20%), p50/p95/p99 latency, total tokens and cost may not exceed
	// the baseline's by more than that fraction. Baseline metrics that are
	// zero are skipped.
	Baseline      *report.RunResult
	MaxRegression float64
}

// Evaluate checks the summary against the configured gates.
func (g Gates) Evaluate(s report.Summary) []report.GateResult {
	var out []report.GateResult
	upper := func(name string, actual, limit float64) {
		ok := actual <= limit
		reason := fmt.Sprintf("%.4g <= %.4g", actual, limit)
		if !ok {
			reason = fmt.Sprintf("%.4g exceeds limit %.4g", actual, limit)
		}
		out = append(out, report.GateResult{Name: name, Passed: ok, Actual: actual, Limit: limit, Reason: reason})
	}

	if g.MinPassRate > 0 {
		ok := s.PassRate >= g.MinPassRate
		reason := fmt.Sprintf("pass rate %.3f >= %.3f", s.PassRate, g.MinPassRate)
		if !ok {
			reason = fmt.Sprintf("pass rate %.3f below minimum %.3f", s.PassRate, g.MinPassRate)
		}
		out = append(out, report.GateResult{Name: "min_pass_rate", Passed: ok, Actual: s.PassRate, Limit: g.MinPassRate, Reason: reason})
	}
	if g.MaxP50 > 0 {
		upper("max_p50_ms", s.LatencyMs.P50, report.Ms(g.MaxP50))
	}
	if g.MaxP95 > 0 {
		upper("max_p95_ms", s.LatencyMs.P95, report.Ms(g.MaxP95))
	}
	if g.MaxP99 > 0 {
		upper("max_p99_ms", s.LatencyMs.P99, report.Ms(g.MaxP99))
	}
	if g.MaxTotalTokens > 0 {
		upper("max_total_tokens", float64(s.Usage.TotalTokens()), float64(g.MaxTotalTokens))
	}
	if g.MaxCostUSD > 0 {
		upper("max_cost_usd", s.Usage.CostUSD, g.MaxCostUSD)
	}

	if g.Baseline != nil && g.MaxRegression > 0 {
		b := g.Baseline.Summary
		regress := func(name string, base, actual float64) {
			if base > 0 {
				upper("regression."+name, actual, base*(1+g.MaxRegression))
			}
		}
		regress("p50_ms", b.LatencyMs.P50, s.LatencyMs.P50)
		regress("p95_ms", b.LatencyMs.P95, s.LatencyMs.P95)
		regress("p99_ms", b.LatencyMs.P99, s.LatencyMs.P99)
		regress("total_tokens", float64(b.Usage.TotalTokens()), float64(s.Usage.TotalTokens()))
		regress("cost_usd", b.Usage.CostUSD, s.Usage.CostUSD)
	}
	return out
}
