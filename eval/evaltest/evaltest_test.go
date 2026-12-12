package evaltest_test

import (
	"context"
	"testing"
	"time"

	"github.com/Dur09/agent-checkride/assert"
	"github.com/Dur09/agent-checkride/eval"
	"github.com/Dur09/agent-checkride/eval/evaltest"
	"github.com/Dur09/agent-checkride/report"
	"github.com/Dur09/agent-checkride/trace"
)

// weatherAgent stands in for a real Go agent. It records spans through the
// Builder carried by ctx, so production code needs only a few lines of
// instrumentation (or none, when using the proxy/OTLP capture paths).
func weatherAgent(ctx context.Context, input string) (string, error) {
	b := trace.FromContext(ctx)

	llm := b.Start(trace.KindLLM, "plan", trace.WithModel("fake-model"))
	llm.SetUsage(trace.Usage{InputTokens: 120, OutputTokens: 30}).End()

	tool := b.Start(trace.KindTool, "get_weather", trace.WithParent(llm.ID()), trace.WithInput(map[string]string{"city": "Pune"}))
	tool.SetOutput(map[string]any{"temp_c": 29, "sky": "sunny"}).End()

	return "It is 29°C and sunny in Pune.", nil
}

// TestAgent is the canonical `go test` usage: build a Runner around your agent,
// hand it goldens, and let evaltest turn the RunResult into subtests.
func TestAgent(t *testing.T) {
	runner, err := eval.New(
		eval.TargetFunc(func(ctx context.Context, g eval.Golden) (*trace.Trace, error) {
			b := trace.NewBuilder(g.Input)
			out, err := weatherAgent(trace.NewContext(ctx, b), g.Input)
			return b.Finish(out), err
		}),
		eval.WithMetrics(
			assert.CalledTool("get_weather"),
			assert.ExpectedTools(assert.MatchInOrder),
			assert.MaxSteps(4),
			assert.MaxTokens(500),
			assert.MaxLatency(time.Second),
			assert.MustOutputMatches(`(?i)sunny`),
		),
		eval.WithTrials(3, 3), // deterministic fake: demand 3/3
		eval.WithGates(eval.Gates{MinPassRate: 1, MaxP95: time.Second}),
		eval.WithGit(report.GitInfo{SHA: "test"}),
	)
	if err != nil {
		t.Fatal(err)
	}

	res := evaltest.Run(t, runner, []eval.Golden{
		{ID: "pune", Name: "weather in Pune", Input: "What's the weather in Pune?", ExpectedTools: []string{"get_weather"}},
		{ID: "pune-2", Name: "weather again", Input: "Is it sunny in Pune?"},
	})

	if !res.Passed || res.Summary.Trials != 6 {
		t.Fatalf("unexpected result: %+v", res.Summary)
	}
}
