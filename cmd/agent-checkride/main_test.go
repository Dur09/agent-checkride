package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dur09/agent-checkride/report"
)

func writeReport(t *testing.T, passed bool) string {
	t.Helper()
	r := &report.RunResult{SchemaVersion: report.SchemaVersion, RunID: "r1", Passed: passed}
	p := filepath.Join(t.TempDir(), "report.json")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := r.WriteJSON(f); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCLI(t *testing.T) {
	var out, errb bytes.Buffer
	if code := run([]string{"version"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "agent-checkride") {
		t.Fatalf("version: code=%d out=%q", code, out.String())
	}
	if code := run(nil, &out, &errb); code != 2 {
		t.Fatalf("no args: code=%d", code)
	}
	if code := run([]string{"bogus"}, &out, &errb); code != 2 {
		t.Fatalf("unknown command: code=%d", code)
	}
	if code := run([]string{"run"}, &out, &errb); code != 2 {
		t.Fatalf("run stub: code=%d", code)
	}

	out.Reset()
	if code := run([]string{"report", writeReport(t, true)}, &out, &errb); code != 0 || !strings.Contains(out.String(), "result: PASS") {
		t.Fatalf("passing report: code=%d out=%q", code, out.String())
	}
	if code := run([]string{"report", writeReport(t, false)}, &out, &errb); code != 1 {
		t.Fatalf("failing report must exit 1, got %d", code)
	}
	if code := run([]string{"report", "/does/not/exist.json"}, &out, &errb); code != 2 {
		t.Fatalf("missing file: code=%d", code)
	}
}
