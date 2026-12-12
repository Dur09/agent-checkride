// Package evaltest bridges agent-checkride into `go test`.
package evaltest

import (
	"context"
	"testing"
	"time"

	"github.com/Dur09/agent-checkride/eval"
	"github.com/Dur09/agent-checkride/report"
)

// Run executes the goldens through r and reports one subtest per case, so
// `go test -run 'TestAgent/refund'` works and failures print every reason.
// Failing run-level gates fail the parent test. The test deadline, if any, is
// propagated to the runner.
func Run(t *testing.T, r *eval.Runner, goldens []eval.Golden) *report.RunResult {
	t.Helper()
	ctx := context.Background()
	if d, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, d.Add(-2*time.Second))
		defer cancel()
	}
	res, err := r.Run(ctx, goldens)
	if err != nil {
		t.Fatalf("agent-checkride: run failed: %v", err)
	}
	for _, c := range res.Cases {
		t.Run(c.Name, func(t *testing.T) {
			if c.Passed {
				t.Logf("%d/%d trials passed (need %d), p95 %.1fms", c.Passes, c.Trials, c.MinPasses, c.Latency.P95)
				return
			}
			t.Errorf("%d/%d trials passed, need %d", c.Passes, c.Trials, c.MinPasses)
			for _, reason := range report.FailureReasons(c) {
				t.Errorf("  %s", reason)
			}
		})
	}
	for _, g := range res.Gates {
		if !g.Passed {
			t.Errorf("gate %s failed: %s", g.Name, g.Reason)
		}
	}
	return res
}
