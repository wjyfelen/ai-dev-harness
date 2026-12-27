"""Risk decisions are derived from verified evidence, never a model-supplied score."""
from knowledge_deletion import removed_text
import json
from pathlib import Path
import re

FIELDS = ("subject", "scope", "condition", "before", "after", "unit")
DURATION = re.compile(r"func\s+(\w+)\s*\(\s*\)\s*time\.Duration\s*\{\s*return\s+"
                      r"([1-9][0-9]*)\s*\*\s*time\.Hour\s*\}")


def claim_key(claim):
    if not isinstance(claim, dict) or set(claim) != set(FIELDS):
        raise ValueError("Incomplete business rule")
    result = []
    for key in FIELDS:
        value = claim[key]
        if not isinstance(value, str) or not 1 <= len(value.strip()) <= 500:
            raise ValueError("Missing business field: " + key)
        result.append(value.strip())
    if result[3] == result[4]:
        raise ValueError("Rule change not established")
    return tuple(result)


def fixed_edits(bundle, paths, rules):
    """Compile only pre-registered, straight-line duration returns, in hours."""
    edits = {}
    for path in paths:
        rule = rules.get(path)
        if not rule:
            continue
        template = rule["template"]
        if template.count("{hours}") != 1 or "{hours} 小时" not in template:
            raise ValueError("Expected an approved hours template")
        facts = {i: bundle["Facts"][i] for i in bundle["Documents"][path]["IDs"]}
        functions = {i: f for i, f in facts.items() if f["Kind"] == "function"}
        if len(functions) != 2 or any(f["Symbol"] != rule["symbol"] for f in functions.values()):
            continue
        values = {}
        for f in functions.values():
            match = DURATION.fullmatch(f["Text"])
            if match and f["Symbol"].endswith("#" + match[1]):
                values[f["Revision"]] = match[2]
        old, new = values.get(bundle["Before"]), values.get(bundle["After"])
        tests = [i for i, f in facts.items() if f["Kind"] == "test" and f["Text"] == "pass"
                 and f["Revision"] == bundle["After"]]
        if old and new and old != new and tests:
            edits[path] = dict(path=path, old=template.replace("{hours}", old),
                               new=template.replace("{hours}", new), evidence=sorted([*functions, *tests]))
    return edits


def policy():
    path = Path("knowledge/merge-rules.json")
    return json.loads(path.read_text()) if path.is_file() else {}


def scope(criteria, paths):
    """One reviewed target per document. Only the approver can declare no change."""
    if len(paths) == 1 and " => " not in criteria:
        return {next(iter(paths)): criteria.strip()}
    targets = {}
    for line in criteria.splitlines():
        name, sep, value = line.partition(" => ")
        if not sep or name not in paths or name in targets or not value.strip():
            raise ValueError("Invalid or duplicate acceptance target")
        targets[name] = value.strip()
    if set(targets) != set(paths):
        raise ValueError("Missing Base acceptance: " + ", ".join(sorted(set(paths) - set(targets))))
    return targets


def dispositions(criteria, paths, expected):
    targets = scope(criteria, paths)
    unchanged = {}
    for path, value in targets.items():
        if value.startswith("[unchanged]"):
            reason = value[len("[unchanged]"):].strip()
            if path in expected or not reason or reason.lower() in ("todo", "...", "n/a"):
                raise ValueError("Unsubstantiated no-change decision: " + path)
            unchanged[path] = reason
    return targets, unchanged


def verify_scope(edits, expected, plan, criteria):
    if any(removed_text(e["old"], e["new"]) for e in edits):
        raise ValueError("L3: a proposed removal requires human action")
    targets, unchanged = dispositions(criteria, plan["Recheck"], expected)
    seen = set(unchanged)
    for edit in edits:
        path = edit["path"]
        if path not in targets or path in seen:
            raise ValueError("Unexpected or duplicate disposition: " + path)
        seen.add(path)
        text = targets[path]
        if path in expected:
            if edit != expected[path]:
                raise ValueError("Fixed change differs from implementation")
            # Accept only the exact rendered rule or a standalone hour value.
            hour = re.fullmatch(r"([1-9][0-9]*) *(?:小时|hours?)", text, re.I)
            values = re.findall(r"(?<![0-9.])([1-9][0-9]*) 小时", edit["new"])
            if hour and values == [hour[1]] and values != re.findall(
                    r"(?<![0-9.])([1-9][0-9]*) 小时", edit["old"]):
                continue
        if text != edit["new"].strip():
            raise ValueError("Acceptance differs from proposed rule: " + path)
    if seen != set(targets):
        raise ValueError("Missing Base disposition: " + ", ".join(sorted(set(targets) - seen)))
    return unchanged


def classify(edits, expected, bundle, plan, reviewed, unchanged=None):
    if not edits or bundle["Gaps"] or plan.get("Errors") or plan.get("Missing"):
        return {"level": "L3", "reason": "missing evidence or failed mapping"}
    levels = {}
    for edit in edits:
        path = edit["path"]
        if removed_text(edit["old"], edit["new"]):
            return {"level": "L3", "reason": "deletion-review"}
        doc = bundle["Documents"][path]
        if path not in plan["Recheck"] or plan["Recheck"].get(path) or doc.get("Consumers"):
            return {"level": "L3", "reason": "unverified downstream impact"}
        if path not in expected and any(k in edit.get("new", "") for k in ("http:", "https:", "](", "![", "<", ">")):
            return {"level": "L3", "reason": "unsupported markup"}
        if path in expected and edit == expected[path]:
            level = "L1"
        elif reviewed and path not in expected:
            claim_key(edit["claim"])
            level = "L2"
        else:
            return {"level": "L3", "reason": "manual review required"}
        levels[path] = max(levels.get(path, level), level)
    untouched = set(unchanged or {})
    if untouched & set(levels) or set(levels) | untouched != set(plan["Recheck"]):
        return {"level": "L3", "reason": "incomplete Base dispositions"}
    if untouched:
        return {"level": "L3", "reason": "verify unchanged Base", "unchanged": unchanged}
    return {"level": max(levels.values()), "documents": levels}


def eligible(level, ceiling):
    return level in ("L1", "L2") and ceiling in ("L1", "L2") and level <= ceiling
