"""Downstream review tasks from two immutable Git graphs, without model calls."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys


def inspect(before, after, mapped):
    scanner = os.getenv("DOWNSTREAM_SCANNER")
    cmd = [scanner] if scanner else ["go", "run", "./ci/github-actions/downstream"]
    data = json.loads(subprocess.check_output([*cmd, before, after], text=True,
                                             input=json.dumps(sorted(mapped)), timeout=180))
    data.update(before=before, after=after, mapped=sorted(mapped),
                manual=bool(data["Tasks"] or data["Invalid"]))
    return data


def safe(text):
    return re.sub(r"[^\w./ -]", "_", text)[:220]


def summary(report):
    tasks = report["Tasks"]
    hints = report.get("Hints") or []
    findings = [f"- {safe(h['Consumer'])} L{h['Line']} → {safe(h['Base'])} ({safe(h['Signal'])})"
                for h in hints[:25]]
    if not tasks and not report["Invalid"]:
        return "\n".join(["### 疑似未声明依赖，请核实", *findings]) if hints else ""
    lines = [f"### 下游联动 · L3 人工复核（{len(tasks)} 项）",
             "逐项记录修改和回归结果，或注明无需修改的依据。详见 downstream.json。"]
    for task in tasks[:30]:
        routes = []
        for key, label in (("Before", "旧"), ("After", "新")):
            route = task[key]
            if route["Chain"]:
                where = ", ".join(map(str, (route["Lines"] or [])[:8])) or "全文"
                chain = " → ".join(safe(p) for p in route["Chain"])
                routes.append(f"{label} {chain}（{where}）")
        if task["State"] == "suspected":
            routes.append(safe(task["Base"]) + " → " + safe(task["Consumer"]))
        lines.append(f"- {safe(task['Kind'])} · {task['State']} · {task['Action']}")
        if task["RetainedLines"]:
            routes.append("旧文匹配行 " + ", ".join(map(str, task["RetainedLines"][:12])))
        lines.extend("    - " + row for row in routes)
    if report["Invalid"]:
        lines.append("失效引用或缺少显式声明会阻断合入，请修复后重新检查。")
    if findings:
        lines.extend(["### 未声明依赖线索", *findings])
    return "\n".join(lines)[:16000]


REVIEW = ".github/knowledge-reviews/"


def task_key(task):
    return task["Base"], task["Consumer"]


def review_template(report):
    # Exclude only the receipt itself so recording a decision cannot change its own fingerprint.
    receipt = REVIEW + report["before"] + ".json"
    diff = subprocess.check_output(["git", "diff", "--raw", "--no-abbrev", "--no-renames", "-z",
                                    report["before"], report["after"], "--", ".", ":(exclude)" + receipt])
    records = []
    for task in report["Tasks"]:
        digest = hashlib.sha256(diff + json.dumps(task, sort_keys=True).encode()).hexdigest()
        records.append(dict(base=task["Base"], consumer=task["Consumer"], fingerprint=digest,
                            decision="", reason="", validation=""))
    return dict(before=report["before"], items=records)


def unique(pairs):
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("Duplicate review fields")
    return result


def validate_review(report, template, review):
    if (not isinstance(review, dict) or set(review) != {"before", "items"}
            or review["before"] != report["before"] or not isinstance(review["items"], list)):
        raise ValueError("Invalid or stale review")
    remaining = {(item["base"], item["consumer"]): item["fingerprint"] for item in template["items"]}
    by_key = {task_key(t): t for t in report["Tasks"]}
    for row in review["items"]:
        if not isinstance(row, dict) or set(row) != {"base", "consumer", "fingerprint", "decision", "reason", "validation"}:
            raise ValueError("Invalid review item")
        key = row["base"], row["consumer"]
        if key not in remaining or remaining.pop(key) != row["fingerprint"]:
            raise ValueError("Duplicate, stale or unrelated item")
        task = by_key[key]
        state = task["State"]
        required = {"deleted": "deleted", "detached": "detached"}.get(
            state, "updated" if task["OldBlob"] != task["NewBlob"] else "unchanged")
        if row["decision"] != required:
            raise ValueError("Disposition inconsistent with Git evidence")
        for field in ("reason", "validation"):
            text = row[field]
            if not isinstance(text, str) or text.strip().lower() in ("", "...", "todo", "n/a", "待定", "待补充"):
                raise ValueError("Missing rationale or validation")
    if remaining:
        raise ValueError(f"Missing {len(remaining)} downstream decisions")


def review_candidate(report, folder):
    path = REVIEW + report["before"] + ".json"
    template = review_template(report)
    (folder / "review-template.json").write_text(json.dumps(template, ensure_ascii=False, indent=2) + "\n")
    try:
        raw = subprocess.check_output(["git", "cat-file", "blob", report["after"] + ":" + path],
                                      stderr=subprocess.PIPE)
        validate_review(report, template, json.loads(raw, object_pairs_hook=unique))
    except (TypeError, ValueError, subprocess.SubprocessError) as exc:
        print("::error::Incomplete downstream review. Fill review-template.json and commit it as " + path)
        raise SystemExit("Downstream review blocked: " + type(exc).__name__) from exc


def main(before, after, folder):
    folder.mkdir(parents=True, exist_ok=True)
    target = folder / "downstream.json"
    try:
        plan = folder / "knowledge-update.json"
        mapped = json.loads(plan.read_text())["Recheck"] if plan.exists() else {}
        report = inspect(before, after, mapped)
    except Exception:
        target.write_text(json.dumps(dict(before=before, after=after, manual=True, unavailable=True)))
        print("::error::Downstream evidence unavailable. Review both Git snapshots manually.")
        raise
    target.write_text(json.dumps(report, ensure_ascii=False, indent=2))
    if not report["manual"]:
        if report.get("Hints") and os.getenv("GITHUB_STEP_SUMMARY"):
            with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
                print(summary(report), file=out)
        return
    print("::warning::L3 downstream review required. See downstream.json.")
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
            print(summary(report), file=out)
    if report["Invalid"] or os.getenv("GITHUB_EVENT_NAME") == "merge_group" or os.getenv("NATIVE_AUTO") == "true":
        raise SystemExit("Invalid references or automated merge with downstream dependencies")
    if os.getenv("GITHUB_EVENT_NAME") == "pull_request":
        review_candidate(report, folder)


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2], Path(sys.argv[3]))
