"""Compare Git snapshots before any LLM or automatic merge decision."""
from collections import Counter
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def git(*args):
    return subprocess.check_output(["git", *args])


def removed_text(old, new):
    # Plain numeric substitutions and pure insertions retain the old structure.
    # Ambiguous rewrites are deliberately sent to a person.
    normalize = lambda s: re.sub(r"[0-9]+", "#", s)
    remaining = iter(normalize(new))
    return any(c not in remaining for c in normalize(old))


def lost(old, new, path=""):
    if type(old) is not type(new):
        return [path]
    if isinstance(old, dict):
        gaps = []
        for key, value in old.items():
            child = path + "/" + key
            gaps.extend([child] if key not in new else lost(value, new[key], child))
        return gaps
    if isinstance(old, list):
        # Compare by content including multiplicity, even when lengths match.
        def entries(items):
            return Counter(json.dumps(v, sort_keys=True, ensure_ascii=False) for v in items)
        return [path] if entries(old) - entries(new) else []
    return [path] if old != new else []


def snapshot(before, after):
    for ref in (before, after):
        if not re.fullmatch(r"[0-9a-f]{40}", ref) or ref == "0"*40 or git("cat-file", "-t", ref).strip() not in (b"commit", b"tree"):
            raise ValueError("Unknown snapshot")
    raw = git("diff", "--raw", "--no-renames", "--no-abbrev", "-z", before, after, "--").split(b"\0")
    events, sources, blobs = [], [], {}
    for header, filename in zip(raw[::2], raw[1::2]):
        path = filename.decode()
        mode, dest, left, right, status = header.decode().split()
        if status == "A":
            continue
        blobs[path] = dict(old=left, new=right)
        if status == "D" or mode[1:] != dest:
            events.append(dict(Path=path, Kind="file-removed-or-replaced"))
        if mode[1:] not in ("100644", "100755"):
            events.append(dict(Path=path, Kind="nonregular-change"))
            continue
        try:
            old = git("cat-file", "blob", left).decode()
            new = "" if status == "D" else git("cat-file", "blob", right).decode()
        except (UnicodeError, subprocess.CalledProcessError):
            events.append(dict(Path=path, Kind="unreadable-change"))
            continue
        if path.endswith(".go"):
            sources.append(dict(Path=path, Old=old, New=new))
        elif path.endswith(".json") and status != "D":
            try:
                for field in lost(json.loads(old), json.loads(new)):
                    events.append(dict(Path=path, Kind="json-evidence-removed-or-replaced", Field=field))
            except ValueError:
                events.append(dict(Path=path, Kind="unreadable-json"))
        elif removed_text(old, new):
            events.append(dict(Path=path, Kind="content-removed-or-rewritten"))
    if sources:
        scanner = os.getenv("DELETION_SCANNER")
        command = [scanner] if scanner else ["go", "run", str(Path(__file__).parent / "deletion/main.go")]
        output = subprocess.check_output(command, input=json.dumps(sources).encode(), timeout=120)
        events.extend(json.loads(output))
    for event in events:
        event.update(blobs[event["Path"]])
    return sorted(events, key=lambda x: (x["Path"], x["Kind"], x.get("Symbol", "")))


def history(before, events):
    # Use the old tree, including removed documents and tests. Keep object
    # coordinates in the artifact, not raw source or credentials.
    affected = {e["Path"] for e in events}
    symbols = {e["Path"] + "#" + e["Symbol"] for e in events if e.get("Symbol")}
    rows, objects = {}, {}
    for record in git("ls-tree", "-rz", before).split(b"\0"):
        if not record:
            continue
        meta, name = record.split(b"\t", 1)
        path = name.decode()
        objects[path] = meta.split()[-1].decode()
        if not path.endswith((".md", ".json")) or not (path.startswith(("knowledge/", "eval/"))
                or path.endswith(("SKILL.md", "SCENARIO.md"))):
            continue
        blob = meta.split()[-1].decode()
        body = git("cat-file", "blob", blob).decode(errors="replace")
        refs = re.findall(r'(?m)^\s*-\s+(?:(?:code|test):\s*)?["\x27]?([^\s"\x27]+)', body)
        rows[path] = (blob, body, refs)
    result = {}
    case_ids = {Path(p).stem for p in affected if p.startswith("eval/cases/")}
    while True:
        last = len(affected)
        for path, (blob, body, refs) in rows.items():
            if path in result:
                continue
            if path.startswith("eval/") and any(case in body for case in case_ids):
                affected.add(path)
            if path in affected or any(ref in symbols or ref.split("#")[0] in affected for ref in refs) or (
                    path.startswith("eval/") and any(p in body for p in affected if p.endswith(".md"))):
                if path.startswith("eval/cases/"):
                    case_ids.add(Path(path).stem)
                evidence = {r: objects.get(r.split("#")[0]) for r in refs if ".go#" in r}
                result[path] = dict(blob=blob, references=refs, evidence=evidence)
                affected.add(path)
        if len(affected) == last:
            return result


def report(before, after):
    try:
        events = snapshot(before, after)
        old = history(before, events) if events else {}
    except (OSError, ValueError, subprocess.SubprocessError):
        events, old = [{"Kind": "snapshot-unavailable"}], {}
    return dict(before=before, after=after, manual=bool(events), events=events, historical=old)


def enforce(before, after):
    if snapshot(before, after):
        raise ValueError("L3: removal or uncertain change requires a manual merge")


def main():
    before, after, target = sys.argv[1:]
    result = report(before, after)
    folder = Path(target)
    folder.mkdir(parents=True, exist_ok=True)
    (folder / "deletion.json").write_text(json.dumps(result, ensure_ascii=False, indent=2))
    if os.getenv("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a") as out:
            print("manual=" + str(result["manual"]).lower(), file=out)
    if not result["manual"]:
        return
    (folder / "risk.json").write_text(json.dumps(dict(level="L3", reason="deletion-review")))
    (folder / "manual.json").write_text(json.dumps(dict(after=after, error="deletion-review")))
    print("::warning::L3: manual merge only. Inspect deletion.json, prior tests and evaluation cases.")
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
            print("### L3 · 必须人工合入\n核对 deletion.json 中的历史证据、单测、评测和下游引用。", file=out)
            for kind, count in Counter(e["Kind"] for e in result["events"]).items():
                print(f"- {kind} · {count}", file=out)
    if (os.getenv("GITHUB_EVENT_NAME") == "merge_group" or os.getenv("NATIVE_AUTO") == "true"
            or os.getenv("BOT_PROPOSAL") == "true"):
        raise SystemExit("L3 requires a manual PR outside automation and merge queues")


if __name__ == "__main__":
    main()
