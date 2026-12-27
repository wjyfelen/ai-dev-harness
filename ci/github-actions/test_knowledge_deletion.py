import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import knowledge_advice as advice
import knowledge_deletion as removal
import knowledge_gaps as gaps
import knowledge_risk as risk


class RemovalTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(tmp.name)
        removal.git("init", "-q")
        removal.git("config", "user.name", "test")
        removal.git("config", "user.email", "test@example.org")
        self.base = "knowledge/domains/demo/base/days.md"
        self.faq = "knowledge/domains/demo/faq/days.md"
        self.case = "eval/cases/demo/case-1.json"
        self.baseline = "eval/baselines/demo.json"
        self.put("rule.go", "package x; func Days()int{return 7}")
        self.put("rule_test.go", "package x; func TestDays(){assert(7)}")
        self.put(self.base, '---\nevidence:\n  - code: "rule.go#Days"\n  - test: "rule_test.go#TestDays"\n---\n7 days')
        self.put(self.faq, '---\nknowledge_refs:\n  - ' + self.base + '\n---')
        self.put("skills/use/SKILL.md", '---\nknowledge_refs:\n  - ' + self.base + '\n---')
        self.put("examples/tool/SCENARIO.md", '---\nknowledge_refs:\n  - ' + self.base + '\n---')
        self.put(self.case, json.dumps(dict(path=self.faq, assertions=["age", "limit"])))
        self.put(self.baseline, '{"cases":{"case-1":{"assertions":{"age":true}}}}')
        self.before = self.commit()

    def put(self, path, data):
        file = Path(path)
        file.parent.mkdir(parents=True, exist_ok=True)
        file.write_text(data)

    def commit(self):
        removal.git("add", "-A")
        removal.git("commit", "-qm", "change")
        return removal.git("rev-parse", "HEAD").decode().strip()

    def test_mixed_tree_and_old_dependencies(self):
        self.put("rule.go", "package x; func Window()int{return 7}")
        Path("rule_test.go").unlink()
        Path(self.case).unlink()
        self.put("new.md", "independent change")
        after = self.commit()
        report = removal.report(self.before, after)
        self.assertTrue(report["manual"])
        self.assertIn("function-removed", [e["Kind"] for e in report["events"]])
        for path in (self.base, self.faq, self.case, self.baseline,
                     "skills/use/SKILL.md", "examples/tool/SCENARIO.md"):
            self.assertIn(path, report["historical"])
        self.assertTrue(report["historical"][self.base]["evidence"]["rule_test.go#TestDays"])
        with self.assertRaises(ValueError):
            removal.enforce(self.before, after)

    def test_partial_assertion_and_baseline(self):
        self.put(self.case, json.dumps(dict(path=self.faq, assertions=["age", "other"])))
        self.put(self.baseline, '{"cases":{"case-1":{"assertions":{}}}}')
        rows = removal.snapshot(self.before, self.commit())
        self.assertEqual({r["Path"] for r in rows}, {self.case, self.baseline})

    def test_rename_and_removed_consumers(self):
        Path(self.base).rename("moved.md")
        for p in (self.faq, "skills/use/SKILL.md", "examples/tool/SCENARIO.md"):
            Path(p).unlink()
        self.assertEqual(len({r["Path"] for r in removal.snapshot(self.before, self.commit())}), 4)

    def test_incremental_update(self):
        self.put("rule.go", "package x; func Days()int{return 10}")
        self.put("rule_test.go", "package x; func TestDays(){assert(10)}")
        self.assertFalse(removal.report(self.before, self.commit())["manual"])

    def test_advice_cannot_approve(self):
        Path(self.case).unlink()
        report = removal.report(self.before, self.commit())
        answer = dict(recommendation="retain", references=[self.case], reason="check expectations")
        with patch.object(advice, "request_json", return_value=answer):
            self.assertEqual(advice.suggest(report), answer)
        for bad in (dict(answer, level="L1"), dict(answer, references=["fake"]), dict(answer, edits=[])):
            with patch.object(advice, "request_json", return_value=bad), self.assertRaises(ValueError):
                advice.suggest(report)

    def test_queue_and_native_auto_rejected(self):
        Path(self.base).unlink()
        after = self.commit()
        for env in (dict(NATIVE_AUTO="true"), dict(GITHUB_EVENT_NAME="merge_group"), dict(BOT_PROPOSAL="true")):
            with patch.dict(os.environ, env), patch("sys.argv", ["scan", self.before, after, "out"]):
                with self.assertRaises(SystemExit):
                    removal.main()
        self.assertEqual(json.loads(Path("out/risk.json").read_text())["level"], "L3")
        self.assertIn(("manual", "deletion " + after), gaps.alerts(Path("out"), after)[0])

    def test_unknown_snapshot_and_disguised_removal(self):
        self.assertTrue(removal.report("0"*40, self.before)["manual"])
        edit = dict(path=self.base, old="Keep this rule. Remove this one.", new="Keep this rule.")
        policy = risk.classify([edit], {self.base: edit}, dict(Gaps=[]), {}, True)
        self.assertEqual(policy["level"], "L3")
