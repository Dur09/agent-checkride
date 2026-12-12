package report

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Exporter ships a finished RunResult somewhere. A future CloudExporter is
// just another implementation, enabled with one line of configuration.
type Exporter interface {
	Export(ctx context.Context, r *RunResult) error
}

// ExporterFunc adapts a function to Exporter.
type ExporterFunc func(ctx context.Context, r *RunResult) error

// Export implements Exporter.
func (f ExporterFunc) Export(ctx context.Context, r *RunResult) error { return f(ctx, r) }

// Multi fans out to several exporters, running all and joining their errors.
type Multi []Exporter

// Export implements Exporter.
func (m Multi) Export(ctx context.Context, r *RunResult) error {
	var errs []error
	for _, e := range m {
		if err := e.Export(ctx, r); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// JSONExporter writes indented JSON to W.
type JSONExporter struct{ W io.Writer }

// Export implements Exporter.
func (e JSONExporter) Export(_ context.Context, r *RunResult) error { return r.WriteJSON(e.W) }

// JSONFileExporter writes the RunResult to Path, creating parent directories.
type JSONFileExporter struct{ Path string }

// Export implements Exporter.
func (e JSONFileExporter) Export(_ context.Context, r *RunResult) error {
	var buf bytes.Buffer
	if err := r.WriteJSON(&buf); err != nil {
		return err
	}
	if dir := filepath.Dir(e.Path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(e.Path, buf.Bytes(), 0o644)
}

// ConsoleExporter prints a human-readable summary. W defaults to os.Stdout.
// Failure reasons are shown for failing cases, or for every case when Verbose
// is set (which also surfaces failed trials inside passing, flaky cases).
type ConsoleExporter struct {
	W       io.Writer
	Verbose bool
}

// Export implements Exporter.
func (e ConsoleExporter) Export(_ context.Context, r *RunResult) error {
	w := e.W
	if w == nil {
		w = os.Stdout
	}
	var b strings.Builder
	fmt.Fprintf(&b, "agent-checkride run %s", r.RunID)
	if r.Git.SHA != "" {
		fmt.Fprintf(&b, " @ %s", shortSHA(r.Git.SHA))
		if r.Git.Dirty {
			b.WriteString("+dirty")
		}
	}
	b.WriteString("\n\n")
	for _, c := range r.Cases {
		fmt.Fprintf(&b, "%s  %-32s %d/%d trials (need %d)  p95 %.0fms\n",
			status(c.Passed), c.Name, c.Passes, c.Trials, c.MinPasses, c.Latency.P95)
		if !c.Passed || e.Verbose {
			for _, reason := range FailureReasons(c) {
				fmt.Fprintf(&b, "      - %s\n", reason)
			}
		}
	}
	s := r.Summary
	fmt.Fprintf(&b, "\ncases %d/%d passed · trials %d/%d passed (%.0f%%) · latency p50/p95/p99 %.0f/%.0f/%.0f ms · tokens %d",
		s.CasesPassed, s.Cases, s.TrialsPassed, s.Trials, s.PassRate*100,
		s.LatencyMs.P50, s.LatencyMs.P95, s.LatencyMs.P99, s.Usage.TotalTokens())
	if s.Usage.CostUSD > 0 {
		fmt.Fprintf(&b, " · $%.4f", s.Usage.CostUSD)
	}
	b.WriteString("\n")
	for _, g := range r.Gates {
		fmt.Fprintf(&b, "gate %-4s %s: %s\n", status(g.Passed), g.Name, g.Reason)
	}
	fmt.Fprintf(&b, "\nresult: %s\n", status(r.Passed))
	_, err := io.WriteString(w, b.String())
	return err
}

// GitHubSummaryExporter appends a Markdown report to a GitHub Actions job
// summary. With an empty Path it uses $GITHUB_STEP_SUMMARY and silently does
// nothing when that variable is unset, so it is safe to enable everywhere.
type GitHubSummaryExporter struct{ Path string }

// Export implements Exporter.
func (e GitHubSummaryExporter) Export(_ context.Context, r *RunResult) error {
	path := e.Path
	if path == "" {
		path = os.Getenv("GITHUB_STEP_SUMMARY")
	}
	if path == "" {
		return nil
	}
	var b strings.Builder
	icon := "✅"
	if !r.Passed {
		icon = "❌"
	}
	fmt.Fprintf(&b, "### %s agent-checkride — %s\n\n", icon, status(r.Passed))
	b.WriteString("| Case | Result | Trials | p95 (ms) |\n|---|---|---|---|\n")
	for _, c := range r.Cases {
		fmt.Fprintf(&b, "| %s | %s | %d/%d (need %d) | %.0f |\n",
			strings.ReplaceAll(c.Name, "|", `\|`), status(c.Passed), c.Passes, c.Trials, c.MinPasses, c.Latency.P95)
	}
	for _, c := range r.Cases {
		if c.Passed {
			continue
		}
		fmt.Fprintf(&b, "\n**%s**\n\n", c.Name)
		for _, reason := range FailureReasons(c) {
			fmt.Fprintf(&b, "- %s\n", reason)
		}
	}
	for _, g := range r.Gates {
		if !g.Passed {
			fmt.Fprintf(&b, "\n> gate **%s** failed: %s\n", g.Name, g.Reason)
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.WriteString(f, b.String())
	return err
}

func status(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}
