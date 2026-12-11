package trace

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
)

func fakeClock() func() time.Time {
	t := time.Unix(1_700_000_000, 0)
	return func() time.Time { t = t.Add(10 * time.Millisecond); return t }
}

func TestBuilderRecordsOrderedSpans(t *testing.T) {
	b := newBuilder("hello", fakeClock())

	llm := b.Start(KindLLM, "plan", WithModel("m1"))
	llm.SetUsage(Usage{InputTokens: 100, OutputTokens: 20, CostUSD: 0.01}).End()

	tool := b.Start(KindTool, "search", WithParent(llm.ID()), WithInput(map[string]string{"q": "go"}), WithAttr("k", "v"))
	tool.SetOutput("result").EndErr(errors.New("boom"))
	tool.End() // idempotent: must not clear the error

	tr := b.Finish("answer")

	if tr.Output != "answer" || tr.Input != "hello" {
		t.Fatalf("input/output not recorded: %+v", tr)
	}
	if got := tr.ToolNames(); !slices.Equal(got, []string{"search"}) {
		t.Fatalf("ToolNames = %v", got)
	}
	if n := len(tr.Steps()); n != 2 {
		t.Fatalf("Steps = %d, want 2", n)
	}
	if u := tr.Usage(); u.TotalTokens() != 120 || u.CostUSD != 0.01 {
		t.Fatalf("Usage = %+v", u)
	}
	s := tr.Spans[1]
	if s.Status != StatusError || s.Error != "boom" || s.ParentID != llm.ID() || s.Attributes["k"] != "v" {
		t.Fatalf("tool span wrong: %+v", s)
	}
	if string(s.Input) != `{"q":"go"}` || string(s.Output) != `"result"` {
		t.Fatalf("payloads wrong: %s / %s", s.Input, s.Output)
	}
	for _, sp := range tr.Spans {
		if sp.Duration() != 10*time.Millisecond {
			t.Fatalf("span %s duration = %s", sp.ID, sp.Duration())
		}
	}
	if d := tr.Duration(); d != 50*time.Millisecond {
		t.Fatalf("trace duration = %s, want 50ms", d)
	}
}

func TestFinishClosesOpenSpans(t *testing.T) {
	b := newBuilder("", fakeClock())
	b.Start(KindTool, "never-ended")
	tr := b.Finish("")
	if tr.Spans[0].End.IsZero() {
		t.Fatal("open span was not closed by Finish")
	}
}

func TestUsageIgnoresNonLLMSpans(t *testing.T) {
	tr := &Trace{Spans: []Span{
		{Kind: KindAgent, Usage: &Usage{InputTokens: 999}},
		{Kind: KindLLM, Usage: &Usage{InputTokens: 5, OutputTokens: 5}},
	}}
	if got := tr.Usage().TotalTokens(); got != 10 {
		t.Fatalf("got %d tokens, want 10 (agent span must not double count)", got)
	}
}

func TestNilTraceIsSafe(t *testing.T) {
	var tr *Trace
	if tr.Duration() != 0 || tr.ToolNames() != nil || tr.Usage().TotalTokens() != 0 {
		t.Fatal("nil trace should behave as empty")
	}
}

func TestJSONRoundTrip(t *testing.T) {
	b := newBuilder("q", fakeClock())
	b.Start(KindTool, "calc", WithInput(42)).End()
	data, err := json.Marshal(b.Finish("a"))
	if err != nil {
		t.Fatal(err)
	}
	var back Trace
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(back.ToolNames(), []string{"calc"}) || back.Output != "a" {
		t.Fatalf("round trip lost data: %+v", back)
	}
}

func TestContextHelpers(t *testing.T) {
	if FromContext(context.Background()) != nil {
		t.Fatal("expected nil builder on bare context")
	}
	b := NewBuilder("x")
	if FromContext(NewContext(context.Background(), b)) != b {
		t.Fatal("builder not recovered from context")
	}
}

func TestBuilderConcurrent(t *testing.T) {
	b := NewBuilder("x")
	done := make(chan struct{})
	for i := 0; i < 20; i++ {
		go func() { b.Start(KindTool, "t").End(); done <- struct{}{} }()
	}
	for i := 0; i < 20; i++ {
		<-done
	}
	if n := len(b.Finish("").Spans); n != 20 {
		t.Fatalf("got %d spans, want 20", n)
	}
}
