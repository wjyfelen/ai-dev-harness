package knowledge_evidence

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"os"
	"sort"
	"strings"
)

type expectation struct {
	Rule, Entry, Symbol, Base, Statement, Expression, Test string
}
type auditResult struct {
	Expected, Complete, Accurate, Unique int
	Candidates, Dependencies             []string
	Checks                               []auditCheck
}
type auditCheck struct {
	Rule                       string
	Complete, Accurate, Unique bool
	Evidence, Missing          []string
}

func (b *bundle) audit(files []byte, rules, entries map[string]string, owners map[string][]string, symbols []string) error {
	var cases []expectation
	decoder := json.NewDecoder(strings.NewReader(string(files)))
	decoder.DisallowUnknownFields()
	if !json.Valid(files) || decoder.Decode(&cases) != nil || len(cases) == 0 {
		return fmt.Errorf("missing or invalid independent baseline")
	}
	result := &auditResult{Expected: len(cases)}
	b.Audit = result
	seen, declared, assessed := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, c := range cases {
		if c.Rule == "" || c.Entry == "" || c.Symbol == "" || c.Base == "" || strings.TrimSpace(c.Statement) == "" || strings.TrimSpace(c.Expression) == "" || c.Test == "" || seen[c.Rule] || declared[c.Symbol] {
			return fmt.Errorf("empty or duplicate baseline case %q", c.Rule)
		}
		seen[c.Rule] = true
		assessed[c.Entry] = true
		declared[c.Symbol] = true
		row := auditCheck{Rule: c.Rule}
		var chain, statement, expr, test bool
		if doc := b.Documents[c.Base]; doc != nil {
			raw, err := os.ReadFile(c.Base)
			if err != nil {
				return err
			}
			_, body, ok := strings.Cut(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n---\n")
			statement = ok && !strings.ContainsAny(c.Statement, "\r\n") && strings.Contains("\n"+body+"\n", "\n"+c.Statement+"\n")
			for _, id := range doc.IDs {
				f := b.Facts[id]
				if f.Revision != b.After {
					continue
				}
				switch {
				case f.Kind == "function" && f.Symbol == c.Symbol && len(f.Chains[c.Entry]) > 0:
					chain = true
				case f.Symbol == c.Symbol && (f.Kind == "condition" || f.Kind == "return" || f.Kind == "case" || f.Kind == "if_init") && f.Text == c.Expression:
					expr = true
				case f.Kind == "test" && f.Symbol == c.Test && f.Text == "pass":
					test = true
				default:
					continue
				}
				row.Evidence = append(row.Evidence, id)
			}
		}
		row.Complete = rules[c.Rule] == c.Symbol && chain
		row.Unique = len(owners[c.Symbol]) == 1 && owners[c.Symbol][0] == c.Base
		row.Accurate = row.Complete && statement && expr && test
		if row.Complete {
			result.Complete++
		}
		if row.Unique {
			result.Unique++
		}
		if row.Accurate {
			result.Accurate++
		}
		for msg, ok := range map[string]bool{"rule": rules[c.Rule] == c.Symbol, "entry": chain, "owner": row.Unique, "statement": statement, "expression": expr, "test": test} {
			if !ok {
				row.Missing = append(row.Missing, msg)
			}
		}
		sort.Strings(row.Missing)
		if len(row.Missing) > 0 {
			b.Gaps = append(b.Gaps, "BASELINE_MISMATCH "+c.Rule+" "+strings.Join(row.Missing, ","))
		}
		result.Checks = append(result.Checks, row)
	}
	for name := range rules {
		if !seen[name] {
			b.Gaps = append(b.Gaps, "UNASSESSED_RULE "+name)
		}
	}
	for name := range entries {
		if !assessed[name] {
			b.Gaps = append(b.Gaps, "UNASSESSED_ENTRY "+name)
		}
	}
	for _, sym := range symbols {
		_, name, _ := strings.Cut(sym, "#")
		if ast.IsExported(name) && !declared[sym] {
			result.Candidates = append(result.Candidates, sym)
		}
	}
	sort.Strings(result.Candidates)
	sort.Strings(b.Gaps)
	return nil
}
