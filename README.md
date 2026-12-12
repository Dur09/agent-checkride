# agent-checkride

[![ci](https://github.com/Dur09/agent-checkride/actions/workflows/ci.yml/badge.svg)](https://github.com/Dur09/agent-checkride/actions/workflows/ci.yml)

Status: pre-release (v0.x, API may change). Apache-2.0.

> Not a port of, and not affiliated with, PreethamNoelP/checkride (a Python security scanner for MCP servers). This project evaluates AI agents; the name is only a shared aviation metaphor.

```
go get github.com/Dur09/agent-checkride@latest
```

Go-native AI agent evaluation engine: put your agent through its checkride. Stdlib only (zero third-party deps).

```
trace     Trace/Span model + trace.Builder (+ context helpers) for Go agents
eval      Golden, Target, Metric, Runner (worker pool, Pass@k, 2-tier pipeline, gates)
assert    Tier 1 deterministic metrics (tool trajectory, step/token/latency budgets, regex)
report    Versioned RunResult (schema 1.0) + Exporter (Console, JSON, GitHub summary)
eval/evaltest   `go test` bridge: one subtest per golden
cmd/agent-checkride  CLI (v0.1: `report`, `version`; `run|proxy|record` stubbed)
```

## go test usage
See `eval/evaltest/evaltest_test.go`.

## Data flow
`Golden -> Target.Invoke -> Trace -> TestCase -> Metric(s) (tier 1, then tier 2) -> TrialResult -> CaseResult (min_passes of trials) -> RunResult (+ gates) -> Exporter(s)`

## Benchmarks
Parity and performance comparison against DeepEval (deterministic metrics only): see [`bench/`](bench/README.md).

## Dev
```
go vet ./... && go test -race ./...
```
`make all` runs fmt, vet, race tests and build. See CONTRIBUTING.md.
