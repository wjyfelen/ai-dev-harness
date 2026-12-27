import os
from pathlib import Path
import tempfile
import unittest

from knowledge_merge import check, git


class MergeTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(tmp.name)
        git("init", "-q")
        git("config", "user.email", "test@example.org")
        git("config", "user.name", "test")
        Path("knowledge").mkdir()
        self.doc = "knowledge/base.md"
        self.start = self.commit(self.doc, "7\na\nb\nc\nd\noriginal\n")
        self.head = self.commit(self.doc, "7\na\nb\nc\nd\nproposal\n")
        git("checkout", "-q", "--detach", self.start)

    def commit(self, name, data):
        Path(name).write_text(data)
        git("add", name)
        git("commit", "-qm", "test")
        return git("rev-parse", "HEAD")

    def merge(self):
        git("merge", "--no-ff", "-qm", "candidate", self.head)
        return git("rev-parse", "HEAD")

    def test_disjoint_text_same_rule(self):
        base = self.commit(self.doc, "10\na\nb\nc\nd\noriginal\n")
        with self.assertRaisesRegex(ValueError, "Same knowledge"):
            check(base, self.merge(), self.head)

    def test_repeated_change(self):
        base = self.commit(self.doc, Path(self.doc).read_text().replace("original", "proposal"))
        with self.assertRaisesRegex(ValueError, "duplicate"):
            check(base, self.merge(), self.head)

    def test_unrelated_change_and_queue(self):
        base = self.commit("README.md", "documentation")
        group = self.merge()
        check(base, group, self.head)
        check(base, group)
        with self.assertRaises(ValueError):
            check(base, self.head, self.head)

    def test_old_source_after_branch_refresh(self):
        base = self.commit("day.go", "package day")
        candidate = self.merge()
        with self.assertRaisesRegex(ValueError, "refresh"):
            check(base, candidate, self.head)
        git("checkout", "-q", "--detach", base)
        self.head = self.commit(self.doc, "new knowledge")
        git("checkout", "-q", "--detach", base)
        with self.assertRaisesRegex(ValueError, "refresh"):
            check(base, self.merge(), self.head, "knowledge/auto-" + self.start)
