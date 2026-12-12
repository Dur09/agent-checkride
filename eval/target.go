package eval

import (
	"context"

	"github.com/Dur09/agent-checkride/trace"
)

// Target runs the agent under test for one Golden and returns its Trace.
//
// For Go agents, implement it with trace.Builder (see the evaltest example).
// For other languages, the CLI supplies adapters that call an HTTP endpoint or
// subprocess and build the Trace from the response, proxy or OTLP spans.
//
// If Invoke returns both a non-nil Trace and an error, the trial fails but the
// partial trace is still recorded for debugging. Implementations must be safe
// for concurrent use and should honour ctx cancellation.
type Target interface {
	Invoke(ctx context.Context, g Golden) (*trace.Trace, error)
}

// TargetFunc adapts a function to Target.
type TargetFunc func(ctx context.Context, g Golden) (*trace.Trace, error)

// Invoke implements Target.
func (f TargetFunc) Invoke(ctx context.Context, g Golden) (*trace.Trace, error) { return f(ctx, g) }
