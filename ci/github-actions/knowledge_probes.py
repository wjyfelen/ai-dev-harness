"""Additional checks of a green candidate. Instrument and mutate only disposable trees."""
import json
import os
from pathlib import Path
import re
import secrets
import subprocess


def points(root, changes):
    inputs = {}
    for name, line in sorted(changes):
        if name not in inputs:
            inputs[name] = dict(Source=(root / name).read_bytes().decode(), Lines=[])
        inputs[name]["Lines"].append(line)
    if not inputs:
        return []
    program = Path(__file__).resolve().parent / "probes/main.go"
    raw = subprocess.check_output(["go", "run", str(program)], input=json.dumps(inputs).encode(), timeout=90)
    return [dict(p, file=name) for name, items in json.loads(raw).items() for p in items]


def observations(stdout, nonce):
    result = set()
    for line in stdout.splitlines():
        event = json.loads(line)
        match = re.fullmatch(nonce + r" (true|false)", event.get("Output", "").strip())
        if match and event.get("Action") == "output":
            result.add(match[1])
    return sorted(result)


def probe(point, run, tests):
    # The nonce is per execution. Never infer hits from test names or line coverage.
    if point["Kind"] == "branch":
        nonce = "HARNESS_" + secrets.token_hex(16)
        def wrap(expr):
            return ('(func(v bool) bool { println("' + nonce + '",v); return v })(' + expr + ')')
        proc, outcome = run(wrap)
        seen = observations(proc.stdout, nonce)
        ok = outcome["state"] == "pass" and outcome["tests"] == tests and seen == ["false", "true"]
        return dict(observed=seen, state=outcome["state"], verified=ok)
    if point["Kind"] == "threshold":
        trials = []
        for delta in (-1, 1):
            value = int(point["Literal"]) + delta
            _, outcome = run(lambda _: "(" + str(value) + ")")
            failed = outcome["failed"]
            caught = (outcome["state"] == "test_failure" and bool(failed)
                      and all(tests.get(name) == "pass" for name in failed))
            trials.append(dict(value=value, state=outcome["state"], failed=failed, caught=caught))
        return dict(trials=trials, verified=all(t["caught"] for t in trials))
    return dict(verified=False, state="unsupported")


def verify(code, tests, source, changes, baseline, materialize, outcomes):
    import tempfile
    def run(change):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp) / "repo"
            materialize(root, code, tests)
            file = root / point["file"]
            data = file.read_bytes()
            start, end = point["Start"], point["End"]
            file.write_bytes(data[:start] + change(data[start:end].decode()).encode() + data[end:])
            env = {k: os.environ[k] for k in ("PATH", "GOROOT", "GOCACHE", "GOMODCACHE", "TMPDIR") if k in os.environ}
            env.update(HOME=tmp, GOPROXY="off", GOTOOLCHAIN="local", GOENV="off", GOWORK="off")
            target = "./..." if source == "." else "./" + source + "/..."
            proc = subprocess.run([os.getenv("HARNESS_CMD_GO", "go"), "test", "-json", "-count=1",
                                   "-timeout=30s", target], cwd=root, env=env, capture_output=True, timeout=40)
            return proc, outcomes(proc)

    results = []
    try:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            materialize(root, code, tests)
            planned = points(root, changes)
        if sum(2 if p["Kind"] == "threshold" else 1 for p in planned) > 8:
            return dict(status="budget_exceeded", points=planned)
        for point in planned:
            results.append(dict(point, **probe(point, run, baseline)))
    except (subprocess.SubprocessError, OSError, ValueError, KeyError):
        return dict(status="unavailable", points=results)
    status = "verified" if all(p["verified"] for p in results) else "probe_gap"
    return dict(status=status if results else "not_applicable", points=results)
