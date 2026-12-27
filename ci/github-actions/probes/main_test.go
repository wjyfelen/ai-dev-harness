package main

import "testing"

func TestProbeSpans(t *testing.T) {
	src := "package x\n// 规则\nfunc ok(n int)bool{if n<0x50 {return false};return n>=100}\nfunc other(n int)bool{return n>2}"
	points, err := plan(input{src, []int{3}})
	if err != nil || len(points) != 4 {
		t.Fatal(points, err)
	}
	if points[1].Literal != "80" || src[points[1].Start:points[1].End] != "0x50" || points[2].Kind != "branch" {
		t.Fatal(points)
	}
}

func TestNoGuess(t *testing.T) {
	p, err := plan(input{"package x\nfunc f(n,limit int)bool{return n>=limit}", []int{2}})
	if err != nil || len(p) != 1 || p[0].Kind != "branch" {
		t.Fatal(p, err)
	}
}
