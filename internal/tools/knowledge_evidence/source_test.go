package knowledge_evidence

import "testing"

// @positive-control: capture actual expressions, not invented units or nested returns.
func TestExtract(t *testing.T) {
	src := "package p; const limit=10; type T int; func (v *T) Rule(x int)int{if x>limit{return 7}; _=func()int{return 9};return limit}"
	rows, err := extract("p.go", src)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range rows["p.go#Rule@T"] {
		seen[s.kind+":"+s.text] = true
	}
	for _, want := range []string{"constant:limit=10", "return:return 7", "condition:x>limit", "literal:7"} {
		if !seen[want] {
			t.Fatal(want, seen)
		}
	}
	if seen["return:return 9"] {
		t.Fatal("nested closure")
	}
}
func TestOutcomes(t *testing.T) {
	data := []byte("{\"Action\":\"pass\",\"Test\":\"TestA\"}\n{\"Action\":\"skip\",\"Test\":\"TestB\"}\n{\"Action\":\"pass\"}\n")
	if outcomes(data, true)["TestA"] != "pass" || outcomes(data, true)["TestB"] != "skip" || outcomes(data, false)["TestA"] == "pass" || outcomes(data[:34], true)["TestA"] == "pass" {
		t.Fatal("unverified pass")
	}
}
func TestBinding(t *testing.T) {
	b := bundle{After: "one", Facts: map[string]fact{}, Documents: map[string]*document{"x": {Digest: "v1"}}}
	f := fact{Document: "x", Text: "return 10"}
	b.add(f)
	b.add(f)
	b.After = "two"
	b.add(f)
	b.Documents["x"].Digest = "v2"
	b.add(f)
	if len(b.Facts) != 3 {
		t.Fatal("citation reuse")
	}
}

func TestSubtestAnchor(t *testing.T) {
	ref := testRef.FindStringSubmatch(`  - test: "cart/use_test.go#TestUse/threshold/满80 证据"`)
	if len(ref) != 3 || ref[2] != "TestUse/threshold/满80" {
		t.Fatal(ref)
	}
	results := outcomes([]byte("{\"Action\":\"pass\",\"Test\":\"TestUse/threshold/满80\"}\n{\"Action\":\"pass\"}\n"), true)
	if results[ref[2]] != "pass" || results["TestUse/expired"] != "" {
		t.Fatal(results)
	}
}
