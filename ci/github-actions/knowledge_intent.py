"""Test-first evidence. Match independent approvals to the observed behavior."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys

from knowledge_matrix import git, matrix, test_asset, tree
from knowledge_deletion import history


def leaf_failures(cell):
    # A failing Go subtest also marks its ancestors failed. Drop the summary rows.
    failed = set(cell["failed"])
    parents = {name[:i] for name in set(cell.get("tests", {})) | failed
               for i, ch in enumerate(name) if ch == "/" and "#" in name[:i]}
    return failed - parents


def compare(cells, changed_tests):
    for name in ("old_old", "new_new"):
        if cells[name]["state"] != "pass":
            return name + "_not_green"
    if any(cell["state"] not in ("pass", "test_failure") for cell in cells.values()):
        return "cross_unverified"
    if any(cells[key]["uncovered"] for key in ("old_old", "new_new")):
        return "coverage_gap"
    probes = cells["new_new"].get("probes", {})
    if probes and probes["status"] not in ("verified", "not_applicable"):
        return "branch_or_boundary_gap"
    for cross, reference in (("old_new", "new_new"), ("new_old", "old_old")):
        cell = cells[cross]
        if any(cells[reference]["tests"].get(t) != "pass" for t in cell["failed"]):
            return "test_not_comparable"
    if cells["new_old"]["failed"] and not cells["old_new"]["failed"]:
        return "new_tests_not_discriminating"
    if cells["old_new"]["failed"] or cells["new_old"]["failed"]:
        if not changed_tests:
            return "inconsistent_replay"
        return "behavior_candidate"
    return "no_observed_difference"


def match(record, report):
    return (isinstance(record, dict) and all(record.get(k) == report[k] for k in ("before", "after"))
            and all(isinstance(record.get(k), str) and record[k].strip()
                    for k in ("requirement", "criteria", "owner"))
            and isinstance(record.get("tests"), list) and bool(report["witnesses"])
            and all(isinstance(t, str) for t in record["tests"])
            and sorted(record["tests"]) == report["witnesses"])


def approval(report):
    # The runner supplies the GitHub result. Never use the proposal as an approval source.
    try:
        auto = json.loads(os.getenv("REVIEWED_INTENT") or "{}")
        if not isinstance(auto, dict):
            return None
        manual = json.loads(os.getenv("KNOWLEDGE_INTENT") or "{}")
        if auto.get("source") == "github":
            if (isinstance(manual, dict) and all(manual.get(k) == report[k] for k in ("before", "after"))
                    and (not match(manual, report) or manual["criteria"] != auto["criteria"])):
                return None
            if not match(auto, report):
                return None
            return auto
        if match(manual, report):
            return {key: manual[key] for key in ("requirement", "criteria", "owner", "tests")}
    except (ValueError, TypeError):
        pass
    return None


def historical_context(before, files):
    # The changed implementation may not be mentioned by name in a business case.
    # Walk old anchors and their reverse references before examining the new test run.
    old = history(before, [{"Path": p} for p in files])
    prior = {}
    for path, row in old.items():
        record = {"blob": row["blob"], "anchors": row["evidence"]}
        if path.startswith("eval/cases/") and path.endswith(".json"):
            case = json.loads(git("cat-file", "blob", row["blob"]))
            record["expected_behavior"] = case.get("expected_behavior")
            record["assertions"] = case.get("assertions", [])
        prior[path] = record
    return prior


def inspect(before, after):
    old, new = tree(before), tree(after)
    key = "knowledge/entries.json"
    source = json.loads(git("cat-file", "blob", new[key]))["source"]
    prior = json.loads(git("cat-file", "blob", old[key]))["source"]
    if (source != prior or not re.fullmatch(r"[A-Za-z0-9_./-]+", source)
            or source.startswith("/") or ".." in source.split("/")):
        raise ValueError("Source boundary changed or invalid")
    module = re.search(r'(?m)^module\s+"?([^"\s]+)', git("cat-file", "blob", new["go.mod"]).decode())
    if not module:
        raise ValueError("Unknown Go module")
    changed = sorted(p for p in old.keys() | new.keys() if old.get(p) != new.get(p))
    scoped = [p for p in changed if source == "." or p.startswith(source + "/")]
    code = [p for p in scoped if p.endswith(".go") and not test_asset(p)]
    tests = [p for p in scoped if test_asset(p)]
    evaluation = [p for p in changed if p.startswith(("eval/cases/", "eval/baselines/"))]
    report = dict(before=before, after=after, source=source, module=module[1], implementation=code, tests=tests,
                  evaluations=evaluation, witnesses=[], cells={}, status="not_applicable", manual=False)
    # Capture old assertions before running the changed code. Keep file coordinates for replay.
    report["artifacts"] = {p: {"old": old.get(p), "new": new.get(p)} for p in tests + evaluation}
    if code or tests:
        report["prior"] = historical_context(before, code + tests)
        report["test_inventory"] = {}
        for p in sorted(old.keys() | new.keys()):
            if p.endswith("_test.go") and (source == "." or p.startswith(source + "/")):
                report["test_inventory"][p] = {"old": old.get(p), "new": new.get(p)}
    review_files = [p for p in tests if p.endswith("_test.go")] + evaluation
    if review_files:
        diff = git("diff", "--no-ext-diff", "--no-textconv", "--no-renames", "-U3",
                   before, after, "--", *[":(literal)" + p for p in review_files])
        report["test_diff"] = diff[:32000].decode(errors="replace")
        if len(diff) > 32000:
            report["truncated"] = True
    if not code and not tests:
        if evaluation:
            report.update(status="evaluation_review", manual=True)
        return report
    cells = matrix(before, after, old, new, source, code)
    status = compare(cells, tests)
    report.update(cells=cells, status=status, manual=True)
    if status == "behavior_candidate":
        report["witnesses"] = sorted({t for c in ("old_new", "new_old") for t in leaf_failures(cells[c])})
        record = approval(report)
        if not record:
            try:
                source_record = json.loads(os.getenv("REVIEWED_INTENT") or "{}")
                default = "witness_mismatch" if source_record else "manual_required"
                if match(source_record, report):
                    default = "manual_conflict"
                error = source_record.get("error", default)
                report["intent_gap"] = error if re.fullmatch("[a-z_]+", error) else "unavailable"
            except (ValueError, AttributeError, TypeError):
                report["intent_gap"] = "unavailable"
        if record and code and not report.get("truncated"):
            report.update(acceptance=record, manual=False, status="confirmed_change")
    elif status == "no_observed_difference" and not evaluation and not tests:
        # A green matrix without a distinguishing case cannot authorize a new rule.
        report["status"] = "no_distinguishing_test"
    return report


def verify_targets(report, edits, facts):
    # A change in another test cannot validate this edit. Match package and test.
    witnesses = leaf_failures(report["cells"]["old_new"])
    for edit in edits:
        tests = [facts[key]["Symbol"] for key in edit["evidence"] if facts[key]["Kind"] == "test"]

        def matches(ref):
            file, _, name = ref.partition("#")
            package = str(Path(file).parent)
            prefix = report["module"] + ("" if package == "." else "/" + package)
            return prefix + "#" + name in witnesses

        if not any(matches(test) for test in tests):
            raise ValueError("No distinguishing test for this knowledge edit")


def require_confirmed(report, before, after):
    if (report.get("before"), report.get("after")) != (before, after) or report.get("manual") is not False:
        raise ValueError("Missing or stale business intent")
    if (report.get("status") != "confirmed_change" or not report.get("acceptance")
            or approval(report) != report["acceptance"]):
        raise ValueError("Unconfirmed business intent")


def main(before, after, folder):
    folder.mkdir(parents=True, exist_ok=True)
    try:
        report = inspect(before, after)
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError):
        report = dict(before=before, after=after, manual=True, status="unavailable", cells={})
    (folder / "intent.json").write_text(json.dumps(report, ensure_ascii=False, sort_keys=True, indent=2))
    if os.getenv("GITHUB_OUTPUT"):
        with open(os.environ["GITHUB_OUTPUT"], "a") as out:
            print("manual=" + str(report["manual"]).lower(), file=out)
    if report["manual"]:
        print("::warning::Business intent needs review: " + report["status"] + ". See intent.json.")
        for name, data in (("risk.json", dict(level="L3", reason=report["status"])),
                           ("manual.json", dict(after=after, error=report["status"]))):
            if not (folder / name).exists():
                (folder / name).write_text(json.dumps(data))
    if os.getenv("GITHUB_STEP_SUMMARY"):
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as out:
            print("### Business intent · " + report["status"], file=out)
            source = report.get("acceptance", {})
            if source.get("source") == "github":
                print(f"- Reviewed PR #{source['pr']} · review {source['review']}", file=out)
            if report.get("intent_gap"):
                print("- Approval gap · " + report["intent_gap"], file=out)
            probes = report["cells"].get("new_new", {}).get("probes")
            if probes:
                print("- Branch and boundary checks · " + probes["status"], file=out)
            for name, cell in report["cells"].items():
                print("- " + name + " (code / tests) · " + cell["state"], file=out)


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2], Path(sys.argv[3]))
