import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import knowledge_downstream as downstream


class DownstreamTest(unittest.TestCase):
    base = "knowledge/a.md"
    related = "knowledge/b.md"
    skill = "ops/SKILL.md"
    faq = "knowledge/faq.md"
    tool = "tools/run/SCENARIO.md"

    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        cls.scanner = tmp.name + "/scan"
        subprocess.run(["go", "build", "-o", cls.scanner, "./ci/github-actions/downstream"], check=True)

    def git(self, *args):
        return subprocess.check_output(["git", *args], text=True).strip()

    def commit(self):
        self.git("add", ".")
        self.git("commit", "-qm", "test")
        return self.git("rev-parse", "HEAD")

    def put(self, path, kind, refs=(), body=""):
        file = Path(path)
        file.parent.mkdir(parents=True, exist_ok=True)
        block = "knowledge_refs:\n" + "".join("  - " + p + "\n" for p in refs) if refs else ""
        file.write_text(f"---\ntype: {kind}\nstatus: OFFICIAL\n{block}---\n{body}\n")

    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.addCleanup(os.chdir, os.getcwd())
        os.chdir(tmp.name)
        env = patch.dict(os.environ, DOWNSTREAM_SCANNER=self.scanner, GITHUB_STEP_SUMMARY="summary",
                         GITHUB_EVENT_NAME="pull_request", NATIVE_AUTO="false")
        env.start()
        self.addCleanup(env.stop)
        self.git("init", "-q")
        self.git("config", "user.name", "test")
        self.git("config", "user.email", "test@example.org")
        self.put(self.base, "base")
        self.put(self.related, "base", [self.base])
        self.put(self.faq, "faq", [self.related, self.base])
        self.put(self.skill, "skill", [self.related], "2. [read](../knowledge/b.md)")
        self.put(self.tool, "scenario", [self.base])
        self.put("tools/atomic/README.md", "other", [self.base])
        self.old = self.commit()

    def test_transitive_cycle_and_lines(self):
        self.put(self.base, "base", [self.related])
        report = downstream.inspect(self.old, self.commit(), [])
        rows = {t["Consumer"]: t for t in report["Tasks"]}
        self.assertEqual(len(report["Tasks"]), 4)
        self.assertEqual(set(rows), {self.related, self.skill, self.faq, self.tool})
        self.assertEqual(rows[self.skill]["After"], dict(Chain=[self.base, self.related, self.skill], Lines=[7]))
        self.assertEqual(rows[self.faq]["After"]["Chain"], [self.base, self.faq])
        self.assertIn("调用顺序", rows[self.tool]["Action"])

    def test_simultaneous_removal_and_detachment(self):
        Path(self.base).unlink()
        Path(self.tool).unlink()
        self.put(self.related, "base")
        self.put(self.faq, "faq", [self.related])
        result = downstream.inspect(self.old, self.commit(), [])
        rows = {t["Consumer"]: t for t in result["Tasks"] if t["Base"] == self.base}
        self.assertFalse(result["Invalid"])
        self.assertEqual(rows[self.tool]["State"], "deleted")
        self.assertEqual(rows[self.skill]["State"], "detached")
        self.assertEqual(rows[self.skill]["Before"]["Lines"], [7])

    def test_separate_snapshots_avoid_impossible_path(self):
        Path(self.skill).unlink()
        self.put(self.related, "base")
        self.put(self.base, "base", body="updated")
        self.put("new/SKILL.md", "skill", [self.related])
        report = downstream.inspect(self.old, self.commit(), [])
        self.assertFalse(any(t["Consumer"] == "new/SKILL.md" and t["Base"] == self.base for t in report["Tasks"]))

    def test_broken_reference_blocks_and_retains_report(self):
        Path(self.base).unlink()
        with self.assertRaises(SystemExit):
            downstream.main(self.old, self.commit(), Path("out"))
        self.assertTrue(json.loads(Path("out/downstream.json").read_text())["Invalid"])

    def test_mapped_code_and_manual_gate(self):
        Path("out").mkdir()
        Path("out/knowledge-update.json").write_text(json.dumps(dict(Recheck={self.base: []})))
        self.assertFalse(downstream.inspect(self.old, self.old, [])["manual"])
        downstream.main(self.old, self.old, Path("out"))
        self.assertIn(self.skill, Path("summary").read_text())
        for env in [dict(GITHUB_EVENT_NAME="merge_group"), dict(NATIVE_AUTO="true")]:
            with patch.dict(os.environ, **env), self.assertRaises(SystemExit):
                downstream.main(self.old, self.old, Path("out"))

    def test_copied_line_is_a_clue_not_a_patch(self):
        text = "订单至少满 100 元才能使用此券。"
        self.put(self.base, "base", body=text)
        self.put(self.faq, "faq", [self.base], text)
        old = self.commit()
        self.put(self.base, "base", body=text.replace("100", "80"))
        report = downstream.inspect(old, self.commit(), [])
        self.assertIn("旧文匹配行 7", downstream.summary(report))
        self.assertIn(text, Path(self.faq).read_text())

    def test_unknown_snapshot(self):
        with self.assertRaises(subprocess.CalledProcessError):
            downstream.main("0"*40, self.old, Path("out"))
        self.assertTrue(json.loads(Path("out/downstream.json").read_text())["unavailable"])
