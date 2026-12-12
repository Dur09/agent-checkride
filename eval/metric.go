package eval

import (
	"context"
	"fmt"
	"time"

	"github.com/Dur09/agent-checkride/trace"
)

// Tier orders metrics by cost. Tier 1 runs first and, by default,
// short-circuits Tier 2.
type Tier int

const (
	// TierDeterministic metrics are free and fast: tool trajectory, budgets, regex.
	TierDeterministic Tier = 1
	// TierJudge metrics call an LLM (G-Eval, faithfulness, task completion…).
	TierJudge Tier = 2
)

// TestCase is what a metric sees: the golden, the captured trace and output.
type TestCase struct {
	Golden Golden
	Trace  *trace.Trace
	Output string
	Trial  int // zero-based trial index
}

// Score is a metric's verdict. Name and Tier are filled in by the runner.
type Score struct {
	Name      string
	Tier      Tier
	Passed    bool
	Value     float64 // measured value or normalized score
	Threshold float64
	Reason    string
	Skipped   bool
	Duration  time.Duration
}

// Pass builds a passing Score (Value 1).
func Pass(format string, args ...any) Score {
	return Score{Passed: true, Value: 1, Reason: fmt.Sprintf(format, args...)}
}

// Fail builds a failing Score (Value 0).
func Fail(format string, args ...any) Score {
	return Score{Passed: false, Reason: fmt.Sprintf(format, args...)}
}

// Metric evaluates one trial. Implementations must be safe for concurrent use.
type Metric interface {
	Name() string // unique, stable within a run
	Tier() Tier
	Measure(ctx context.Context, tc *TestCase) (Score, error)
}

type metricFunc struct {
	name string
	tier Tier
	fn   func(ctx context.Context, tc *TestCase) (Score, error)
}

func (m metricFunc) Name() string { return m.name }
func (m metricFunc) Tier() Tier   { return m.tier }
func (m metricFunc) Measure(ctx context.Context, tc *TestCase) (Score, error) {
	return m.fn(ctx, tc)
}

// NewMetric builds a Metric from a function.
func NewMetric(name string, tier Tier, fn func(ctx context.Context, tc *TestCase) (Score, error)) Metric {
	return metricFunc{name: name, tier: tier, fn: fn}
}
