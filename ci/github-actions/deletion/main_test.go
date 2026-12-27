package main

import "testing"

func TestLifecycle(t *testing.T) {
	for _, tc := range []struct{ name, path, old, new, want string }{
		{"rename", "x.go", "func A(){}", "func B(){}", "function-removed"},
		{"method", "x.go", "func (a A) X(){}", "func (b B) X(){}", "function-removed"},
		{"inline", "x.go", "func A(){};func B(){A()}", "func B(){}", "function-removed"},
		{"remove branch", "x.go", "func A(){if ok{use()}}", "func A(){}", "structure-removed"},
		{"remove assertion", "x_test.go", "func TestA(){assert(x);assert(y)}", "func TestA(){assert(x)}", "test-structure-removed"},
		{"test gone", "x_test.go", "func TestA(){}", "", "test-function-removed"},
		{"parse error", "x.go", "func A(){}", "func", "unreadable-go"},
		{"replace duration", "x.go", "func A()int{return 7}", "func A()int{return 10}", ""},
		{"add function", "x.go", "func A(){}", "func A(){};func B(){}", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := scan(change{tc.path, "package x;" + tc.old, "package x;" + tc.new})
			if tc.want == "" && len(events) == 0 {
				return
			}
			for _, event := range events {
				if event.Kind == tc.want {
					return
				}
			}
			t.Fatal(events)
		})
	}
}
