# Benchmarks: agent-checkride vs DeepEval

Reproducible comparison of agent-checkride against [DeepEval](https://github.com/confident-ai/deepeval).
Results from the maintainer's run are in [`results/RESULTS.md`](results/RESULTS.md) (raw data: `results/raw.json`).

## What is (and is not) compared

**Compared:** the *deterministic* part of agent evaluation, tool-trajectory correctness, because it is the
only part that can be measured identically and offline in both tools:

| agent-checkride | DeepEval `ToolCorrectnessMetric` | Equivalence |
|---|---|---|
| `assert.ExpectedTools(MatchExact)` | `should_exact_match=True` | same length, same order, pass/fail |
| `assert.ExpectedTools(MatchInOrder)` | `should_consider_ordering=True`, `threshold=1.0` | expected tools form a subsequence of the calls (weighted LCS == 1.0) |
| `assert.ExpectedTools(MatchAnyOrder)` | defaults, `threshold=1.0` | every expected tool is called, honouring multiplicity |

DeepEval returns a fractional score and compares it to a threshold (default 0.5). We set `threshold=1.0` so
DeepEval's verdict is binary and comparable with agent-checkride's pass/fail. With DeepEval's default
threshold it gives partial credit, which agent-checkride deliberately does not.

**Not compared:** LLM-as-judge metrics (G-Eval, faithfulness, task completion), their quality or agreement
with humans, and DeepEval's non-metric features (synthesizer, red teaming, Confident AI platform). These need
model access, and speed there is dominated by provider latency, not framework overhead. Pass@k and
record/replay have no DeepEval equivalent to benchmark against.

## Scenarios

1. **Parity:** identical verdicts on a seeded 50,000-case dataset (identical, reordered, extra call, missing call, wrong tool, no tools, duplicated calls, duplicate expected tools). Disagreements are listed by category.
2. **Metric only:** `Metric.Measure` vs `measure()` on pre-built inputs. Isolates metric cost.
3. **End-to-end:** agent-checkride `Runner.Run` (goldens, traces, worker pool, full `RunResult`) vs building `LLMTestCase`s and calling `measure()`. Also DeepEval's batch `evaluate()` API (offline, display and cache disabled).
4. **Cold start and peak RSS:** whole-process wall time (including interpreter start and imports) and each process's own `VmHWM` from `/proc/self/status`.
5. **I/O-bound:** each case sleeps 50 ms to mimic an agent call; agent-checkride's runner vs a Python `asyncio`+semaphore loop at several concurrency levels.

## Reproduce

```bash
python -m venv .venv && . .venv/bin/activate
pip install -r bench/python/requirements.txt
python bench/run.py          # full run; use --quick for a smoke test
python bench/report.py       # writes bench/results/RESULTS.md
```
Requires Go (version in `go.mod`) and Python 3.10+. Runs offline.

## Caveats (read before quoting numbers)

- **Absolute numbers are machine-specific**; ratios matter more. Medians with min-max are reported, but this is a shared single-CPU VM, not an isolated benchmarking rig. Re-run on your hardware.
- **Not identical work.** The Go end-to-end path builds a complete `RunResult` (per-trial records, percentiles, summary); DeepEval's `measure()` loop builds none. That biases against Go; the metric-only table removes the difference.
- **The Python I/O-bound baseline is ours.** DeepEval does not run agents, so users write their own loop. A different Python concurrency design (threads, `evaluate()` async mode) will perform differently.
- **Synthetic data.** Cases are tool-name lists; real agent traces carry larger payloads, which would shrink relative differences.
- **Telemetry is disabled** (`DEEPEVAL_TELEMETRY_OPT_OUT=YES`); with it on, DeepEval attempts network calls.
- **Documented semantic difference:** an empty `expected_tools` means "unspecified, pass" in agent-checkride but "expect no tools" in DeepEval. The parity table excludes this case; a separate table shows it.
- Versions are pinned in `bench/python/requirements.txt`; results are valid for those versions only.
