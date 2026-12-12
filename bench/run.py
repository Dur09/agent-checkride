#!/usr/bin/env python3
"""Orchestrates the agent-checkride vs DeepEval benchmark and writes results/raw.json.

Usage (from repo root, inside a venv with bench/python/requirements.txt):
    python bench/run.py            # full run (~5-10 min)
    python bench/run.py --quick    # smoke run
Then: python bench/report.py
"""
import argparse, datetime, json, os, platform, statistics, subprocess, sys, tempfile, time

HERE = os.path.dirname(os.path.abspath(__file__))
ROOT = os.path.dirname(HERE)
ENV = dict(os.environ, DEEPEVAL_TELEMETRY_OPT_OUT="YES", OPENAI_API_KEY="sk-dummy-not-used")

def sh(cmd, **kw):
    # DeepEval drops a .deepeval/ state dir in its cwd; keep it out of the repo
    kw.setdefault("cwd", tempfile.gettempdir())
    return subprocess.run(cmd, check=True, capture_output=True, text=True, env=ENV, **kw).stdout

def last_json(out):
    return json.loads([l for l in out.splitlines() if l.startswith("{")][-1])

def wall_rss(cmd):
    """Wall seconds of a whole process (incl. interpreter start/imports) and the
    child's own peak RSS in MB. The harness reports VmHWM itself: wait4's
    ru_maxrss would include this driver's memory at fork time."""
    t = time.perf_counter()
    out = subprocess.run(cmd, check=True, capture_output=True, text=True, env=ENV, cwd=tempfile.gettempdir()).stdout
    return time.perf_counter() - t, last_json(out)["vmhwm_mb"]

