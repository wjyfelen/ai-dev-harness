"""Synchronize bot-owned knowledge alerts with a complete main snapshot."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

MARKER = re.compile(r"^<!-- harness-gap-v1:(snapshot|manual):([a-f0-9]{64}) -->")
BOT = "github-actions[bot]"


def api(path, payload=None):
    args = ["gh", "api", "repos/" + os.environ["GITHUB_REPOSITORY"] + "/" + path]
    if payload is None:
        if path.startswith("issues?"):
            args += ["--paginate", "--slurp"]
        return json.loads(subprocess.check_output(args))
    method = "POST" if path == "issues" else "PATCH"
    subprocess.run([*args, "--method", method, "--input", "-", "--silent"],
                   input=json.dumps(payload).encode(), check=True)


def alerts(folder, after):
    result = {}
    removal = folder / "deletion.json"
    if removal.exists() and json.loads(removal.read_text()).get("manual"):
        result[("manual", "deletion " + after)] = "L3 删除事件，请人工核对原实现、单测、评测和依赖。"
    intent = folder / "intent.json"
    if intent.is_file() and not result:
        behavior = json.loads(intent.read_text())
        if behavior.get("manual"):
            result[("manual", "intent " + after)] = "核对业务意图和新旧测试矩阵 " + behavior["status"] + " " + behavior.get("intent_gap", "")
    downstream = folder / "downstream.json"
    if downstream.is_file():
        review = json.loads(downstream.read_text())
        if review.get("manual"):
            count = len(review.get("Tasks", []))
            detail = "采集失败" if review.get("unavailable") else f"{count} 项待复核"
            result[("manual", "downstream " + after)] = "下游联动 " + detail + " 请查看 downstream.json 并记录处置依据"
    report = folder / "evidence.json"
    try:
        bundle = json.loads(report.read_text())
        if bundle["After"] != after or not bundle["Documents"] or not isinstance(bundle["Gaps"], list):
            raise ValueError("Invalid snapshot")
        gaps = bundle["Gaps"]
    except (OSError, KeyError, ValueError, TypeError):
        result[("snapshot", "collection")] = "证据采集失败，请检查构建与版本。"
        return result, False
    for gap in gaps:
        # Fingerprints and revisions change. Keep the issue tied to the symbol.
        reason = re.sub(r"^(LLM_REVIEW_REQUIRED|NO_IMPLEMENTATION) [0-9a-f]+ ", r"\1 ", gap)
        reason = re.sub(r"^TEST_[A-Z_]+ ", "TEST ", reason)
        kind = "manual" if gap.startswith("NO_IMPLEMENTATION ") else "snapshot"
        result[(kind, reason)] = gap
    if (folder / "manual.json").exists() and not any(kind == "manual" for kind, _ in result):
        result[("manual", "proposal " + after)] = "提案未获验证，请核对独立结论、引用和模型配置。"
    return result, True


def sync(folder, after):
    pending, complete = alerts(folder, after)
    if api("commits/main")["sha"] != after:
        print("Superseded snapshot, skipping issue updates")
        return
    existing = {}
    for page in api("issues?state=all&creator=github-actions%5Bbot%5D&per_page=100"):
        for issue in page:
            marker = MARKER.match(issue.get("body") or "")
            if marker and "pull_request" not in issue and issue["user"]["login"] == BOT:
                existing[marker.groups()] = issue
    run = "https://github.com/" + os.environ["GITHUB_REPOSITORY"] + "/actions/runs/" + os.environ["GITHUB_RUN_ID"]
    for (kind, reason), detail in sorted(pending.items()):
        key = hashlib.sha256(reason.encode()).hexdigest()
        issue = existing.pop((kind, key), None)
        clean = re.sub(r"[^\w ./#-]", " ", detail)[:500]
        body = (f"<!-- harness-gap-v1:{kind}:{key} -->\n知识证据缺口\n\n    {clean}\n\n"
                f"主干提交 `{after}` · [检查报告]({run})\n\n"
                + ("补齐证据并通过全量复验后自动关闭。" if kind == "snapshot" else "需要负责人核实后关闭。"))
        if issue is None:
            api("issues", dict(title="[知识缺口] " + clean[:100], body=body))
        elif issue["body"] != body or issue["state"] != "open":
            api("issues/" + str(issue["number"]), dict(state="open", body=body))
    if complete and not pending and (folder / "verified").is_file():
        for (kind, _), issue in existing.items():
            if kind == "snapshot" and issue["state"] == "open":
                api("issues/" + str(issue["number"]), dict(state="closed", state_reason="completed"))


if __name__ == "__main__":
    sync(Path(os.environ["RUNNER_TEMP"]) / "knowledge-report", os.environ["AFTER"])
