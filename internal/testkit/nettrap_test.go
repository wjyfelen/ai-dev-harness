package testkit

import (
	"context"
	"net/http"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// 陷阱自检：陷阱漏报 / 误报，default-off 的「零外发」都不算数。
func TestIsNet(t *testing.T) {
	sh := func(c string) func() bool { return func() bool { return IsNetShell(c) } }
	av := func(f string, a ...string) func() bool { return func() bool { return IsNetArgv(f, a) } }
	cases := []struct {
		name string
		f    func() bool
		want bool
	}{
		// @positive-control: 这些都是真外发，漏报一条 default-off 的「零外发」结论就不成立
		{"curl", av("curl", "-s", "https://x"), true},
		{"绝对路径 curl", av("/usr/bin/curl", "x"), true},
		{"git -C dir fetch", av("git", "-C", "/r", "fetch", "origin"), true},
		{"git -c k=v push", av("git", "-c", "http.proxy=x", "push"), true},
		{"git remote update", av("git", "remote", "update"), true},
		{"git submodule update", av("git", "submodule", "update", "--init"), true},
		{"sh -c 里的 curl", av("sh", "-c", "cd /x && curl https://y"), true},
		{"bash -lc 里的 git ls-remote", av("bash", "-lc", "git -C /r ls-remote origin"), true},
		{"env 包装", av("env", "A=1", "curl", "x"), true},
		{"命令替换里的 curl", sh("echo $(curl -s x)"), true},
		{"VAR= 前缀", sh("A=1 wget x"), true},
		// 防误报
		{"git log --grep push", av("git", "log", "--grep", "push"), false},
		{"git show push:file", av("git", "show", "push:file"), false},
		{"git -C <名叫 fetch 的目录> status", av("git", "-C", "fetch", "status"), false},
		{"commit 信息里有 fetch", av("git", "commit", "-m", "fetch data"), false},
		{"echo / grep 里提到 curl", sh(`echo "curl is a tool" | grep curl`), false},
		{"node 脚本参数里有 curl", av("node", "x.js", "curl"), false},
	}
	for _, tc := range cases {
		if got := tc.f(); got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestTraps(t *testing.T) {
	log := &NetLog{}
	r := &TrapRunner{Inner: fakeRunner{}, Log: log, Who: "h"}
	if _, err := r.Run(context.Background(), sysexec.Cmd{Path: "git", Args: []string{"fetch"}}); err != ErrTrapped {
		t.Fatalf("git fetch 应被拦，得 %v", err)
	}
	if _, err := r.Run(context.Background(), sysexec.Cmd{Path: "git", Args: []string{"status"}}); err != nil {
		t.Fatalf("git status 应放行，得 %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, "https://gitlab.example.com/api/v4/x", nil)
	if _, err := (&TrapTransport{Log: log, Who: "h"}).RoundTrip(req); err != ErrTrapped {
		t.Fatalf("HTTP 应被拦，得 %v", err)
	}
	if n := len(log.Entries()); n != 2 || !log.Has("h", "gitlab.example.com") || !log.Has("h", "fetch") {
		t.Fatalf("记账不对：%v", log.Entries())
	}
}

type fakeRunner struct{}

func (fakeRunner) Run(context.Context, sysexec.Cmd) (sysexec.Result, error) {
	return sysexec.Result{}, nil
}
