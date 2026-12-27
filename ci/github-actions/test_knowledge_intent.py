import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import knowledge_intent as intent
import knowledge_matrix as matrix


def cell(status="pass", failed=None):
    return dict(state=status, failed=failed or [], tests={"demo/cart#TestUse": status}, uncovered=[])


class CrossChecks(unittest.TestCase):
    def setUp(self):
        self.cells = {k: cell() for k in ("old_old", "old_new", "new_old", "new_new")}

    def test_inconclusive_crosses(self):
        for state in ("incompatible", "skipped", "timeout"):
            self.cells["old_new"] = cell(state)
            self.assertEqual(intent.compare(self.cells, True), "cross_unverified")

    def test_diagonals(self):
        for name in ("old_old", "new_new"):
            with patch.dict(self.cells, {name: cell("test_failure")}):
                self.assertEqual(intent.compare(self.cells, True), name + "_not_green")

    def test_coverage_is_not_a_branch_proof(self):
        gaps = matrix.coverage("demo/cart/use.go:3.2,6.4 2 1\ndemo/cart/use.go:7.1,8.1 1 0",
                               {("cart/use.go", 5), ("cart/use.go", 7)})
        self.assertEqual(gaps, ["cart/use.go:7"])
        self.cells["new_new"]["uncovered"] = gaps
        self.assertEqual(intent.compare(self.cells, True), "coverage_gap")

    def test_weakening(self):
        self.cells["new_old"] = cell("test_failure", ["demo/cart#TestUse"])
        self.assertEqual(intent.compare(self.cells, True), "new_tests_not_discriminating")
        self.cells["old_new"] = cell("test_failure", ["demo/cart#TestUse"])
        self.assertEqual(intent.compare(self.cells, False), "inconsistent_replay")
        self.assertEqual(intent.compare(self.cells, True), "behavior_candidate")

    def test_build_failure(self):
        status = matrix.outcomes(subprocess.CompletedProcess(["go"], 1, stdout=b""))
        self.assertEqual(status["state"], "incompatible")

    def test_unrelated_test(self):
        report = dict(module="demo", cells={"old_new": cell("test_failure", ["demo/cart#TestUse"])})
        facts = {"t": dict(Kind="test", Symbol="other/use_test.go#TestUse")}
        with self.assertRaises(ValueError):
            intent.verify_targets(report, [dict(evidence=["t"])], facts)

    def test_only_failed_leaf_can_support_an_edit(self):
        parent = "demo/cart#TestUse"
        leaf = parent + "/expired/detail"
        cross = dict(failed=[parent, parent+"/expired", leaf])
        report = dict(module="demo", cells={"old_new": cross})
        self.assertEqual(intent.leaf_failures(cross), {leaf})
        for name in ("TestUse", "TestUse/expired", "TestUse/threshold"):
            facts = {"t": dict(Kind="test", Symbol="cart/use_test.go#"+name)}
            with self.assertRaises(ValueError):
                intent.verify_targets(report, [dict(evidence=["t"])], facts)
        facts["t"]["Symbol"] = "cart/use_test.go#TestUse/expired/detail"
        intent.verify_targets(report, [dict(evidence=["t"])], facts)

    def test_only_scoped_confirmation(self):
        record = dict(before="a", after="b", owner="product", criteria="90 qualifies",
                      requirement="REQ-8", tests=["demo/cart#TestUse"])
        report = dict(before="a", after="b", witnesses=record["tests"])
        for wrong in (dict(after="stale"), dict(tests=[]), dict(criteria=""), dict(owner="")):
            with patch.dict(os.environ, KNOWLEDGE_INTENT=json.dumps({**record, **wrong})):
                self.assertIsNone(intent.approval(report))


