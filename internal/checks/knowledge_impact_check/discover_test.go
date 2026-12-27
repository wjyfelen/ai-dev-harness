package knowledge_impact_check

import "testing"

func TestUndeclared(t *testing.T) {
	const base = "knowledge/cart/base/use.md"
	const sentence = "订单实付金额达到八十元才允许使用优惠券"
	s := Snapshot{}
	put := func(file, text string) {
		d, err := ReadDocument(file, "blob", text)
		if err != nil {
			t.Fatal(err)
		}
		s[file] = d
	}
	put(base, "---\ntype: base\nstatus: OFFICIAL\nevidence:\n  - code: shop.go#Use\n---\n"+sentence)
	put("knowledge/cart/faq/use.md", "---\ntype: faq\n---\n[see](../base/use.md#rule)")
	put("tools/coupon/SCENARIO.md", "执行 shop.go#Use")
	put("skills/check/SKILL.md", sentence)
	put("tools/raw/README.md", sentence)
	put("skills/ok/SKILL.md", "---\nknowledge_refs:\n  - "+base+"\n---\n"+sentence)
	put("skills/path/SKILL.md", "read "+base)
	hints := Discover(s)
	if len(hints) != 4 {
		t.Fatal(hints)
	}
	for _, h := range hints {
		if h.Blocking != (h.Signal == "link" || h.Signal == "path") || h.Line < 1 {
			t.Fatal(h)
		}
	}
	report := Compare(s, s, []string{base})
	if len(report.Invalid) != 2 || len(report.Tasks) != 5 {
		t.Fatal(report)
	}
	delete(s, "knowledge/cart/faq/use.md")
	delete(s, "skills/path/SKILL.md")
	if r := Compare(s, s, nil); len(r.Invalid) != 0 || len(r.Tasks) != 0 || len(r.Hints) != 2 {
		t.Fatal(r)
	}
}
