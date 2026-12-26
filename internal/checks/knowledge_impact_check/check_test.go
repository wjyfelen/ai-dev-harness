package knowledge_impact_check

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// @positive-control: deleting or retiring a referenced rule blocks the gate and identifies its consumers.
func TestImpact(t *testing.T) {
	root := t.TempDir()
	put := func(p, data string) {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("---\n"+data+"\n---\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	const a = "knowledge/a.md"
	const b = "knowledge/b.md"
	const skill = "skills/check/SKILL.md"
	const faq = "knowledge/faq.md"
	const base = "type: base\nstatus: OFFICIAL"
	const ref = "knowledge_refs:\n  - "
	put(a, base)
	put(b, base+"\n"+ref+a)
	put(skill, ref+b)
	const scenario = "scenarios/order/SCENARIO.md"
	put(scenario, ref+a)
	put("tools/atomic/README.md", ref+"missing.md")
	put("rules/check.md", ref+"missing.md")
	put(faq, "type: faq\n"+ref+a)
	check := func(want bool, targets ...string) {
		t.Helper()
		var buf strings.Builder
		bad, err := scan(root, map[string]bool{a: true}, &buf)
		if err != nil || bad != want {
			t.Fatal(err, buf.String())
		}
		for _, p := range targets {
			if !strings.Contains(buf.String(), p) {
				t.Fatal(p, buf.String())
			}
		}
	}
	check(false, skill, faq, scenario)
	if err := os.Remove(filepath.Join(root, a)); err != nil {
		t.Fatal(err)
	}
	check(true, "INVALID "+faq, skill, "INVALID "+scenario)
	put(a, "type: base\nstatus: DRAFT")
	check(true)
	put(a, "type: faq\nstatus: OFFICIAL")
	check(true)
	put(a, base+"\n"+ref+b)
	check(false, skill)
}
func TestInvalid(t *testing.T) {
	for _, s := range []string{"knowledge_refs: []", "knowledge_refs:\n  - ../a.md", "knowledge_refs:\n  - a.md\nknowledge_refs:\n  - b.md"} {
		if _, err := parse("---\n" + s + "\n---"); err == nil {
			t.Fatal(s)
		}
	}
}
