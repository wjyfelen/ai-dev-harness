package knowledge_map

import (
	"reflect"
	"testing"
)

func TestTypedPaths(t *testing.T) {
	src := map[string][]byte{
		"shop/cart.go": []byte(`package shop
 import rule "demo/discount"
 type Gate interface{ Use(int) bool; Valid() bool }
 func Cart(n int)bool{return rule.Apply(n)}
 func Dynamic(g Gate,n int)bool{return g.Use(n)}
 func Local()bool{v:=rule.Other{};return v.Use(5)}
 `),
		"discount/use.go": []byte(`package discount
 type Coupon struct{}
 type Other struct{}
 func (Coupon) Use(n int)bool{return n>5}
 func (*Coupon) Valid()bool{return true}
 func (Other) Use(n int)bool{return false}
 func Apply(n int)bool{return Coupon{}.Use(n)}
 `)}
	g := graph{}
	for f, data := range src {
		if err := g.add(f, data); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.resolve([]byte("module demo\n"), src); err != nil {
		t.Fatal(err)
	}
	root, target, dynamic := "shop/cart.go#Cart", "discount/use.go#Use@Coupon", "shop/cart.go#Dynamic"
	r := report{Blocks: g, Entries: map[string][]string{"checkout": g.reach(dynamic)}}
	if !reflect.DeepEqual(r.Path(root, target), []string{root, "discount/use.go#Apply", target}) {
		t.Fatal(r.Path(root, target))
	}
	if r.Path("shop/cart.go#Local", target) != nil {
		t.Fatal("mixed concrete receivers")
	}
	if r.Path(dynamic, target) != nil || !reflect.DeepEqual(g[dynamic].Candidates, []string{target}) || len(r.DispatchGaps()) != 1 {
		t.Fatal(g[dynamic])
	}
	r.Owners = map[string][]string{target: {"coupon.md"}}
	r.coverage(manifest{Entries: map[string]string{"checkout": dynamic}, Rules: map[string]string{"coupon": target}})
	if r.Covered != 0 || len(r.Missing) != 1 {
		t.Fatal("dynamic target counted as proven")
	}
	if len(g.reach(dynamic)) != 2 {
		t.Fatal("candidate missing from impact scan")
	}
}