def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--quick", action="store_true")
    ap.add_argument("--python", default=sys.executable)
    a = ap.parse_args()
    q = a.quick
    work = tempfile.mkdtemp(prefix="gcbench-")
    data = os.path.join(work, "cases.jsonl")
    gobin = os.path.join(work, "gobench")
    N_PARITY = 2000 if q else 50000

    print("• building Go harness, generating dataset", flush=True)
    sh(["go", "build", "-trimpath", "-o", gobin, "./bench/go"], cwd=ROOT)
    gen = sh([sys.executable, os.path.join(HERE, "gen_dataset.py"), "50000" if not q else "5000", data]).strip()
    go = lambda *args: last_json(sh([gobin, *args, "-data", data]))
    py = lambda *args: last_json(sh([a.python, os.path.join(HERE, "python", "bench.py"), *args, "-data", data]))
    GO_CMD = lambda *args: [gobin, *args, "-data", data]
    PY_CMD = lambda *args: [a.python, os.path.join(HERE, "python", "bench.py"), *args, "-data", data]

    R = {"env": {}, "parity": {}, "edge": {}, "metric": [], "e2e": [], "scaling": [], "evaluate": [],
         "cold": {}, "rss": [], "latency": []}
    cpu = ""
    try:
        cpu = [l.split(":")[1].strip() for l in open("/proc/cpuinfo") if l.startswith("model name")][0]
    except Exception:
        pass
    R["env"] = {"date": datetime.date.today().isoformat(), "cpu": cpu, "nproc": os.cpu_count(),
                "kernel": platform.platform(), "dataset": gen.split(": ",1)[1] if ": " in gen else gen, "go": go("parity", "-n", "1")["go"],
                "python": py("parity", "-n", "1")["python"], "deepeval": py("parity", "-n", "1")["deepeval"]}

    # ---- parity -------------------------------------------------------
    rows = [json.loads(l) for l in open(data)][:N_PARITY]
    for mode in ("exact", "inorder", "anyorder"):
        print(f"• parity {mode}", flush=True)
        g = go("parity", "-n", str(N_PARITY), "-mode", mode)["verdicts"]
        p = py("parity", "-n", str(N_PARITY), "-mode", mode)["verdicts"]
        dis = {}
        cats = {}
        for r, x, y in zip(rows, p, g):
            cats[r["category"]] = cats.get(r["category"], 0) + 1
            if x != y:
                dis[r["category"]] = dis.get(r["category"], 0) + 1
        R["parity"][mode] = {"n": len(rows), "agree": sum(x == y for x, y in zip(p, g)),
                             "disagree_by_category": dis, "pass_rate_deepeval": sum(p) / len(p),
                             "pass_rate_go": sum(g) / len(g), "categories": cats}

    # edge cases that are *documented* semantic differences (empty expected list)
    edge = [{"id": "e0", "input": "q", "expected": [], "called": [], "category": "both_empty"},
            {"id": "e1", "input": "q", "expected": [], "called": ["a"], "category": "expected_empty_called_some"},
            {"id": "e2", "input": "q", "expected": ["a"], "called": [], "category": "called_empty"}]
    edge_path = os.path.join(work, "edge.jsonl")
    open(edge_path, "w").write("\n".join(json.dumps(e) for e in edge) + "\n")
    for mode in ("exact", "inorder", "anyorder"):
        g = last_json(sh([gobin, "parity", "-data", edge_path, "-n", "10", "-mode", mode]))["verdicts"]
        p = last_json(sh([a.python, os.path.join(HERE, "python", "bench.py"), "parity", "-data", edge_path, "-n", "10", "-mode", mode]))["verdicts"]
        R["edge"][mode] = [{"case": e["category"], "deepeval": x, "go": y} for e, x, y in zip(edge, p, g)]

    # ---- metric-only, end-to-end, scaling ------------------------------
    N = 2000 if q else 10000
    for mode in ("exact", "inorder", "anyorder"):
        print(f"• metric-only {mode}", flush=True)
        R["metric"].append({"mode": mode, "go": go("metric", "-n", str(N), "-reps", "5" if q else "15", "-mode", mode),
                            "py": py("metric", "-n", str(N), "-reps", "3" if q else "7", "-mode", mode)})
    for mode in ("exact", "inorder"):
        print(f"• e2e {mode}", flush=True)
        R["e2e"].append({"mode": mode, "go": go("e2e", "-n", str(N), "-reps", "5" if q else "15", "-mode", mode),
                         "py": py("e2e", "-n", str(N), "-reps", "3" if q else "7", "-mode", mode)})
    for n in ([500, 2000] if q else [1000, 10000, 50000]):
        print(f"• scaling n={n}", flush=True)
        R["scaling"].append({"n": n, "go": go("e2e", "-n", str(n), "-reps", "5"), "py": py("e2e", "-n", str(n), "-reps", "3" if n >= 50000 else "5")})
    for n in ([500] if q else [1000, 10000]):
        print(f"• deepeval evaluate() n={n}", flush=True)
        R["evaluate"].append({"n": n, "py": py("evaluate", "-n", str(n), "-reps", "3")})

    # ---- cold start + peak RSS (whole process) -------------------------
    print("• cold start", flush=True)
    reps_g, reps_p = (5, 3) if q else (30, 10)
    cg = [wall_rss(GO_CMD("cold", "-n", "1", "-reps", "1")) for _ in range(reps_g)]
    cp = [wall_rss(PY_CMD("cold", "-n", "1", "-reps", "1")) for _ in range(reps_p)]
    R["cold"] = {"go_s": [x[0] for x in cg], "py_s": [x[0] for x in cp], "go_rss_mb": statistics.median(x[1] for x in cg),
                 "py_rss_mb": statistics.median(x[1] for x in cp)}
    for n in ([2000] if q else [10000, 50000]):
        print(f"• peak RSS n={n}", flush=True)
        g = [wall_rss(GO_CMD("e2e", "-n", str(n), "-reps", "1")) for _ in range(3)]
        p = [wall_rss(PY_CMD("e2e", "-n", str(n), "-reps", "1")) for _ in range(3)]
        R["rss"].append({"n": n, "go_mb": statistics.median(x[1] for x in g), "py_mb": statistics.median(x[1] for x in p)})

    # ---- I/O-bound: simulated 50ms agent latency -----------------------
    LAT = 0.05
    n_lat = 200 if q else 1000
    for w in ([16] if q else [16, 64, 256]):
        print(f"• latency c={w}", flush=True)
        R["latency"].append({"workers": w, "n": n_lat, "latency_ms": LAT * 1000,
                             "go": go("latency", "-n", str(n_lat), "-reps", "3", "-workers", str(w), "-latency", "50ms"),
                             "py": py("latency", "-n", str(n_lat), "-reps", "3", "-workers", str(w), "-latency", str(LAT))})

    os.makedirs(os.path.join(HERE, "results"), exist_ok=True)
    out = os.path.join(HERE, "results", "raw-quick.json" if q else "raw.json")
    json.dump(R, open(out, "w"), indent=1)
    print("wrote", out)

if __name__ == "__main__":
    main()
