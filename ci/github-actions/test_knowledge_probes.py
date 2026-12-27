import unittest
import knowledge_probes as probes


class ProbeTest(unittest.TestCase):
    def test_invalid_or_unrelated_failure_is_not_evidence(self):
        for state, name in [("incompatible", "TestOK"), ("test_failure", "TestOther"), ("skipped", "TestOK")]:
            def run(_):
                return None, dict(state=state, failed=[name])
            result = probes.probe(dict(Kind="threshold", Literal="80"), run, {"TestOK": "pass"})
            self.assertFalse(result["verified"])
            self.assertEqual([t["value"] for t in result["trials"]], [79, 81])

    def test_only_one_side_caught(self):
        def run(change):
            killed = change("80") == "(79)"
            return None, dict(state="test_failure" if killed else "pass", failed=["TestOK"] if killed else [])
        result = probes.probe(dict(Kind="threshold", Literal="80"), run, {"TestOK": "pass"})
        self.assertFalse(result["verified"])
