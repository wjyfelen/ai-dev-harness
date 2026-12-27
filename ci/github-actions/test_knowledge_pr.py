import hashlib
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import knowledge_pr as pr


class ProposalTest(unittest.TestCase):
    def setUp(self):
        guard = patch.object(pr.deletion, "enforce")
        self.guard = guard.start()
        self.addCleanup(guard.stop)
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(temp.name)
        self.folder = Path("report")
        self.folder.mkdir()
        self.behavior = dict(before="before", after="after", module="demo", status="confirmed_change",
                             manual=False, witnesses=["demo#TestApply"],
                             cells={"old_new": {"failed": ["demo#TestApply"]}},
                             acceptance=dict(requirement="REQ", criteria="Only paid carts count.", owner="owner",
                                             tests=["demo#TestApply"]))
        (self.folder / "intent.json").write_text(json.dumps(self.behavior))
        self.name = "knowledge/domains/coupon/base/use.md"
        path = Path(self.name)
        path.parent.mkdir(parents=True)
        path.write_text("---\ntype: base\nstatus: OFFICIAL\n---\nOnly carts count.\n")
        self.edit = dict(path=self.name, old="Only carts count.", new="Only paid carts count.")
        self.edit["claim"] = dict(subject="cart", scope="order", condition="paid",
                                  before="cart", after="paid cart", unit="none")
        self.edit["evidence"] = ["old", "new", "test"]
        facts = {k: dict(Revision=v, Document=self.name, Symbol="order_test.go#TestApply" if k == "test" else "order.go#Apply",
                         Kind="test" if k == "test" else "function", Text="pass" if k == "test" else k)
                 for k, v in (("old", "before"), ("new", "after"), ("test", "after"))}
        doc = dict(Digest=hashlib.sha256(path.read_bytes()).hexdigest(), IDs=list(facts))
        self.bundle = dict(Before="before", After="after", Facts=facts, Gaps=[], Documents={self.name: doc})
        (self.folder / "evidence.json").write_text(json.dumps(self.bundle))
        (self.folder / "approved.json").unlink(missing_ok=True)
        self.plan = dict(Files=["order.go"], Recheck={self.name: []}, EntryPoints={})
        (self.folder / "event.txt").write_text("mode=incremental\n")
        env = patch.dict(os.environ, GITHUB_OUTPUT="output", GITHUB_REPOSITORY="owner/repo",
                         GITHUB_RUN_ID="123", RUNNER_TEMP=".",
                         KNOWLEDGE_INTENT=json.dumps(dict(self.behavior["acceptance"], before="before", after="after")))
        env.start()
        self.addCleanup(env.stop)

    def propose(self, edits, decision, blind=None):
        (self.folder / "knowledge-update.json").write_text(json.dumps(self.plan))
        with patch.object(pr, "cmd", return_value="diff"), patch.object(
                pr, "ask", side_effect=[dict(edits=edits if blind is None else blind),
                                                   dict(edits=edits), dict(decision=decision, reason="test")]) as ask:
            pr.prepare(self.folder, "before", "after")
            if not ask.call_count:
                return []
            self.assertNotIn("edits", ask.call_args_list[0].args[1])
            self.assertNotIn("independent", ask.call_args_list[1].args[1])
            return [call.args[0] for call in ask.call_args_list]

    def test_other_document_cannot_disappear(self):
        second = self.name.replace("use.md", "other.md")
        Path(second).write_bytes(Path(self.name).read_bytes())
        original = self.bundle["Documents"][self.name]
        self.bundle["Documents"][second] = dict(original, IDs=["x"+k for k in original["IDs"]])
        self.bundle["Facts"].update({"x"+k: dict(v, Document=second) for k, v in self.bundle["Facts"].items()})
        (self.folder / "evidence.json").write_text(json.dumps(self.bundle))
        self.plan["Recheck"][second] = ["skills/checkout/SKILL.md"]
        with self.assertRaisesRegex(ValueError, "acceptance"):
            self.propose([self.edit], "approve")
        self.set_criteria(self.name + " => " + self.edit["new"] + "\n" + second + " => Other rule.")
        with self.assertRaisesRegex(ValueError, "Missing Base disposition"):
            self.propose([self.edit], "approve")
        self.assertFalse((self.folder / "approved.json").exists())
        self.set_criteria(self.name + " => " + self.edit["new"] + "\n" + second + " => [unchanged] Same conditions")
        self.propose([self.edit], "approve")
        decision = json.loads((self.folder / "risk.json").read_text())
        self.assertEqual(decision["level"], "L3")
        self.assertEqual(decision["unchanged"], {second: "Same conditions"})

    def set_criteria(self, criteria):
        self.behavior["acceptance"]["criteria"] = criteria
        (self.folder / "intent.json").write_text(json.dumps(self.behavior))
        os.environ["KNOWLEDGE_INTENT"] = json.dumps(dict(self.behavior["acceptance"], before="before", after="after"))

    def test_approved_models_do_not_override_criteria(self):
        self.propose([self.edit], "approve")
        self.set_criteria("Only unpaid carts count.")
        with self.assertRaisesRegex(ValueError, "Acceptance differs"):
            self.propose([self.edit], "approve")
        self.assertFalse((self.folder / "approved.json").exists())

    def test_bad_evidence(self):
        for refs in (["old", "new", "fake"], ["new", "new", "test"], []):
            with self.assertRaises(ValueError):
                self.propose([{**self.edit, "evidence": refs}], "approve")
        for field, value in (("Document", "other.md"), ("Text", "skip"), ("Revision", "before")):
            with patch.dict(self.bundle["Facts"]["test"], {field: value}), self.assertRaises(ValueError):
                pr.validate([self.edit], self.bundle, [self.name], "before", "after")
        with self.assertRaises(ValueError):
            pr.validate([self.edit], self.bundle, [self.name], "before", "later")

    def test_blind_disagreement(self):
        for other in ([], [{**self.edit, "new": "Only 77 paid carts count."}]):
            with self.assertRaisesRegex(ValueError, "differ"):
                self.propose([self.edit], "approve", other)
            self.assertTrue((self.folder / "manual.json").exists())
            self.assertFalse((self.folder / "approved.json").exists())

    def test_condition_disagreement(self):
        other = dict(self.edit, claim=dict(self.edit["claim"], condition="unpaid"))
        with self.assertRaisesRegex(ValueError, "differ"):
            self.propose([self.edit], "approve", [other])

    def test_removed_text_blocks_approved_models(self):
        self.edit["new"] = "Only carts."
        with self.assertRaisesRegex(ValueError, "removal"):
            self.propose([self.edit], "approve")
        self.assertFalse((self.folder / "approved.json").exists())
        self.assertEqual(json.loads((self.folder / "risk.json").read_text())["level"], "L3")

    def test_removed_source_skips_draft(self):
        self.guard.side_effect = ValueError("manual")
        with patch.object(pr, "ask") as ask:
            with self.assertRaisesRegex(ValueError, "manual"):
                pr.prepare(self.folder, "before", "after")
            ask.assert_not_called()
        self.assertFalse(Path("output").exists())

    def test_stale_requirement_blocks_before_model(self):
        with patch.dict(os.environ, KNOWLEDGE_INTENT="{}"), patch.object(pr, "ask") as ask:
            (self.folder / "knowledge-update.json").write_text(json.dumps(self.plan))
            with self.assertRaisesRegex(ValueError, "Unconfirmed business intent"):
                pr.prepare(self.folder, "before", "after")
            ask.assert_not_called()
        self.assertFalse((self.folder / "approved.json").exists())

    def test_approval(self):
        self.assertEqual(self.propose([self.edit], "approve"), ["blind", "draft", "review"])
        self.assertEqual(json.loads((self.folder / "risk.json").read_text())["level"], "L2")
        self.assertEqual(Path("output").read_text(), "approved=true\n")
        with self.assertRaisesRegex(ValueError, "Stale"):
            pr.apply(self.folder, "before", "newer")

    def test_no_changes(self):
        with self.assertRaisesRegex(ValueError, "no proposed update"):
            self.propose([], "approve")
        self.plan["Files"] = []
        self.assertEqual(self.propose([], "approve"), [])
        self.assertFalse(Path("output").exists())

    def test_manual_review(self):
        for verdict in ["reject", "uncertain", None]:
            with self.assertRaises(ValueError):
                self.propose([self.edit], verdict)
        self.assertFalse((self.folder / "approved.json").exists())

    def test_scope(self):
        for bad in [dict(path="../outside"), dict(old="status: OFFICIAL"), dict(new="<img>")]:
            with self.assertRaises(ValueError):
                pr.render([{**self.edit, **bad}], self.plan["Recheck"])
        with self.assertRaises(ValueError):
            pr.render([self.edit, self.edit], self.plan["Recheck"])

    def test_existing_pr(self):
        with patch.object(pr, "cmd", side_effect=[self.name, "existing"]) as cmd:
            pr.publish("before", "after")
            self.assertEqual(cmd.call_count, 2)

    def test_stale_main(self):
        with patch.object(pr, "cmd", side_effect=[self.name, "", "newer"]):
            with self.assertRaisesRegex(ValueError, "advanced"):
                pr.publish("before", "after")

    def test_downstream_forces_draft_even_if_proposal_claims_l1(self):
        Path("knowledge-report").mkdir()
        Path("knowledge-report/approved.json").write_text(json.dumps(dict(edits=[self.edit], level="L1")))
        with patch.dict(os.environ, KNOWLEDGE_AUTO_MAX="L1"), patch.object(
                pr.downstream, "inspect", return_value=dict(manual=True, Invalid=[])) as scan, patch.object(
                pr.downstream, "summary", return_value="review FAQ"), patch.object(
                pr.auto, "protected", side_effect=AssertionError("must not enable auto")), patch.object(
                pr, "cmd", side_effect=[self.name, "", "after", "tree", "", "", "", "draft"]) as cmd:
            pr.publish("before", "after")
            scan.assert_called_once_with("before", "tree", [self.name])
            self.assertIn("--draft", cmd.call_args.args)
            self.assertIn("review FAQ", cmd.call_args.args[-1])

    @patch.object(pr.downstream, "inspect", return_value=dict(manual=False, Invalid=[]))
    def test_only_create_draft(self, inspect):
        Path("knowledge-report").mkdir()
        Path("knowledge-report/approved.json").write_text(json.dumps(dict(edits=[self.edit])))
        with patch.object(pr, "cmd", side_effect=[self.name, "", "after", "tree", "", "", "", "draft"]) as cmd:
            pr.publish("before", "after")
            self.assertIn("--force-with-lease=refs/heads/knowledge/auto-after:", cmd.call_args_list[-2].args)
            self.assertEqual(cmd.call_args.args[:4], ("gh", "pr", "create", "--draft"))
