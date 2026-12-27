package knowledge_evidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestIndependentAudit(t *testing.T) {
	file := filepath.Join(t.TempDir(), "rule.md")
	c := expectation{"minimum", "cart", "shop.go#Use", file, "满 80 元可用", "n >= 80", "use_test.go#TestUse/boundary"}
	raw, _ := json.Marshal([]expectation{c})
	for _, bad := range []string{"", "missing", "owner", "statement", "expression", "test", "entry", "unassessed"} {
		t.Run("gap_"+bad, func(t *testing.T) {
			rules := map[string]string{c.Rule: c.Symbol}
			owners := map[string][]string{c.Symbol: {file}}
			text := c.Statement
			if bad == "statement" {
				text = "并非" + text
			}
			if err := os.WriteFile(file, []byte("---\ntype: base\n---\n"+text+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			b := bundle{After: "new", Documents: map[string]*document{file: {}}, Facts: map[string]fact{}}
			chain := map[string][]string{c.Entry: {c.Symbol}}
			if bad == "entry" {
				chain = nil
			}
			b.add(fact{Revision: "new", Document: file, Kind: "function", Symbol: c.Symbol, Chains: chain})
			if bad != "expression" {
				b.add(fact{Revision: "new", Document: file, Kind: "condition", Symbol: c.Symbol, Text: c.Expression})
			}
			if bad != "test" {
				b.add(fact{Revision: "new", Document: file, Kind: "test", Symbol: c.Test, Text: "pass"})
			}
			switch bad {
			case "missing":
				delete(rules, c.Rule)
			case "owner":
				owners[c.Symbol] = append(owners[c.Symbol], "copy.md")
			case "unassessed":
				rules["another"] = "other.go#Check"
			}
			if err := b.audit(raw, rules, map[string]string{c.Entry: c.Symbol}, owners, []string{"p.go#Extra", c.Symbol}); err != nil {
				t.Fatal(err)
			}
			if (len(b.Gaps) == 0) != (bad == "") || len(b.Audit.Candidates) != 1 {
				t.Fatal(b.Gaps, b.Audit)
			}
			if bad == "" && (b.Audit.Accurate != 1 || b.Audit.Complete != 1 || b.Audit.Unique != 1) {
				t.Fatal(b.Audit)
			}
		})
	}
	dup, _ := json.Marshal([]expectation{c, c})
	for _, invalid := range [][]byte{dup, []byte("[]"), []byte("bad")} {
		if (&bundle{}).audit(invalid, nil, nil, nil, nil) == nil {
			t.Fatal("invalid baseline accepted")
		}
	}
}
