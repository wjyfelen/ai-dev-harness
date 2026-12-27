"""Downstream review tasks from two immutable Git graphs, without model calls."""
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
    if not tasks and not report["Invalid"]:
        return ""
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
        lines.append(f"- {safe(task['Kind'])} · {task['State']} · {task['Action']}")
        if task["RetainedLines"]:
            routes.append("旧文匹配行 " + ", ".join(map(str, task["RetainedLines"][:12])))
        lines.extend("    - " + row for row in routes)
    if report["Invalid"]:
        lines.append("失效引用阻断合入，先修复引用并重新检查。")
    return "\n".join(lines)[:16000]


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
        return
    print("::warning::L3 downstream review required. See downstream.json.")
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
            print(summary(report), file=out)
    if report["Invalid"] or os.getenv("GITHUB_EVENT_NAME") == "merge_group" or os.getenv("NATIVE_AUTO") == "true":
        raise SystemExit("Invalid references or automated merge with downstream dependencies")


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2], Path(sys.argv[3]))
