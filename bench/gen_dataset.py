#!/usr/bin/env python3
"""Deterministic benchmark dataset: JSONL of tool-trajectory cases.

Each row: id, input, expected (tools the golden requires), called (tools the
agent actually called), category (why the pair differs). Both harnesses read
this exact file, so every comparison runs on identical data.
"""
import hashlib, json, random, sys

POOL = ["search", "fetch", "calc", "email", "db_query", "summarize", "book", "refund"]

def gen(n, seed=20261212):
    rnd = random.Random(seed)
    for i in range(n):
        k = rnd.randint(1, 5)
        expected = [rnd.choice(POOL) for _ in range(k)] if rnd.random() < 0.25 else rnd.sample(POOL, k)
        called = list(expected)
        r = rnd.random()
        if r < 0.40:
            cat = "identical"
        elif r < 0.52:
            cat = "reordered"
            for _ in range(5):
                rnd.shuffle(called)
                if called != expected:
                    break
            if called == expected:
                cat = "identical"
        elif r < 0.64:
            cat = "extra_call"
            called.insert(rnd.randint(0, len(called)), rnd.choice(POOL))
        elif r < 0.76 and len(called) > 1:
            cat = "missing_call"
            called.pop(rnd.randrange(len(called)))
        elif r < 0.84:
            cat = "wrong_tool"
            j = rnd.randrange(len(called))
            called[j] = rnd.choice([t for t in POOL if t != called[j]])
        elif r < 0.89:
            cat = "no_tools"
            called = []
        else:
            cat = "dup_called"          # same tool called twice
            j = rnd.randrange(len(called))
            called.insert(j, called[j])
        yield {"id": f"c{i}", "input": f"question {i}", "expected": expected, "called": called, "category": cat}

if __name__ == "__main__":
    n = int(sys.argv[1]) if len(sys.argv) > 1 else 50000
    out = sys.argv[2] if len(sys.argv) > 2 else "cases.jsonl"
    h = hashlib.sha256()
    with open(out, "w") as f:
        for row in gen(n):
            line = json.dumps(row, separators=(",", ":")) + "\n"
            h.update(line.encode())
            f.write(line)
    print(f"{out}: {n} rows sha256={h.hexdigest()[:16]}")
