package knowledge_mrs

import (
	"context"
	"encoding/json"
	"github.com/wjyfelen/ai-dev-harness/internal/gitlab"
	"strings"
	"testing"
)

// @positive-control: a Draft and an exact key on page two must both be returned.
func TestList(t *testing.T) {
	calls := 0
	get := func(_ context.Context, path string) gitlab.Response {
		calls++
		if !strings.Contains(path, "/projects/org%2Fkb/merge_requests?state=opened&scope=all") {
			t.Fatal(path)
		}
		rows := make([]row, 100)
		for i := range rows {
			rows[i].IID = i + 1
			rows[i].Description = "Knowledge-Key: coupon.other"
		}
		rows[0].Branch = "kb/faq/coupon"
		rows[0].Draft = true
		if calls == 2 {
			if !strings.HasSuffix(path, "page=2") {
				t.Fatal(path)
			}
			rows = []row{{item: item{IID: 101}, Description: "details\r\nKnowledge-Key: coupon\r\n"}}
		}
		b, _ := json.Marshal(rows)
		return gitlab.Response{OK: true, Data: b}
	}
	got, err := list(context.Background(), get, "org/kb", "coupon")
	if err != nil || len(got) != 2 || !got[0].Draft || got[1].IID != 101 {
		t.Fatal(got, err)
	}
}
func TestParallelBranches(t *testing.T) {
	for _, branch := range []string{"kb/faq/coupon/a", "kb/faq/coupon/b"} {
		r := row{item: item{Branch: branch}}
		if !matches(r, "coupon") || matches(r, "cou") {
			t.Fatal(branch)
		}
	}
}

func TestUnknown(t *testing.T) {
	for _, r := range []gitlab.Response{{Status: 403}, {OK: true, Data: json.RawMessage("null")}, {OK: true, Data: json.RawMessage("[{}]")}} {
		if _, err := list(context.Background(), func(context.Context, string) gitlab.Response { return r }, "p", ""); err == nil {
			t.Fatal(r)
		}
	}
}
