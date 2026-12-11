package report

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sample() *RunResult {
	pass := TrialResult{Index: 0, Passed: true, DurationMs: 10, Usage: Usage{InputTokens: 100, OutputTokens: 20}}
	fail := TrialResult{Index: 1, DurationMs: 30, Usage: Usage{InputTokens: 50, OutputTokens: 5},
		Metrics: []MetricResult{
			{Name: "called_tool(search)", Tier: 1, Reason: "tool \"search\" was never called"},
			{Name: "task_completion", Tier: 2, Skipped: true, Reason: "skipped"},
		}}
	errored := TrialResult{Index: 2, DurationMs: 5, Error: "target panicked: oops"}
	r := &RunResult{
		SchemaVersion: SchemaVersion, RunID: "run1", Git: GitInfo{SHA: "0123456789abcdef"},
		Cases: []CaseResult{
			{GoldenID: "g1", Name: "flaky", MinPasses: 1, TrialResults: []TrialResult{pass, fail}},
			{GoldenID: "g2", Name: "broken", MinPasses: 1, TrialResults: []TrialResult{errored}},
		},
	}
	for i := range r.Cases {
		r.Cases[i].Finalize()
	}
	r.ComputeSummary()
	r.ComputePassed()
	return r
}

func TestPercentiles(t *testing.T) {
	vals := make([]float64, 100)
	for i := range vals {
		vals[i] = float64(i + 1)
	}
	p := percentiles(vals)
	if p.P50 != 50 || p.P95 != 95 || p.P99 != 99 {
		t.Fatalf("percentiles = %+v", p)
	}
	if (percentiles(nil) != Percentiles{}) {
		t.Fatal("empty input should give zero percentiles")
	}
	if p := percentiles([]float64{7}); p.P50 != 7 || p.P99 != 7 {
		t.Fatalf("single value: %+v", p)
	}
}

func TestCaseFinalizeMinPasses(t *testing.T) {
	c := CaseResult{MinPasses: 2, TrialResults: []TrialResult{{Passed: true}, {Passed: true}, {}}}
	c.Finalize()
	if !c.Passed || c.Passes != 2 || c.Trials != 3 {
		t.Fatalf("2/3 with min 2 should pass: %+v", c)
	}
	c.MinPasses = 3
	c.Finalize()
	if c.Passed {
		t.Fatal("2/3 with min 3 should fail")
	}
	empty := CaseResult{MinPasses: 1}
	empty.Finalize()
	if empty.Passed {
		t.Fatal("a case with no trials must not pass")
	}
}

func TestSummaryAndPassed(t *testing.T) {
	r := sample()
	s := r.Summary
	if s.Cases != 2 || s.CasesPassed != 1 || s.Trials != 4-1 || s.TrialsPassed != 1 || s.TrialErrors != 1 {
		t.Fatalf("summary = %+v", s)
	}
	if s.Usage.TotalTokens() != 175 {
		t.Fatalf("tokens = %d", s.Usage.TotalTokens())
	}
	if r.Passed {
		t.Fatal("run with a failed case must not pass")
	}
	r.Cases[1].Passed = true
	r.Gates = []GateResult{{Name: "g", Passed: false}}
	r.ComputePassed()
	if r.Passed {
		t.Fatal("failed gate must fail the run")
	}
}

func TestFailureReasons(t *testing.T) {
	r := sample()
	got := FailureReasons(r.Cases[0])
	if len(got) != 1 || !strings.Contains(got[0], "trial 2: called_tool(search)") {
		t.Fatalf("reasons = %q (skipped metrics must be omitted)", got)
	}
	got = FailureReasons(r.Cases[1])
	if len(got) != 1 || !strings.Contains(got[0], "error: target panicked") {
		t.Fatalf("reasons = %q", got)
	}
}

func TestJSONRoundTripAndVersionCheck(t *testing.T) {
	var buf bytes.Buffer
	if err := sample().WriteJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"schema_version": "1.0"`) {
		t.Fatalf("schema_version missing:\n%s", buf.String())
	}
	back, err := Read(&buf)
	if err != nil || back.RunID != "run1" || len(back.Cases) != 2 {
		t.Fatalf("round trip: %v %+v", err, back)
	}
	if _, err := Read(strings.NewReader(`{"schema_version":"2.0"}`)); err == nil {
		t.Fatal("major version 2 must be rejected")
	}
	if _, err := Read(strings.NewReader(`{"schema_version":"1.7","new_field":true}`)); err != nil {
		t.Fatalf("newer minor must be accepted: %v", err)
	}
	if _, err := Read(strings.NewReader(`{}`)); err == nil {
		t.Fatal("missing schema_version must be rejected")
	}
}

func TestConsoleExporter(t *testing.T) {
	var buf bytes.Buffer
	if err := (ConsoleExporter{W: &buf}).Export(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"run1 @ 0123456", "PASS  flaky", "FAIL  broken", "target panicked", "result: FAIL"} {
		if !strings.Contains(out, want) {
			t.Errorf("console output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "called_tool(search)") {
		t.Error("non-verbose output should hide failures of passing cases")
	}
	buf.Reset()
	_ = ConsoleExporter{W: &buf, Verbose: true}.Export(context.Background(), sample())
	if !strings.Contains(buf.String(), "called_tool(search)") {
		t.Error("verbose output should show failed trials of passing cases")
	}
}

func TestFileAndGitHubExporters(t *testing.T) {
	dir := t.TempDir()
	jsonPath := filepath.Join(dir, "nested", "report.json")
	if err := (JSONFileExporter{Path: jsonPath}).Export(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(jsonPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := Read(f); err != nil {
		t.Fatal(err)
	}

	md := filepath.Join(dir, "summary.md")
	if err := (GitHubSummaryExporter{Path: md}).Export(context.Background(), sample()); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(md)
	if !strings.Contains(string(data), "| Case | Result |") || !strings.Contains(string(data), "broken") {
		t.Fatalf("markdown summary malformed:\n%s", data)
	}

	t.Setenv("GITHUB_STEP_SUMMARY", "")
	if err := (GitHubSummaryExporter{}).Export(context.Background(), sample()); err != nil {
		t.Fatalf("unset env must be a silent no-op, got %v", err)
	}
}

func TestMultiJoinsErrors(t *testing.T) {
	calls := 0
	boom := errors.New("boom")
	m := Multi{
		ExporterFunc(func(context.Context, *RunResult) error { calls++; return boom }),
		ExporterFunc(func(context.Context, *RunResult) error { calls++; return nil }),
	}
	if err := m.Export(context.Background(), sample()); !errors.Is(err, boom) || calls != 2 {
		t.Fatalf("err=%v calls=%d: all exporters must run and errors be joined", err, calls)
	}
}
