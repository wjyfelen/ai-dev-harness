package knowledge_map

import (
	"reflect"
	"strings"
	"testing"
)

// @positive-control: two authoritative sources sharing one block demand review.
func TestShared(t *testing.T) {
	g := graph{}
	err := g.add("x.go", []byte("package p;func Apply(){each(Rule);mu.Lock()};func Rule(){if true{return}};func Lock(){}"))
	if err != nil {
		t.Fatal(err)
	}
	g.link()
	if !reflect.DeepEqual(g.reach("x.go#Apply"), []string{"x.go#Apply", "x.go#Rule"}) {
		t.Fatal(g.reach("x.go#Apply"))
	}
	if len(g["x.go#Rule"].Branches) != 1 {
		t.Fatal("missing branch")
	}
	r := report{Blocks: g, Owners: map[string][]string{}, Review: map[string][]string{}, Entries: map[string][]string{}}
	doc := []byte("---\ntype: base\nstatus: OFFICIAL\nevidence:\n  - code: \"x.go#Rule fact\"\n---\n")
	r.document("map.go", doc)
	r.document("graph.go", doc)
	if err := r.overlaps(manifest{}); err != nil || len(r.Errors) != 1 || !strings.Contains(r.Errors[0], "LLM_REVIEW_REQUIRED") {
		t.Fatal(err, r.Errors)
	}
	r.coverage(manifest{Entries: map[string]string{"sale": "x.go#Apply"}, Rules: map[string]string{"ok": "x.go#Rule", "miss": "x.go#Lock"}})
	if r.Covered != 1 || len(r.Missing) != 1 {
		t.Fatal(r)
	}
	u := plan(r, []string{"x.go"}, map[string][]string{"map.go": {"consumer"}}, map[string]bool{"x.go": true})
	if len(u.Recheck["map.go"]) != 1 {
		t.Fatal(u)
	}
}
func TestUnmapped(t *testing.T) {
	r := report{Owners: map[string][]string{}}
	r.document("a", []byte("---\ntype: base\nstatus: OFFICIAL\nevidence:\n  - test: x.go#Test\n---\n"))
	r.document("b", []byte("---\ntype: base\nstatus: OFFICIAL\nevidence:\n  - code: gone.go#Deleted\n---\n"))
	if len(r.Errors) != 3 {
		t.Fatal(r.Errors)
	}
	u := plan(r, []string{"gone.go"}, nil, map[string]bool{"gone.go": true})
	if _, ok := u.Recheck["b"]; !ok {
		t.Fatal(u)
	}
}
func TestMethodAndRecursion(t *testing.T) {
	g := graph{}
	if err := g.add("x.go", []byte("package p;type T int;type S int;func(t T)Act(){t.Act()};func(s *S)Act(){}")); err != nil {
		t.Fatal(err)
	}
	g.link()
	if len(g) != 2 || len(g.reach("x.go#Act@T")) != 2 {
		t.Fatal(g)
	}
}

func TestFeedback(t *testing.T) {
	entries := map[string]string{"e": "x.go#f"}
	const input = `{"entry":"e","hit":true,"solved":true,"corrected":false}
{"entry":"e","hit":false,"solved":true,"corrected":true}`
	got, _, err := aggregate(strings.NewReader(input), "summarize", entries)
	if err != nil || *got.(map[string]*counts)["e"] != (counts{2, 1, 2, 1, 1}) {
		t.Fatal(got, err)
	}
	if _, _, err = aggregate(strings.NewReader(`{"entry":"e","text":"raw"}`), "feedback", entries); err == nil {
		t.Fatal("sensitive payload accepted")
	}
}

func TestNarrow(t *testing.T) {
	const src = "package p; const N=3; func A(){return}; func B(){return}"
	only := strings.Replace(src, "return", "println(N)", 1)
	if ids := narrow("x.go", []byte(src), []byte(only)); !reflect.DeepEqual(ids, []string{"x.go#A"}) {
		t.Fatal(ids)
	}
	wide := strings.Replace(only, "N=3", "N=4", 1)
	if ids := narrow("x.go", []byte(src), []byte(wide)); len(ids) != 0 {
		t.Fatal(ids)
	}
}
