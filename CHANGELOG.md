# Changelog

All notable changes are documented here. Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/);
versioning: [SemVer](https://semver.org/). While `v0.x`, minor bumps may contain breaking API changes.

## [Unreleased]
### Changed
- **Breaking (pre-release):** project renamed from `go-checkride` to `agent-checkride`; module path is now `github.com/Dur09/agent-checkride`.
### Added
- `bench/`: reproducible benchmark and parity harness against DeepEval's `ToolCorrectnessMetric` (see `bench/README.md`, results in `bench/results/RESULTS.md`).
### Fixed
- `assert.ExpectedTools(MatchAnyOrder)` now respects multiplicity (expected `[a a]` is no longer satisfied by a single `a` call). Found while benchmarking against DeepEval's ToolCorrectnessMetric.

## [0.1.0] - unreleased
### Added
- `trace`: Trace/Span model, concurrency-safe `Builder`, context helpers.
- `eval`: `Golden` (JSONL), `Target`, `Metric`, `Runner` (worker pool, Pass@k via trials/min_passes, two-tier short-circuit), gates incl. baseline regression.
- `assert`: deterministic Tier 1 metrics.
- `report`: `RunResult` schema 1.0, `Exporter` (console, JSON, GitHub summary).
- `eval/evaltest`: `go test` integration.
- `cmd/agent-checkride`: `report` and `version` commands.
