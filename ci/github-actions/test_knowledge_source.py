import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import knowledge_intent as intent
import knowledge_source as source


def block(**data):
    return "```knowledge-intent\n" + json.dumps(data) + "\n```"


def connection(*items):
    return dict(nodes=list(items), pageInfo=dict(hasNextPage=False))


class SourceTest(unittest.TestCase):
    def setUp(self):
        self.before, self.after, self.head = "a"*40, "b"*40, "c"*40
        self.repo = "demo/shop"
        self.data = dict(issue=None, reason="new campaign", criteria="90 qualifies", tests=["demo/cart#TestUse"])
        self.review = dict(databaseId=123, author={"__typename": "User", "login": "Owner"},
                           state="APPROVED", submittedAt="2026-01-02T00:00:00Z", commit=dict(oid=self.head))
        self.pr = dict(number=9, mergedAt="2026-01-03T00:00:00Z", baseRefName="main", headRefOid=self.head,
                       mergeCommit=dict(oid=self.after), author=dict(login="dev"),
                       createdAt="2026-01-01T00:00:00Z", lastEditedAt=None, body=block(**self.data),
                       commits=connection(dict(commit=dict(oid=self.head, tree=dict(oid="tree")))),
                       closingIssuesReferences=connection(), reviews=connection(self.review))
        self.issue = dict(number=7, repository=dict(nameWithOwner=self.repo), createdAt=self.pr["createdAt"],
                          lastEditedAt=None, body=block(criteria=self.data["criteria"]))

    def verify(self, **changes):
        args = dict(pr=self.pr, repo=self.repo, before=self.before, after=self.after,
                    parents=[self.before, self.head], tree="tree", allowed={"owner"})
        return source.verify(**{**args, **changes})

    def test_merge_and_squash(self):
        self.assertEqual(self.verify()["review"], 123)
        self.assertEqual(self.verify(parents=[self.before])["requirement"], "demo/shop#9")

    def test_linked_issue(self):
        self.pr.update(body=block(**{**self.data, "issue": 7}), closingIssuesReferences=connection(self.issue))
        self.assertEqual(self.verify()["requirement"], "demo/shop#7")
        for changes in [dict(number=8), dict(repository=dict(nameWithOwner="other/shop")),
                        dict(body=block(criteria="90 denied")), dict(lastEditedAt=self.pr["mergedAt"])]:
            with patch.dict(self.issue, changes), self.assertRaises(ValueError):
                self.verify()

    def test_no_downgrade_to_pr_only(self):
        self.pr["closingIssuesReferences"] = connection(self.issue)
        with self.assertRaisesRegex(ValueError, "issue_mismatch"):
            self.verify()
        self.pr["closingIssuesReferences"] = connection()
        self.pr["body"] = block(**{**self.data, "issue": 7})
        with self.assertRaisesRegex(ValueError, "issue_mismatch"):
            self.verify()

    def test_invalid_review(self):
        for change in [dict(state="DISMISSED"), dict(commit=dict(oid=self.before)),
                       dict(author={"__typename": "Bot", "login": "owner"}),
                       dict(submittedAt="2026-01-04T00:00:00Z")]:
            with patch.dict(self.review, change), self.assertRaises(ValueError):
                self.verify()
        for change in [dict(author=dict(login="OWNER")), dict(lastEditedAt=self.pr["mergedAt"]),
                       dict(baseRefName="release"), dict(mergeCommit=dict(oid=self.head))]:
            with patch.dict(self.pr, change), self.assertRaises(ValueError):
                self.verify()

    def test_later_objection(self):
        self.pr["reviews"]["nodes"].append(dict(self.review, state="CHANGES_REQUESTED",
                                                 submittedAt="2026-01-02T01:00:00Z"))
        with self.assertRaisesRegex(ValueError, "changes_requested"):
            self.verify()

    def test_boundary_and_authority(self):
        for change in [dict(parents=[self.head]), dict(tree="other"), dict(allowed={"another"})]:
            with self.assertRaises(ValueError):
                self.verify(**change)
        self.pr["reviews"]["pageInfo"]["hasNextPage"] = True
        with self.assertRaisesRegex(ValueError, "incomplete_page"):
            self.verify()

    def test_missing_duplicate_and_ambiguous(self):
        body = self.pr["body"]
        for text in ["normal prose", body + "\n" + body, body.replace("{", '{"issue":null,'),
                     block(**{**self.data, "tests": []}), block(**{**self.data, "reason": " "})]:
            self.pr["body"] = text
            with self.assertRaises(ValueError):
                self.verify()

    def test_transport_and_replay(self):
        with patch.object(source, "api", side_effect=[[dict(number=9)], dict(data=dict(repository=dict(
                pullRequest=self.pr)))]), patch.object(subprocess, "check_output", return_value="tree " + self.before):
            record = source.collect(self.before, self.after, self.repo, {"owner"})
        report = dict(before=self.before, after=self.after, witnesses=record["tests"], status="confirmed_change",
                      acceptance=record, manual=False)
        with patch.dict(os.environ, REVIEWED_INTENT=json.dumps(record), KNOWLEDGE_INTENT=""):
            intent.require_confirmed(report, self.before, self.after)
            for wrong in [dict(witnesses=["demo/cart#Other"]), dict(acceptance=dict(record, review=124))]:
                with self.assertRaises(ValueError):
                    intent.require_confirmed(dict(report, **wrong), self.before, self.after)

    def test_conflicting_manual_confirmation(self):
        record = self.verify()
        report = dict(before=self.before, after=self.after, witnesses=record["tests"])
        with patch.dict(os.environ, REVIEWED_INTENT=json.dumps(record),
                        KNOWLEDGE_INTENT=json.dumps(dict(record, criteria="90 denied"))):
            self.assertIsNone(intent.approval(report))

    def test_api_failure_and_ambiguity(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp) / "output"
            with patch.dict(os.environ, BEFORE=self.before, AFTER=self.after, GITHUB_REPOSITORY=self.repo,
                            GITHUB_OUTPUT=str(output), KNOWLEDGE_INTENT_REVIEWERS="owner"), patch.object(
                    source, "api", side_effect=[[], [{}, {}], subprocess.TimeoutExpired("gh", 30)]):
                for _ in range(3):
                    source.main()
            self.assertEqual([json.loads(s.split("=", 1)[1])["error"] for s in output.read_text().splitlines()],
                             ["no_unique_pr", "no_unique_pr", "unavailable"])
