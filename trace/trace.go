// Package trace defines the unified, framework-agnostic execution trace model
// that every agent-checkride capture mechanism (Go SDK, black-box HTTP adapter,
// transparent proxy, OTLP receiver) converts into.
//
// A Trace is a flat list of Spans. Parent/child relationships are expressed
// with Span.ParentID, so the model survives JSON round-trips and is trivial to
// diff.
package trace

import (
	"encoding/json"
	"sort"
	"time"
)

// SpanKind classifies a span.
type SpanKind string

const (
	KindAgent     SpanKind = "agent"
	KindLLM       SpanKind = "llm"
	KindTool      SpanKind = "tool"
	KindRetriever SpanKind = "retriever"
)

// Status is the outcome of a span.
type Status string

const (
	StatusOK    Status = "ok"
	StatusError Status = "error"
)

// Usage records token consumption and (optionally) cost.
type Usage struct {
	InputTokens  int     `json:"input_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd,omitempty"`
}

// TotalTokens returns input plus output tokens.
func (u Usage) TotalTokens() int { return u.InputTokens + u.OutputTokens }

// Add returns the field-wise sum of u and o.
func (u Usage) Add(o Usage) Usage {
	return Usage{
		InputTokens:  u.InputTokens + o.InputTokens,
		OutputTokens: u.OutputTokens + o.OutputTokens,
		CostUSD:      u.CostUSD + o.CostUSD,
	}
}

// Span is a single unit of work inside an agent run.
type Span struct {
	ID         string            `json:"id"`
	ParentID   string            `json:"parent_id,omitempty"`
	Kind       SpanKind          `json:"kind"`
	Name       string            `json:"name"` // tool name, retriever name, or LLM call label
	Start      time.Time         `json:"start"`
	End        time.Time         `json:"end"`
	Status     Status            `json:"status"`
	Error      string            `json:"error,omitempty"`
	Model      string            `json:"model,omitempty"` // LLM spans
	Input      json.RawMessage   `json:"input,omitempty"`
	Output     json.RawMessage   `json:"output,omitempty"`
	Usage      *Usage            `json:"usage,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// Duration returns End-Start, or zero for malformed spans.
func (s Span) Duration() time.Duration {
	if s.End.Before(s.Start) {
		return 0
	}
	return s.End.Sub(s.Start)
}

// IsStep reports whether the span counts as an agent "step": every span
// except the enclosing agent span (LLM calls, tool calls, retrievals).
func (s Span) IsStep() bool { return s.Kind != KindAgent }

// Trace is the complete record of one agent invocation.
type Trace struct {
	ID       string            `json:"id"`
	Input    string            `json:"input,omitempty"`
	Output   string            `json:"output,omitempty"`
	Start    time.Time         `json:"start,omitempty"`
	End      time.Time         `json:"end,omitempty"`
	Spans    []Span            `json:"spans"`
	Metadata map[string]string `json:"metadata,omitempty"`
}

// Duration is the wall-clock length of the trace. It uses Start/End when set
// and otherwise derives the window from the spans.
func (t *Trace) Duration() time.Duration {
	if t == nil {
		return 0
	}
	if !t.Start.IsZero() && t.End.After(t.Start) {
		return t.End.Sub(t.Start)
	}
	var first, last time.Time
	for _, s := range t.Spans {
		if s.Start.IsZero() {
			continue
		}
		if first.IsZero() || s.Start.Before(first) {
			first = s.Start
		}
		if s.End.After(last) {
			last = s.End
		}
	}
	if first.IsZero() || !last.After(first) {
		return 0
	}
	return last.Sub(first)
}

// Ordered returns a copy of the spans sorted by start time (stable, so spans
// with identical timestamps keep their recorded order).
func (t *Trace) Ordered() []Span {
	if t == nil {
		return nil
	}
	out := append([]Span(nil), t.Spans...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })
	return out
}

// Steps returns the ordered spans that count as steps (see Span.IsStep).
func (t *Trace) Steps() []Span {
	var out []Span
	for _, s := range t.Ordered() {
		if s.IsStep() {
			out = append(out, s)
		}
	}
	return out
}

// SpansOfKind returns the ordered spans of the given kind.
func (t *Trace) SpansOfKind(k SpanKind) []Span {
	var out []Span
	for _, s := range t.Ordered() {
		if s.Kind == k {
			out = append(out, s)
		}
	}
	return out
}

// ToolNames returns the tool trajectory: tool span names in start order.
func (t *Trace) ToolNames() []string {
	var out []string
	for _, s := range t.SpansOfKind(KindTool) {
		out = append(out, s.Name)
	}
	return out
}

// Usage sums the usage reported on LLM spans. Only LLM spans are counted so
// that aggregate usage attached to an enclosing agent span is never doubled.
func (t *Trace) Usage() Usage {
	var u Usage
	if t == nil {
		return u
	}
	for _, s := range t.Spans {
		if s.Kind == KindLLM && s.Usage != nil {
			u = u.Add(*s.Usage)
		}
	}
	return u
}
