package assert_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Dur09/agent-checkride/assert"
	"github.com/Dur09/agent-checkride/eval"
	"github.com/Dur09/agent-checkride/trace"
)

func mkTrace(output string, tools ...string) *trace.Trace {
	at := time.Unix(1_700_000_000, 0)
	t := &trace.Trace{Output: output, Spans: []trace.Span{{
		ID: "llm", Kind: trace.KindLLM, Start: at, End: at.Add(10 * time.Millisecond),
		Usage: &trace.Usage{InputTokens: 100, OutputTokens: 20},
	}}}
	at = at.Add(10 * time.Millisecond)
	for i, n := range tools {
		t.Spans = append(t.Spans, trace.Span{ID: fmt.Sprint("t", i), Kind: trace.KindTool, Name: n, Start: at, End: at.Add(5 * time.Millisecond)})
		at = at.Add(5 * time.Millisecond)
	}
	return t
}

func TestMetrics(t *testing.T) {
	abc := mkTrace("order #42 refunded", "a", "b", "c") // 4 steps, 120 tokens, 25ms
	tests := []struct {
		name   string
		metric eval.Metric
		golden eval.Golden
		want   bool
	}{
		{"called yes", assert.CalledTool("b"), eval.Golden{}, true},
		{"called no", assert.CalledTool("z"), eval.Golden{}, false},
		{"order subsequence", assert.ToolOrder("a", "c"), eval.Golden{}, true},
		{"order wrong", assert.ToolOrder("c", "a"), eval.Golden{}, false},
		{"order missing", assert.ToolOrder("a", "z"), eval.Golden{}, false},
		{"expected none declared", assert.ExpectedTools(assert.MatchExact), eval.Golden{}, true},
		{"expected exact ok", assert.ExpectedTools(assert.MatchExact), eval.Golden{ExpectedTools: []string{"a", "b", "c"}}, true},
		{"expected exact extra", assert.ExpectedTools(assert.MatchExact), eval.Golden{ExpectedTools: []string{"a", "b"}}, false},
		{"expected in-order", assert.ExpectedTools(assert.MatchInOrder), eval.Golden{ExpectedTools: []string{"a", "c"}}, true},
		{"expected any-order", assert.ExpectedTools(assert.MatchAnyOrder), eval.Golden{ExpectedTools: []string{"c", "a"}}, true},
		{"expected any-order missing", assert.ExpectedTools(assert.MatchAnyOrder), eval.Golden{ExpectedTools: []string{"c", "q"}}, false},
		{"expected any-order duplicates missing", assert.ExpectedTools(assert.MatchAnyOrder), eval.Golden{ExpectedTools: []string{"a", "a"}}, false},
		{"expected any-order duplicates present", assert.ExpectedTools(assert.MatchAnyOrder), eval.Golden{ExpectedTools: []string{"c", "a", "c"}}, false},
		{"steps ok", assert.MaxSteps(4), eval.Golden{}, true},
		{"steps over", assert.MaxSteps(3), eval.Golden{}, false},
		{"tokens ok", assert.MaxTokens(120), eval.Golden{}, true},
		{"tokens over", assert.MaxTokens(119), eval.Golden{}, false},
		{"latency ok", assert.MaxLatency(25 * time.Millisecond), eval.Golden{}, true},
		{"latency over", assert.MaxLatency(24 * time.Millisecond), eval.Golden{}, false},
		{"regex ok", assert.MustOutputMatches(`#\d+ refunded`), eval.Golden{}, true},
		{"regex no", assert.MustOutputMatches(`^denied`), eval.Golden{}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.metric.Tier() != eval.TierDeterministic {
				t.Fatalf("tier = %d", tc.metric.Tier())
			}
			s, err := tc.metric.Measure(context.Background(), &eval.TestCase{Golden: tc.golden, Trace: abc, Output: abc.Output})
			if err != nil || s.Passed != tc.want || s.Reason == "" {
				t.Fatalf("passed=%v err=%v reason=%q, want passed=%v", s.Passed, err, s.Reason, tc.want)
			}
		})
	}
}

func TestMetricNamesAreUniqueAndParamAware(t *testing.T) {
	if assert.CalledTool("a").Name() == assert.CalledTool("b").Name() {
		t.Fatal("names must include parameters so several instances can coexist in one run")
	}
}

func TestOutputMatchesBadPattern(t *testing.T) {
	if _, err := assert.OutputMatches("("); err == nil {
		t.Fatal("expected compile error")
	}
}

func TestAnyOrderCountsDuplicates(t *testing.T) {
	tr := mkTrace("", "a", "b", "a")
	m := assert.ExpectedTools(assert.MatchAnyOrder)
	for want, ok := range map[string]bool{"a,a": true, "a,a,a": false, "b,a,a": true} {
		var tools []string
		for _, x := range []byte(want) {
			if x != ',' {
				tools = append(tools, string(x))
			}
		}
		s, _ := m.Measure(context.Background(), &eval.TestCase{Golden: eval.Golden{ExpectedTools: tools}, Trace: tr})
		if s.Passed != ok {
			t.Errorf("want %v: passed=%v, expected %v", tools, s.Passed, ok)
		}
	}
}
