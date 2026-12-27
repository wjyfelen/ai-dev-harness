"""Classify unapproved AST overlaps. Never create exceptions or edit Base files."""
from collections import Counter
import json
import os
from pathlib import Path
import subprocess
import sys

from knowledge_pr import read_base, request_json, require, select_facts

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
"evidence":["supplied function ID for each document and symbol"]}. Never invent references."""


def evidence(report, key, symbol, bundle):
    primary, *paths = report["Review"][key]
    require(primary == symbol and len(set(paths)) >= 2 and
            paths == report["Owners"][primary], "Inconsistent overlap group")
    docs = {p: "".join(read_base(p)) for p in paths}
    facts = select_facts(bundle, paths, bundle["After"])
    functions = {key: f for key, f in facts.items() if f["Kind"] == "function" and
                 f["Revision"] == bundle["After"]}
    expected = {(name, p) for name, owners in report["Owners"].items() for p in owners if p in docs}
    require(expected == {(f["Symbol"], f["Document"]) for f in functions.values()} and
            all((primary, p) in expected for p in paths), "Incomplete function evidence")
    return dict(primary=primary, documents=docs, functions=functions)


def classify(data):
    result = request_json("REVIEW_MODEL", PROMPT, data)
    require(set(result) == {"decision", "reason", "quotes", "evidence"}, "Unexpected response")
    decision, reason = result["decision"], result["reason"]
    require(decision in ACTIONS and isinstance(reason, str) and 0 < len(reason.strip()) <= 1200,
            "Invalid classification")
    require(decision != "duplicate_implementation" or len({f["Symbol"] for f in data["functions"].values()}) > 1,
            "Expected multiple implementations")
    quotes, refs = result["quotes"], result["evidence"]
    require(quotes.keys() == data["documents"].keys() and isinstance(refs, list) and
            set(refs) == set(data["functions"]),
            "Incomplete citations")
    for path, quote in quotes.items():
        body = data["documents"][path].partition("\n---\n")[2]
        require(isinstance(quote, str) and 3 <= len(quote.strip()) <= 500 and quote in body,
                "Invalid quotation")
    return result


def review(report, bundle):
    rows = []
    for error in report["Errors"] or []:
        if not error.startswith("LLM_REVIEW_REQUIRED "):
            continue
        _, key, symbol = error.split(" ", 2)
        try:
            require(len(rows) < 20, "Review budget exceeded")
            data = evidence(report, key, symbol, bundle)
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
        proc = subprocess.run(["harness", "tool", "knowledge-evidence"], stdout=subprocess.PIPE)
        require(proc.returncode in (0, 1), "Evidence unavailable")
        bundle = json.loads(proc.stdout)
    else:
        report = json.loads(path.read_text())
        bundle = json.loads(path.with_name("evidence.json").read_text())
    require(bundle["After"] == subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip(),
            "Evidence version mismatch")
    rows = review(report, bundle)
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
