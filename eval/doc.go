// Package eval is the go-checkride core: datasets (Golden), execution targets,
// metrics, and the Runner that executes trials in a bounded worker pool,
// applies the two-tier metric pipeline, and produces a report.RunResult.
//
// Both `go test` suites and the `go-checkride run` CLI execute through this exact
// engine.
package eval
