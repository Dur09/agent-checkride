#!/usr/bin/env python3
"""DeepEval side of the comparison harness; mirrors bench/go/main.go."""
import argparse, asyncio, json, os, sys, time

# DeepEval phones home by default; that would pollute timings. The dummy key is
# only there because some DeepEval code paths expect the variable to exist; no
# LLM call is ever made by ToolCorrectnessMetric in these scenarios.
os.environ.setdefault("DEEPEVAL_TELEMETRY_OPT_OUT", "YES")
os.environ.setdefault("OPENAI_API_KEY", "sk-dummy-not-used")

import deepeval
from deepeval.metrics import ToolCorrectnessMetric
from deepeval.test_case import LLMTestCase, ToolCall

def load(path, n):
    rows = []
    with open(path) as f:
        for line in f:
            if n and len(rows) >= n:
                break
            rows.append(json.loads(line))
    return rows

def metric_for(mode):
    # threshold=1.0 makes DeepEval's partial-credit score binary, matching
    # agent-checkride's pass/fail semantics (see bench/README.md).
    kw = dict(threshold=1.0, async_mode=False, include_reason=False, verbose_mode=False)
    if mode == "exact":
        return ToolCorrectnessMetric(should_exact_match=True, **kw)
    if mode == "inorder":
        return ToolCorrectnessMetric(should_consider_ordering=True, **kw)
    if mode == "anyorder":
        return ToolCorrectnessMetric(**kw)
    raise SystemExit(f"unknown mode {mode}")

def build(r):
    return LLMTestCase(input=r["input"], actual_output="ok",
                       tools_called=[ToolCall(name=t) for t in r["called"]],
                       expected_tools=[ToolCall(name=t) for t in r["expected"]])

def vmhwm_mb():
    """Peak RSS of this process from /proc (not inflated by a forking parent)."""
    try:
        for line in open("/proc/self/status"):
            if line.startswith("VmHWM:"):
                return int(line.split()[1]) / 1024.0
    except OSError:
        pass
    return 0.0

def emit(d):
    d["vmhwm_mb"] = vmhwm_mb()
    d["impl"] = "deepeval"
    d["deepeval"] = deepeval.__version__
    d["python"] = sys.version.split()[0]
    print(json.dumps(d))

def ms(s): return s * 1000.0

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("cmd")
    ap.add_argument("-data", default="cases.jsonl")
    ap.add_argument("-n", type=int, default=10000)
    ap.add_argument("-reps", type=int, default=5)
    ap.add_argument("-mode", default="exact")
    ap.add_argument("-workers", type=int, default=1)
    ap.add_argument("-latency", type=float, default=0.0, help="seconds")
    a = ap.parse_args()
    rows = load(a.data, a.n)

    if a.cmd == "parity":
        m = metric_for(a.mode); v = []
        for r in rows:
            m.measure(build(r), _show_indicator=False)
            v.append(bool(m.is_successful()))
        emit({"scenario": "parity", "mode": a.mode, "n": len(rows), "verdicts": v})

    elif a.cmd == "metric":   # measure() only, inputs pre-built
        m = metric_for(a.mode); tcs = [build(r) for r in rows]; times = []; sink = 0
        for rep in range(a.reps + 1):  # first rep is warm-up
            t = time.perf_counter()
            for tc in tcs:
                m.measure(tc, _show_indicator=False)
                sink += m.is_successful()
            if rep: times.append(ms(time.perf_counter() - t))
        emit({"scenario": "metric", "mode": a.mode, "n": len(rows), "reps_ms": times, "sink": sink})

    elif a.cmd in ("e2e", "cold"):  # construct test cases + measure
        times = []
        for _ in range(a.reps):
            t = time.perf_counter()
            m = metric_for(a.mode)
            for r in rows:
                m.measure(build(r), _show_indicator=False)
            times.append(ms(time.perf_counter() - t))
        emit({"scenario": a.cmd, "mode": a.mode, "n": len(rows), "reps_ms": times})

    elif a.cmd == "evaluate":  # DeepEval's own batch entry point
        from deepeval import evaluate
        from deepeval.evaluate.configs import DisplayConfig, AsyncConfig, CacheConfig
        times = []
        for _ in range(a.reps):
            t = time.perf_counter()
            tcs = [build(r) for r in rows]
            evaluate(tcs, [metric_for(a.mode)],
                     display_config=DisplayConfig(show_indicator=False, print_results=False),
                     async_config=AsyncConfig(run_async=False),
                     cache_config=CacheConfig(write_cache=False, use_cache=False))
            times.append(ms(time.perf_counter() - t))
        emit({"scenario": "evaluate", "mode": a.mode, "n": len(rows), "reps_ms": times})

    elif a.cmd == "latency":   # asyncio baseline: simulated agent call + measure
        times = []
        async def one(sem, r, m):
            async with sem:
                await asyncio.sleep(a.latency)
                m.measure(build(r), _show_indicator=False)
        async def run():
            sem = asyncio.Semaphore(a.workers); m = metric_for(a.mode)
            await asyncio.gather(*(one(sem, r, m) for r in rows))
        for _ in range(a.reps):
            t = time.perf_counter(); asyncio.run(run()); times.append(ms(time.perf_counter() - t))
        emit({"scenario": "latency", "mode": a.mode, "n": len(rows), "workers": a.workers,
              "latency_ms": ms(a.latency), "reps_ms": sorted(times)})
    else:
        raise SystemExit(f"unknown command {a.cmd}")

if __name__ == "__main__":
    main()
