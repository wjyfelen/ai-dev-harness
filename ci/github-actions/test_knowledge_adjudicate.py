import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import knowledge_adjudicate as audit


class ReviewTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(tmp.name)
        self.symbol = "rule.go#Apply"
        Path("rule.go").write_text("package rule\nfunc Apply() bool { return true }\n")
        self.paths = ["knowledge/domains/cart/base/" + s + ".md" for s in ("a", "b")]
        Path(self.paths[0]).parent.mkdir(parents=True)
        for path in self.paths:
            Path(path).write_text("---\ntype: base\nstatus: OFFICIAL\n---\n始终生效\n")
        self.report = dict(Review={"key": [self.symbol, *self.paths]},
                           Owners={self.symbol: self.paths},
                           Blocks={self.symbol: dict(Start=2, End=2)},
                           Errors=["LLM_REVIEW_REQUIRED key " + self.symbol], Missing=None)
        self.bundle = dict(After="head", Documents={}, Facts={})
        for path in self.paths:
            self.bundle["Documents"][path] = dict(Digest=hashlib.sha256(Path(path).read_bytes()).hexdigest(),
                                                   IDs=[path])
            self.bundle["Facts"][path] = dict(Document=path, Kind="function", Symbol=self.symbol,
                                               Revision="head", Text="return true")
        self.answer = dict(decision="duplicate", reason="两份规则相同",
                           quotes=dict.fromkeys(self.paths, "始终生效"), evidence=self.paths.copy())

    def test_each_category(self):
        for category in ("duplicate", "complementary", "independent", "conflict", "uncertain"):
            with patch.object(audit, "request_json", return_value=dict(self.answer, decision=category)) as ask:
                row, = audit.review(self.report, self.bundle)
                self.assertEqual(row["decision"], category)
                self.assertEqual(row["action"], audit.ACTIONS[category])
                self.assertEqual(row["fingerprint"], "key")
                self.assertIn("return true", ask.call_args.args[2]["functions"][self.paths[0]]["Text"])

    def test_no_repeated_approval(self):
        self.report["Errors"] = None
        with patch.object(audit, "request_json") as ask:
            self.assertEqual(audit.review(self.report, self.bundle), [])
            ask.assert_not_called()

    def test_unverified_claims(self):
        for change in ({"decision": "approve"}, {"quotes": {}}, {"reason": ""},
                       {"quotes": dict.fromkeys(self.paths, "虚构的内容")},
                       {"evidence": ["fake"]}, {"decision": "duplicate_implementation"}):
            with patch.object(audit, "request_json", return_value={**self.answer, **change}):
                self.assertEqual(audit.review(self.report, self.bundle)[0]["decision"], "uncertain")

    def test_multiple_implementations(self):
        Path("other.go").write_text(Path("rule.go").read_text())
        other = "other.go#Apply"
        self.report["Owners"][other] = self.paths[:1]
        self.report["Blocks"][other] = dict(Start=2, End=2)
        self.answer["evidence"].append(other)
        self.bundle["Facts"][other] = dict(self.bundle["Facts"][self.paths[0]], Symbol=other)
        self.bundle["Documents"][self.paths[0]]["IDs"].append(other)
        self.answer["decision"] = "duplicate_implementation"
        with patch.object(audit, "request_json", return_value=self.answer):
            self.assertIn("收拢", audit.review(self.report, self.bundle)[0]["action"])

    def test_failure_and_independence_stay_blocked(self):
        path = Path("coverage.json")
        path.write_text(json.dumps(self.report))
        Path("evidence.json").write_text(json.dumps(self.bundle))
        for response in (TimeoutError(), {}, dict(self.answer, decision="independent")):
            with patch.object(audit, "request_json", side_effect=[response]), patch.object(
                    audit.subprocess, "check_output", return_value="head"):
                self.assertEqual(audit.main(path), 1)
                rows = json.loads(Path("adjudication.json").read_text())
                self.assertEqual(rows[0]["decision"], "independent" if response and
                                 isinstance(response, dict) else "uncertain")
                self.assertFalse(Path("knowledge/entries.json").exists())

    def test_missing_source(self):
        self.bundle["Facts"].clear()
        with patch.object(audit, "request_json") as ask:
            self.assertEqual(audit.review(self.report, self.bundle)[0]["decision"], "uncertain")
            ask.assert_not_called()
