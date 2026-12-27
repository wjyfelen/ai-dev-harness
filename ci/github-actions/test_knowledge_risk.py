import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import knowledge_automerge as auto
import knowledge_risk as risk
from knowledge_pr import prepare


class RiskTests(unittest.TestCase):
    def setUp(self):
        guard = patch("knowledge_deletion.enforce")
        guard.start()
        self.addCleanup(guard.stop)
        self.name = "knowledge/domains/coupon/base/window.md"
        self.sym = "rule.go#Window"
        self.rules = {self.name: dict(symbol=self.sym, template="可用 {hours} 小时。")}
        facts = {}
        for rev, number in (("old", 7), ("new", 10)):
            facts[rev] = dict(Revision=rev, Document=self.name, Kind="function", Symbol=self.sym,
                              Text="func Window() time.Duration { return %d * time.Hour }" % number)
        facts["test"] = dict(Revision="new", Document=self.name, Kind="test",
                             Symbol="rule_test.go#TestWindow", Text="pass")
        self.bundle = dict(Before="old", After="new", Facts=facts, Gaps=[],
                           Documents={self.name: dict(IDs=list(facts), Consumers=[])})
        self.plan = dict(Recheck={self.name: []}, Files=["rule.go"], EntryPoints={})
        self.expected = risk.fixed_edits(self.bundle, [self.name], self.rules)

    def test_l1_without_model(self):
        import hashlib
        with tempfile.TemporaryDirectory() as tmp:
            self.addCleanup(os.chdir, os.getcwd())
            os.chdir(tmp)
            path = Path(self.name)
            path.parent.mkdir(parents=True)
            path.write_text("---\ntype: base\nstatus: OFFICIAL\n---\n可用 7 小时。\n")
            self.bundle["Documents"][self.name]["Digest"] = hashlib.sha256(path.read_bytes()).hexdigest()
            Path("knowledge/merge-rules.json").write_text(json.dumps(self.rules))
            Path("evidence.json").write_text(json.dumps(self.bundle))
            Path("knowledge-update.json").write_text(json.dumps(self.plan))
            Path("event.txt").write_text("mode=incremental")
            approval = dict(requirement="REQ", criteria="10 hours", owner="owner", tests=["demo#TestWindow"])
            behavior = dict(before="old", after="new", module="demo", status="confirmed_change",
                            manual=False, witnesses=approval["tests"], acceptance=approval,
                            cells={"old_new": {"failed": approval["tests"]}})
            Path("intent.json").write_text(json.dumps(behavior))
            record = json.dumps(dict(approval, before="old", after="new"))
            with patch.dict(os.environ, GITHUB_OUTPUT="out", KNOWLEDGE_INTENT=record), patch("knowledge_pr.ask") as ask, patch(
                    "knowledge_pr.cmd", side_effect=["diff", ""]):
                prepare(Path("."), "old", "new")
            ask.assert_not_called()
            proposal = json.loads(Path("approved.json").read_text())
            self.assertEqual(proposal["level"], "L1")
            self.assertEqual(proposal["edits"][0]["new"], "可用 10 小时。")

    def test_fixed_acceptance_is_exact(self):
        edits = list(self.expected.values())
        for criteria in ("12 hours", "10 minutes", "not 10 hours", "12 小时", "12 -> 10 hours", "[unchanged] ok"):
            with self.assertRaises(ValueError):
                risk.verify_scope(edits, self.expected, self.plan, criteria)
        for criteria in ("10 hours", "10 小时", "可用 10 小时。"):
            self.assertEqual(risk.verify_scope(edits, self.expected, self.plan, criteria), {})

    def test_coverage_guard(self):
        self.plan["Recheck"]["other"] = []
        self.assertEqual(risk.classify(list(self.expected.values()), self.expected,
                                       self.bundle, self.plan, False)["level"], "L3")
        for bad in ("a => x", "a => x\na => y", "a => x\nb => [unchanged]"):
            with self.assertRaises(ValueError):
                risk.dispositions(bad, {"a", "b"}, {})

    def test_no_assumed_unit(self):
        for text in ("func Window() int {return 10}", "func Window() time.Duration {return 10*time.Minute}"):
            self.bundle["Facts"]["new"]["Text"] = text
            self.assertFalse(risk.fixed_edits(self.bundle, [self.name], self.rules))

    def test_highest_level_and_dependencies(self):
        edits = list(self.expected.values())
        self.assertEqual(risk.classify(edits, self.expected, self.bundle, self.plan, False)["level"], "L1")
        self.bundle["Documents"]["other"] = dict(Consumers=[])
        self.plan["Recheck"]["other"] = []
        edits.append(dict(path="other", old="a", new="ab", claim=dict(subject="cart", scope="orders", condition="paid",
                                                 before="all", after="paid", unit="none")))
        self.assertEqual(risk.classify(edits, self.expected, self.bundle, self.plan, True)["level"], "L2")
        self.plan["Recheck"]["other"] = ["SKILL.md"]
        self.assertEqual(risk.classify(edits, self.expected, self.bundle, self.plan, True)["level"], "L3")

    def test_ceiling(self):
        for ceiling in (None, "true", "L3", "L1", "L2"):
            self.assertFalse(risk.eligible("L3", ceiling))
            self.assertEqual(risk.eligible("L2", ceiling), ceiling == "L2")
            self.assertEqual(risk.eligible("L1", ceiling), ceiling in ("L1", "L2"))


