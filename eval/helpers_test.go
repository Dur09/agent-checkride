package eval_test

import (
	"fmt"
	"time"

	"github.com/Dur09/agent-checkride/trace"
)

// mkTrace builds a deterministic trace: one LLM call (100 in / 20 out tokens)
// followed by one 5ms span per tool.
func mkTrace(output string, tools ...string) *trace.Trace {
	at := time.Unix(1_700_000_000, 0)
	t := &trace.Trace{ID: "t", Output: output}
	t.Spans = append(t.Spans, trace.Span{
		ID: "llm0", Kind: trace.KindLLM, Name: "chat", Model: "test-model",
		Start: at, End: at.Add(10 * time.Millisecond), Status: trace.StatusOK,
		Usage: &trace.Usage{InputTokens: 100, OutputTokens: 20},
	})
	at = at.Add(10 * time.Millisecond)
	for i, name := range tools {
		t.Spans = append(t.Spans, trace.Span{
			ID: fmt.Sprintf("tool%d", i), Kind: trace.KindTool, Name: name,
			Start: at, End: at.Add(5 * time.Millisecond), Status: trace.StatusOK,
		})
		at = at.Add(5 * time.Millisecond)
	}
	return t
}
