// Command agent-checkride is the language-agnostic CLI. In v0.1 it can render saved
// reports; `run`, `proxy` and `record` land with the adapter and recorder
// packages.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/Dur09/agent-checkride/report"
)

var version = "0.1.0-dev"

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return 2
	}
	switch args[0] {
	case "version", "--version":
		fmt.Fprintln(stdout, "agent-checkride", version)
		return 0
	case "report":
		return runReport(args[1:], stdout, stderr)
	case "run", "proxy", "record":
		fmt.Fprintf(stderr, "agent-checkride %s: not implemented in v0.1\n", args[0])
		return 2
	case "help", "-h", "--help":
		usage(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "agent-checkride: unknown command %q\n\n", args[0])
		usage(stderr)
		return 2
	}
}

// runReport renders a saved RunResult JSON and exits 1 if the run failed, so
// it can gate a CI step after the fact.
func runReport(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	verbose := fs.Bool("v", false, "show failed trials inside passing cases")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "usage: agent-checkride report [-v] <report.json>")
		return 2
	}
	f, err := os.Open(fs.Arg(0))
	if err != nil {
		fmt.Fprintln(stderr, "agent-checkride:", err)
		return 2
	}
	defer f.Close()
	r, err := report.Read(f)
	if err != nil {
		fmt.Fprintln(stderr, "agent-checkride:", err)
		return 2
	}
	if err := (report.ConsoleExporter{W: stdout, Verbose: *verbose}).Export(context.Background(), r); err != nil {
		fmt.Fprintln(stderr, "agent-checkride:", err)
		return 2
	}
	if !r.Passed {
		return 1
	}
	return 0
}

func usage(w io.Writer) {
	fmt.Fprint(w, `agent-checkride — language-agnostic AI agent evaluation

Commands:
  report <file>   render a saved RunResult JSON (exit 1 if the run failed)
  version         print version
  run | proxy | record   (coming soon)
`)
}
