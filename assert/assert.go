// Package assert provides Tier 1 deterministic metrics: free, sub-millisecond
// checks on the tool trajectory, budgets and output. They run before any
// LLM-judge metric and short-circuit it on failure.
package assert

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Dur09/agent-checkride/eval"
)

func det(name string, fn func(tc *eval.TestCase) eval.Score) eval.Metric {
	return eval.NewMetric(name, eval.TierDeterministic,
		func(_ context.Context, tc *eval.TestCase) (eval.Score, error) { return fn(tc), nil })
}

func path(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, " → ")
}

// CalledTool passes if the named tool was called at least once.
func CalledTool(name string) eval.Metric {
	return det("called_tool("+name+")", func(tc *eval.TestCase) eval.Score {
		got := tc.Trace.ToolNames()
		if slices.Contains(got, name) {
			return eval.Pass("tool %q was called", name)
		}
		return eval.Fail("tool %q was never called (trajectory: %s)", name, path(got))
	})
}

// ToolOrder passes if the named tools were called in this relative order;
// other tool calls may be interleaved.
func ToolOrder(names ...string) eval.Metric {
	return det("tool_order("+strings.Join(names, ",")+")", func(tc *eval.TestCase) eval.Score {
		got := tc.Trace.ToolNames()
		if isSubsequence(names, got) {
			return eval.Pass("tools called in order (trajectory: %s)", path(got))
		}
		return eval.Fail("expected tools in order [%s], got [%s]", path(names), path(got))
	})
}

// Match selects how ExpectedTools compares trajectories.
type Match int

const (
	MatchExact    Match = iota // identical sequence
	MatchInOrder               // expected tools appear in order, extras allowed
	MatchAnyOrder              // every expected tool appears (with multiplicity), order ignored
)

func (m Match) String() string {
	switch m {
	case MatchExact:
		return "exact"
	case MatchInOrder:
		return "in_order"
	case MatchAnyOrder:
		return "any_order"
	}
	return fmt.Sprintf("match(%d)", int(m))
}

// ExpectedTools checks the trajectory against Golden.ExpectedTools, which
// makes it dataset-driven (ideal for `agent-checkride run`). Goldens that declare no
// expected tools pass.
func ExpectedTools(mode Match) eval.Metric {
	return det("expected_tools("+mode.String()+")", func(tc *eval.TestCase) eval.Score {
		want, got := tc.Golden.ExpectedTools, tc.Trace.ToolNames()
		if len(want) == 0 {
			return eval.Pass("golden declares no expected tools")
		}
		var ok bool
		switch mode {
		case MatchExact:
			ok = slices.Equal(want, got)
		case MatchInOrder:
			ok = isSubsequence(want, got)
		case MatchAnyOrder:
			ok = containsAll(want, got)
		}
		if ok {
			return eval.Pass("trajectory matches (%s)", mode)
		}
		return eval.Fail("expected tools [%s] (%s), got [%s]", path(want), mode, path(got))
	})
}

// MaxSteps bounds the number of LLM/tool/retriever steps.
func MaxSteps(limit int) eval.Metric {
	return det(fmt.Sprintf("max_steps(%d)", limit), func(tc *eval.TestCase) eval.Score {
		return bounded(float64(len(tc.Trace.Steps())), float64(limit), "steps")
	})
}

// MaxTokens bounds total (input+output) tokens reported on LLM spans. Traces
// that report no usage trivially pass.
func MaxTokens(limit int) eval.Metric {
	return det(fmt.Sprintf("max_tokens(%d)", limit), func(tc *eval.TestCase) eval.Score {
		return bounded(float64(tc.Trace.Usage().TotalTokens()), float64(limit), "tokens")
	})
}

// MaxLatency bounds the trace's wall-clock duration.
func MaxLatency(limit time.Duration) eval.Metric {
	return det("max_latency("+limit.String()+")", func(tc *eval.TestCase) eval.Score {
		s := bounded(float64(tc.Trace.Duration()), float64(limit), "ns")
		if s.Passed {
			s.Reason = fmt.Sprintf("latency %s <= %s", tc.Trace.Duration(), limit)
		} else {
			s.Reason = fmt.Sprintf("latency %s exceeds %s", tc.Trace.Duration(), limit)
		}
		return s
	})
}

// OutputMatches passes if the agent output matches the regular expression.
func OutputMatches(pattern string) (eval.Metric, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, fmt.Errorf("assert: bad pattern: %w", err)
	}
	return det("output_matches("+pattern+")", func(tc *eval.TestCase) eval.Score {
		if re.MatchString(tc.Output) {
			return eval.Pass("output matches /%s/", pattern)
		}
		return eval.Fail("output does not match /%s/", pattern)
	}), nil
}

// MustOutputMatches is OutputMatches that panics on a bad pattern.
func MustOutputMatches(pattern string) eval.Metric {
	m, err := OutputMatches(pattern)
	if err != nil {
		panic(err)
	}
	return m
}

func bounded(actual, limit float64, unit string) eval.Score {
	var s eval.Score
	if actual <= limit {
		s = eval.Pass("%g %s <= %g", actual, unit, limit)
	} else {
		s = eval.Fail("%g %s exceeds limit of %g", actual, unit, limit)
	}
	s.Value, s.Threshold = actual, limit
	return s
}

// containsAll reports whether got contains every element of want, respecting
// multiplicity: want [a a] is not satisfied by got [a].
func containsAll(want, got []string) bool {
	counts := make(map[string]int, len(got))
	for _, g := range got {
		counts[g]++
	}
	for _, w := range want {
		if counts[w] == 0 {
			return false
		}
		counts[w]--
	}
	return true
}

// isSubsequence reports whether want appears in got in order (gaps allowed).
func isSubsequence(want, got []string) bool {
	i := 0
	for _, g := range got {
		if i < len(want) && g == want[i] {
			i++
		}
	}
	return i == len(want)
}
