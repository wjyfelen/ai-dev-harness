import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import knowledge_gaps as gaps


class GapTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.items = []
        self.head = "a" * 40
        env = patch.dict(os.environ, GITHUB_REPOSITORY="owner/repo", GITHUB_RUN_ID="123")
        env.start()
        self.addCleanup(env.stop)

    def api(self, path, payload=None):
        if path == "commits/main":
            return {"sha": self.head}
        if payload is None:
            return [self.items]
        if path == "issues":
            self.items.append(dict(payload, number=len(self.items)+1, state="open", user={"login": gaps.BOT}))
        else:
            self.items[int(path.split("/")[1])-1].update(payload)

    def run_sync(self, reasons, after=None):
        data = dict(After=self.head, Documents={"rule": {}}, Gaps=reasons)
        (self.root / "evidence.json").write_text(json.dumps(data))
        with patch.object(gaps, "api", self.api):
            gaps.sync(self.root, after or self.head)

    def test_downstream_with_deletion(self):
        (self.root / "deletion.json").write_text('{"manual":true}')
        (self.root / "downstream.json").write_text('{"manual":true,"Tasks":[{}]}')
        self.run_sync([])
        self.run_sync([])
        self.assertEqual(len(self.items), 2)
        self.assertTrue(any("下游联动" in item["body"] for item in self.items))

    def test_lifecycle(self):
        self.run_sync(["TEST_FAIL cart TestCart"])
        self.run_sync(["TEST_SKIP cart TestCart"])
        self.assertEqual(len(self.items), 1)
        self.assertIn("TEST_SKIP", self.items[0]["body"])
        self.run_sync([])
        self.assertEqual(self.items[0]["state"], "open")
        (self.root / "verified").touch()
        self.run_sync([])
        self.assertEqual(self.items[0]["state"], "closed")
        self.run_sync(["TEST_FAIL cart TestCart"])
        self.assertEqual(self.items[0]["state"], "open")

    def test_manual_and_human_issues(self):
        (self.root / "manual.json").touch()
        self.run_sync(["NO_TEST rule"])
        (self.root / "manual.json").unlink()
        self.items[-1]["user"]["login"] = "human"
        (self.root / "verified").touch()
        self.run_sync([])
        self.assertEqual([i["state"] for i in self.items], ["open", "open"])

    def test_intent_gap_requires_manual_closure(self):
        record = self.root / "intent.json"
        record.write_text(json.dumps(dict(manual=True, status="behavior_candidate")))
        self.run_sync([])
        self.assertIn("behavior_candidate", self.items[0]["body"])
        record.unlink()
        (self.root / "verified").touch()
        self.run_sync([])
        self.assertEqual(self.items[0]["state"], "open")

    def test_stale_and_incomplete(self):
        self.run_sync(["NO_TEST rule"], "old")
        self.assertFalse(self.items)
        self.run_sync(["NO_TEST rule"])
        (self.root / "evidence.json").write_text("{}")
        with patch.object(gaps, "api", self.api):
            gaps.sync(self.root, self.head)
        self.assertEqual(len(self.items), 2)
        self.assertEqual(self.items[0]["state"], "open")