class ActualGoMatrix(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        cache = subprocess.check_output(["go", "env", "GOCACHE"], text=True).strip()
        env = patch.dict(os.environ, GOCACHE=cache, KNOWLEDGE_INTENT="")
        env.start()
        self.addCleanup(env.stop)
        os.chdir(tmp.name)
        matrix.git("init", "-q")
        matrix.git("config", "user.name", "test")
        matrix.git("config", "user.email", "test@example.org")
        Path("knowledge").mkdir()
        Path("knowledge/entries.json").write_text('{"source":"cart"}')
        Path("go.mod").write_text("module demo\ngo 1.20\n")
        Path("cart").mkdir()
        self.code = Path("cart/use.go")
        self.test = Path("cart/use_test.go")
        self.code.write_text("package cart\nfunc Use(n int) bool { return n >= 100 }\n")
        self.test.write_text('package cart\nimport "testing"\nfunc TestUse(t *testing.T){\n'
                             'if Use(90) { t.Fatal("unexpected") }; if !Use(100) { t.Fatal("boundary") }}\n')
        Path("knowledge/rule.md").write_text('---\nevidence:\n  - code: "cart/use.go#Use"\n---')
        Path("eval/cases").mkdir(parents=True)
        Path("eval/cases/prior.json").write_text(json.dumps(dict(path="knowledge/rule.md",
                                                    expected_behavior="90 below threshold")))
        self.before = self.commit()

    def commit(self):
        matrix.git("add", "-A")
        matrix.git("commit", "-qm", "fixture")
        return matrix.git("rev-parse", "HEAD").decode().strip()

    def test_only_ninety_does_not_cover_boundary(self):
        self.code.write_text(self.code.read_text().replace("100", "80"))
        self.test.write_text(self.test.read_text().replace("if Use(90)", "if !Use(90)"))
        report = intent.inspect(self.before, self.commit())
        self.assertEqual(report["status"], "branch_or_boundary_gap")
        probes = report["cells"]["new_new"]["probes"]["points"]
        self.assertEqual(probes[0]["observed"], ["true"])
        self.assertEqual([t["caught"] for t in probes[1]["trials"]], [False, False])

    def test_real_boundary(self):
        self.code.write_text(self.code.read_text().replace("100", "80"))
        self.test.write_text(self.test.read_text().replace("if Use(90)", "if !Use(90) || Use(79) || !Use(80)"))
        after = self.commit()
        report = intent.inspect(self.before, after)
        self.assertEqual(report["status"], "behavior_candidate", report)
        self.assertEqual([c["state"] for c in report["cells"].values()],
                         ["pass", "test_failure", "test_failure", "pass"])
        self.assertIn("!Use(90)", report["test_diff"])
        self.assertEqual(report["cells"]["new_new"]["probes"]["status"], "verified")
        self.assertEqual(report["prior"]["eval/cases/prior.json"]["expected_behavior"], "90 below threshold")
        self.assertTrue(report["manual"])
        approval = dict(before=self.before, after=after, tests=["demo/cart#TestUse"],
                        owner="product", requirement="REQ", criteria="90 now qualifies")
        with patch.dict(os.environ, KNOWLEDGE_INTENT=json.dumps(approval)):
            verified = intent.inspect(self.before, after)
            intent.require_confirmed(verified, self.before, after)
            self.assertFalse(verified["manual"])
        github = dict(approval, source="github", pr=9, head="c"*40, review=123,
                      reason="campaign", approved_at="2026-01-02T00:00:00+00:00")
        with patch.dict(os.environ, REVIEWED_INTENT=json.dumps(github)):
            verified = intent.inspect(self.before, after)
            intent.require_confirmed(verified, self.before, after)
            self.assertEqual(verified["acceptance"]["pr"], 9)
        self.assertEqual(matrix.git("status", "--porcelain"), b"")

    def test_evaluation_only(self):
        Path("eval/cases/one.json").write_text('{"expected_behavior":"updated"}')
        report = intent.inspect(self.before, self.commit())
        self.assertEqual(report["status"], "evaluation_review")
        self.assertIn("expected_behavior", report["test_diff"])
        self.assertTrue(report["manual"])
