package trace

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/Dur09/agent-checkride/internal/id"
)

// Builder incrementally records a Trace. It is safe for concurrent use, so
// agents that fan out tool calls across goroutines can share one Builder.
type Builder struct {
	mu  sync.Mutex
	t   Trace
	seq int
	now func() time.Time
}

// NewBuilder starts a trace for the given agent input.
func NewBuilder(input string) *Builder { return newBuilder(input, time.Now) }

func newBuilder(input string, now func() time.Time) *Builder {
	b := &Builder{now: now}
	b.t = Trace{ID: id.New(), Input: input, Start: now()}
	return b
}

// SpanOption customizes a span at creation time.
type SpanOption func(*Span)

// WithParent nests the span under another span.
func WithParent(parentID string) SpanOption { return func(s *Span) { s.ParentID = parentID } }

// WithModel records the model name (LLM spans).
func WithModel(model string) SpanOption { return func(s *Span) { s.Model = model } }

// WithInput records the span input; non-RawMessage values are JSON-encoded.
func WithInput(v any) SpanOption { return func(s *Span) { s.Input = raw(v) } }

// WithAttr attaches a string attribute.
func WithAttr(key, val string) SpanOption {
	return func(s *Span) {
		if s.Attributes == nil {
			s.Attributes = map[string]string{}
		}
		s.Attributes[key] = val
	}
}

// Start opens a span. Spans are stored in start order.
func (b *Builder) Start(kind SpanKind, name string, opts ...SpanOption) *Handle {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	s := Span{ID: fmt.Sprintf("s%d", b.seq), Kind: kind, Name: name, Start: b.now(), Status: StatusOK}
	for _, o := range opts {
		o(&s)
	}
	b.t.Spans = append(b.t.Spans, s)
	return &Handle{b: b, idx: len(b.t.Spans) - 1, id: s.ID}
}

// Finish closes any open spans, stamps the output, and returns a snapshot.
// The Builder may continue to be used afterwards, but the snapshot is frozen.
func (b *Builder) Finish(output string) *Trace {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	t := b.t
	t.Output = output
	t.End = now
	t.Spans = append([]Span(nil), b.t.Spans...)
	for i := range t.Spans {
		if t.Spans[i].End.IsZero() {
			t.Spans[i].End = now
		}
	}
	return &t
}

// Handle refers to an open span.
type Handle struct {
	b   *Builder
	idx int
	id  string
}

// ID returns the span ID, useful for WithParent.
func (h *Handle) ID() string { return h.id }

func (h *Handle) update(fn func(*Span)) {
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	fn(&h.b.t.Spans[h.idx])
}

// SetOutput records the span output; non-RawMessage values are JSON-encoded.
func (h *Handle) SetOutput(v any) *Handle {
	h.update(func(s *Span) { s.Output = raw(v) })
	return h
}

// SetUsage records token usage.
func (h *Handle) SetUsage(u Usage) *Handle {
	h.update(func(s *Span) { s.Usage = &u })
	return h
}

// End closes the span successfully. Calling End more than once is a no-op.
func (h *Handle) End() { h.EndErr(nil) }

// EndErr closes the span, marking it failed when err is non-nil.
func (h *Handle) EndErr(err error) {
	h.update(func(s *Span) {
		if !s.End.IsZero() {
			return
		}
		s.End = h.b.now()
		if err != nil {
			s.Status = StatusError
			s.Error = err.Error()
		}
	})
}

func raw(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	if r, ok := v.(json.RawMessage); ok {
		return r
	}
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(fmt.Sprintf("<unmarshalable: %v>", err))
	}
	return b
}

type ctxKey struct{}

// NewContext returns a context carrying the Builder so instrumented code deep
// in an agent can record spans without threading the Builder through APIs.
func NewContext(ctx context.Context, b *Builder) context.Context {
	return context.WithValue(ctx, ctxKey{}, b)
}

// FromContext returns the Builder stored by NewContext, or nil.
func FromContext(ctx context.Context) *Builder {
	b, _ := ctx.Value(ctxKey{}).(*Builder)
	return b
}
