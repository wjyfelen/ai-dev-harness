import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import knowledge_pr as pr


class ProposalTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(temp.name)
        self.folder = Path("report")
        self.folder.mkdir()
        self.name = "knowledge/domains/coupon/base/use.md"
        path = Path(self.name)
        path.parent.mkdir(parents=True)
        path.write_text("---\ntype: base\nstatus: OFFICIAL\n---\nOnly carts count.\n")
        self.edit = dict(path=self.name, old="Only carts count.", new="Only paid carts count.")
        self.plan = dict(Files=["order.go"], Recheck={self.name: []}, EntryPoints={})
        (self.folder / "event.txt").write_text("mode=incremental\n")
        env = patch.dict(os.environ, GITHUB_OUTPUT="output", GITHUB_REPOSITORY="owner/repo",
                         GITHUB_RUN_ID="123")
        env.start()
        self.addCleanup(env.stop)

    def propose(self, edits, decision):
        (self.folder / "knowledge-update.json").write_text(json.dumps(self.plan))
        with patch.object(pr, "cmd", return_value="diff"), patch.object(
                pr, "ask", side_effect=[dict(edits=edits), dict(decision=decision, reason="test")]) as ask:
            pr.prepare(self.folder, "before", "after")
            return [call.args[0] for call in ask.call_args_list]

    def test_approval(self):
        self.assertEqual(self.propose([self.edit], "approve"), ["draft", "review"])
        self.assertEqual(Path("output").read_text(), "approved=true\n")
        with self.assertRaisesRegex(ValueError, "Stale"):
            pr.apply(self.folder, "before", "newer")

    def test_no_changes(self):
        self.assertEqual(self.propose([], "approve"), ["draft", "review"])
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

    def test_only_create_draft(self):
        with patch.object(pr, "cmd", side_effect=[self.name, "", "after", "tree", "", "", "", "draft"]) as cmd:
            pr.publish("before", "after")
            self.assertIn("--force-with-lease=refs/heads/knowledge/auto-after:", cmd.call_args_list[-2].args)
            self.assertEqual(cmd.call_args.args[:4], ("gh", "pr", "create", "--draft"))
