"""Classify unapproved AST overlaps. Never create exceptions or edit Base files."""
from collections import Counter
import json
import os
from pathlib import Path
import subprocess
import sys

from knowledge_pr import read_base, request_json, require

ACTIONS = {
    "duplicate": "保留一份权威定义，其他文档改用引用",
    "complementary": "合并同一规则的条件与证据，检查下游引用",
    "independent": "负责人核实各自分支，在 MR 按指纹登记独立依据",
    "conflict": "阻断，领域负责人对照实现和测试裁决",
    "uncertain": "阻断，补充证据后由领域负责人裁决",
    "duplicate_implementation": "共用一个 Base，列出全部锚点，提请代码负责人收拢逻辑",
}
PROMPT = """Compare ALL documents against the supplied Go functions by object, scope,
condition and outcome. Output Chinese reasons. Use duplicate for the same rule,
complementary for parts of one rule, independent only for independently changeable
rules with distinct evidence, duplicate_implementation only for one rule repeated
in distinct functions, conflict for contradictory claims, uncertain for incomplete
evidence or mixed classifications. Never approve a change. Return exactly
{"decision":"...","reason":"...","quotes":{"each document path":"verbatim body quote"},
"lines":{"each function id":[absolute evidence line numbers]}}. No markdown."""


def evidence(report, key, symbol):
    primary, *paths = report["Review"][key]
    require(primary == symbol and len(set(paths)) >= 2 and
            paths == report["Owners"][primary], "Inconsistent overlap group")
    docs = {p: "".join(read_base(p)) for p in paths}
    functions = {}
    for name, owners in report["Owners"].items():
        if not docs.keys() & set(owners):
            continue
        block = report["Blocks"][name]
        path = Path(name.split("#", 1)[0])
        require(path.suffix == ".go" and path.resolve() == path.absolute()
                and Path.cwd() in path.resolve().parents, "Invalid Go source")
        lines = path.read_text(encoding="utf8").split("\n")
        start, end = block["Start"], block["End"]
        require(1 <= start <= end <= len(lines), "Invalid source range")
        functions[name] = {str(i): lines[i-1] for i in range(start, end+1)}
    require(primary in functions, "No source")
    return dict(primary=primary, documents=docs, functions=functions)


def classify(data):
    result = request_json("REVIEW_MODEL", PROMPT, data)
    require(set(result) == {"decision", "reason", "quotes", "lines"}, "Unexpected response")
    decision, reason = result["decision"], result["reason"]
    require(decision in ACTIONS and isinstance(reason, str) and 0 < len(reason.strip()) <= 1200,
            "Invalid classification")
    require(decision != "duplicate_implementation" or len(data["functions"]) > 1,
            "Expected multiple implementations")
    quotes, lines = result["quotes"], result["lines"]
    require(quotes.keys() == data["documents"].keys() and lines.keys() == data["functions"].keys(),
            "Incomplete citations")
    for path, quote in quotes.items():
        body = data["documents"][path].partition("\n---\n")[2]
        require(isinstance(quote, str) and 3 <= len(quote.strip()) <= 500 and quote in body,
                "Invalid quotation")
    for name, numbers in lines.items():
        require(isinstance(numbers, list) and 1 <= len(numbers) <= 20 and
                all(type(n) is int and data["functions"][name].get(str(n), "").strip()
                    for n in numbers), "Invalid code reference")
    return result


def review(report):
    rows = []
    for error in report["Errors"] or []:
        if not error.startswith("LLM_REVIEW_REQUIRED "):
            continue
        _, key, symbol = error.split(" ", 2)
        try:
            require(len(rows) < 20, "Review budget exceeded")
            data = evidence(report, key, symbol)
            verdict = classify(data)
        except Exception as exc:
            # A failure on one group must not hide the others or leak service payloads.
            verdict = dict(decision="uncertain", reason="人工复核，证据或模型调用异常 " + type(exc).__name__)
        rows.append(dict(fingerprint=key, symbol=symbol, documents=report["Review"].get(key, [])[1:],
                         action=ACTIONS[verdict["decision"]], **verdict))
    return rows


def main(path):
    if path is None:
        proc = subprocess.run(["harness", "tool", "knowledge-map", "check"],
                              stdout=subprocess.PIPE, check=False)
        require(proc.returncode in (0, 1), "Map unavailable")
        report = json.loads(proc.stdout)
    else:
        report = json.loads(path.read_text())
    rows = review(report)
    payload = json.dumps(rows, ensure_ascii=False, indent=2)
    if path is None:
        print(payload)
    else:
        path.with_name("adjudication.json").write_text(payload + "\n")
    counts = Counter(row["decision"] for row in rows)
    summary = "Base overlaps requiring review: %d. " % len(rows)
    summary += ", ".join(f"{k}: {v}" for k, v in sorted(counts.items()))
    print(summary, file=sys.stderr)
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
            print("\n" + summary + " See adjudication.json.", file=out)
    return int(bool(report["Errors"] or report["Missing"]))


if __name__ == "__main__":
    sys.exit(main(Path(sys.argv[1]) if len(sys.argv) > 1 else None))
