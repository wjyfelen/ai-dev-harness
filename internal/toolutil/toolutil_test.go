package toolutil

import (
	"context"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

type fakeRunner struct{ got sysexec.Cmd }

func (f *fakeRunner) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	f.got = c
	return sysexec.Result{Stdout: []byte("ok")}, nil
}

func TestHelpers(t *testing.T) {
	om := NewOrderedMap()
	om.Set("b", 1)
	om.Set("a", "<x>")
	om.Set("b", 2)
	r := &fakeRunner{}
	c := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir(), Runner: r})
	sr := Shell(context.Background(), c, `echo "$1"`, []byte("in"), time.Second, "kw")
	_, gitErr := Git(context.Background(), c, ".", time.Second, "status")
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 有序表必须按插入顺序输出且不转义 HTML —— 否则输出的 JSON 键序会漂
		{"OrderedMap 保序且不转义", string(Marshal(om, 0)) == `{"b":2,"a":"<x>"}`},
		{"Val 有值", Val([]string{"--a", "x"}, "--a", "d") == "x"},
		{"Val 无值 → 默认", Val([]string{"--a"}, "--a", "d") == "d"},
		{"Val 空值 → 默认", Val([]string{"--a", ""}, "--a", "d") == "d"},
		{"All 可重复", len(All([]string{"--s", "1", "--s", "2"}, "--s")) == 2},
		{"EncodeURIComponent", EncodeURIComponent("team/rules a+b~") == "team%2Frules%20a%2Bb~"},
		{"EncodeURIComponent 中文", EncodeURIComponent("中") == "%E4%B8%AD"},
		{"JSString 数字", all(JSString(12.0) == "12", JSString(1.5) == "1.5", JSString(nil) == "")},
		{"TmplString nil", TmplString(nil) == "undefined"},
		{"Clip 按字", Clip("中文字符", 2) == "中文"},
		{"Round1", Round1(12.345) == 12.3},
		{"Truthy", all(!Truthy(""), Truthy("x"), !Truthy(0.0), Truthy(map[string]any{}))},
		{"ParseTime", all(ParseTime("2020-09-27T01:00:00Z") == 1601168400000, ParseTime("x") == 0)},
		{"ISOTime", ISOTime(time.Unix(0, 0)) == "1970-01-01T00:00:00.000Z"},
		{"Shell 走 sh -c + $1", all(sr.Code == 0, r.got.Path == "sh", r.got.Args[0] == "-c", r.got.Args[3] == "kw", string(r.got.Stdin) == "in")},
		{"没配 git → ErrNoGit", gitErr == ErrNoGit},
		{"RemoteRef 没配远端 → 空", RemoteRef(context.Background(), c, ".") == ""},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("%s 不过", tc.name)
		}
	}
}
