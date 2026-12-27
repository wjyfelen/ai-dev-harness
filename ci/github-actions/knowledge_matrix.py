"""Run Go tests from each Git revision on both code revisions, without editing the checkout."""
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

import knowledge_probes


def git(*args):
    return subprocess.check_output(["git", *args])


def tree(rev):
    if (not re.fullmatch("[0-9a-f]{40}", rev) or rev == "0"*40
            or git("cat-file", "-t", rev).strip() != b"commit"):
        raise ValueError("Need two accessible Git commits")
    files = {}
    for row in git("ls-tree", "-rz", rev).split(b"\0"):
        if not row:
            continue
        meta, name = row.split(b"\t", 1)
        mode, kind, oid = meta.decode().split()
        if mode not in ("100644", "100755") or kind != "blob":
            raise ValueError("Unsupported symlink or submodule")
        files[name.decode()] = oid
    return files


def test_asset(path):
    return path.endswith("_test.go") or "testdata" in Path(path).parts


def materialize(root, code, tests):
    files = {p: oid for p, oid in code.items() if not test_asset(p)}
    files.update({p: oid for p, oid in tests.items() if test_asset(p)})
    request = "".join(oid + "\n" for oid in files.values()).encode()
    raw = subprocess.check_output(["git", "cat-file", "--batch"], input=request)
    pos = 0
    for name, oid in files.items():
        end = raw.index(b"\n", pos)
        actual, kind, length = raw[pos:end].decode().split()
        if actual != oid or kind != "blob" or Path(name).is_absolute() or ".." in Path(name).parts:
            raise ValueError("Invalid snapshot entry")
        pos = end + 1
        dest = root / name
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_bytes(raw[pos:pos + int(length)])
        pos += int(length) + 1


def outcomes(proc):
    tests, packages, started = {}, {}, set()
    abnormal = False
    for line in proc.stdout.splitlines():
        event = json.loads(line)
        name, action = event.get("Test"), event["Action"]
        if action == "output":
            if re.search(r"panic:|fatal error:|\[build failed\]", event.get("Output", "")):
                abnormal = True
            continue
        if name and action == "run":
            started.add(event["Package"] + "#" + name)
        if action not in ("pass", "fail", "skip"):
            continue
        if name:
            tests[event["Package"] + "#" + name] = action
        else:
            packages[event["Package"]] = action
    failed = sorted(k for k, v in tests.items() if v == "fail")
    if abnormal or not packages or not tests or set(tests) != started:
        state = "incompatible"
    elif "skip" in tests.values() or "skip" in packages.values():
        state = "skipped"
    elif proc.returncode == 0 and not failed and set(packages.values()) == {"pass"}:
        state = "pass"
    elif proc.returncode == 1 and failed and all(any(t.startswith(p + "#") for t in failed)
                                               for p, v in packages.items() if v == "fail") and "fail" in packages.values():
        state = "test_failure"
    else:
        state = "incompatible"
    return dict(state=state, tests=tests, failed=failed)


def coverage(profile, changes):
    # Go cover reports statement blocks. A hit never proves both sides of a branch.
    seen = set()
    for row in profile.splitlines():
        match = re.fullmatch(r"(.+):(\d+)\.\d+,(\d+)\.\d+ (\d+) (\d+)", row)
        if not match:
            continue
        name, start, end, count, hits = match.groups()
        if int(count) and int(hits):
            for path, line in changes:
                if (name == path or name.endswith("/" + path)) and int(start) <= line <= int(end):
                    seen.add((path, line))
    return sorted(f"{p}:{n}" for p, n in changes - seen)


def run_cell(code, tests, source, changes):
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp) / "repo"
        materialize(root, code, tests)
        profile = Path(tmp) / "cover.out"
        env = {key: os.environ[key] for key in ("PATH", "GOROOT", "GOCACHE", "GOMODCACHE", "TMPDIR")
               if key in os.environ}
        env.update(HOME=tmp, GOPROXY="off", GOTOOLCHAIN="local", GOENV="off", GOWORK="off")
        target = "./..." if source == "." else "./" + source + "/..."
        try:
            proc = subprocess.run([os.getenv("HARNESS_CMD_GO", "go"), "test", "-json", "-count=1",
                                   "-timeout=75s", "-coverpkg=" + target, "-coverprofile=" + str(profile), target],
                                  cwd=root, env=env, capture_output=True, timeout=100)
            result = outcomes(proc)
            result["uncovered"] = coverage(profile.read_text() if profile.exists() else "", changes)
            return result
        except subprocess.TimeoutExpired:
            return dict(state="timeout")
        except (ValueError, OSError, KeyError):
            return dict(state="incompatible")


def changed_lines(before, after, files):
    old, new = set(), set()
    for path in files:
        diff = git("diff", "--no-ext-diff", "--no-textconv", "--no-renames", "-U0",
                   before, after, "--", ":(literal)" + path)
        i = j = None
        for row in diff.decode().splitlines():
            match = re.match(r"^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@", row)
            if match:
                a, _, b, _ = match.groups()
                i, j = int(a), int(b)
            elif i is not None and row.startswith("-"):
                if row[1:].strip() and not row[1:].strip().startswith("//"):
                    old.add((path, i))
                i += 1
            elif j is not None and row.startswith("+"):
                if row[1:].strip() and not row[1:].strip().startswith("//"):
                    new.add((path, j))
                j += 1
    return old, new


def matrix(before, after, old, new, source, files):
    previous, current = changed_lines(before, after, files)
    cells = {"old_old": run_cell(old, old, source, previous),
            "old_new": run_cell(old, new, source, previous),
            "new_old": run_cell(new, old, source, current),
            "new_new": run_cell(new, new, source, current)}
    if (cells["new_new"]["state"] == "pass" and cells["old_old"]["state"] == "pass"
            and cells["old_new"]["state"] == "test_failure"):
        candidate = cells["new_new"]
        candidate["probes"] = knowledge_probes.verify(new, new, source, current, candidate["tests"],
                                                       materialize, outcomes)
    return cells