class MergeAPITests(unittest.TestCase):
    def setUp(self):
        guard = patch("knowledge_deletion.enforce")
        self.guard = guard.start()
        self.addCleanup(guard.stop)
        env = patch.dict(os.environ, GITHUB_REPOSITORY="org/repo", KNOWLEDGE_PR_TOKEN="fake")
        env.start()
        self.addCleanup(env.stop)
        self.url = "https://github.com/org/repo/pull/12"
        self.pr = dict(state="open", draft=False, mergeable_state="clean", mergeable=True,
                       head=dict(ref="knowledge/auto-base", sha="head", repo=dict(full_name="org/repo")),
                       base=dict(ref="main", sha="base"))
        self.run = dict(head_sha="head", status="completed", conclusion="success",
                        pull_requests=[dict(number=12, base=self.pr["base"], head=self.pr["head"])])
        self.responses = [self.pr, dict(workflow_runs=[self.run]), dict(tree=dict(sha="tree")), dict(strict=True, contexts=["evidence"]),
                          dict(object=dict(sha="base")), dict(merged=True, sha="merged")]

    def test_exact_merge(self):
        with patch.object(auto, "api", side_effect=self.responses) as api:
            auto.finish(self.url, "base", "head", 1, before="before", tree="tree")
            self.assertIn("sha=head", api.call_args.args)
            self.assertEqual(api.call_args.args[0], "pulls/12/merge")

    def test_deletion_overrides_green_checks(self):
        for results in ([ValueError("deleted source")], [None, ValueError("deleted knowledge")]):
            self.guard.side_effect = results
            with patch.object(auto, "api", side_effect=self.responses) as api, self.assertRaises(ValueError):
                auto.finish(self.url, "base", "head", 1, before="before", tree="tree")
            self.assertFalse(any("/merge" in call.args[0] for call in api.call_args_list))

    def test_guardrails(self):
        for i, bad in ((0, dict(self.pr, draft=True)), (0, dict(self.pr, mergeable_state="blocked")),
                       (1, dict(workflow_runs=[])),
                       (1, dict(workflow_runs=[dict(self.run, conclusion="failure")])),
                       (2, dict(tree=dict(sha="wrong"))), (3, dict(strict=False, contexts=["evidence"])), (3, dict(strict=True, contexts=[])),
                       (4, dict(object=dict(sha="newer")))):
            results = self.responses.copy()
            results[i] = bad
            with patch.object(auto, "api", side_effect=results) as api, self.assertRaises(ValueError):
                auto.finish(self.url, "base", "head", 1, before="before", tree="tree")
            self.assertFalse(any("/merge" in call.args[0] for call in api.call_args_list))
