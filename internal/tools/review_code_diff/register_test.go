package review_code_diff

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

type repo struct {
	t   *testing.T
	dir string
}

func newRepo(t *testing.T) *repo {
	r := &repo{t: t, dir: t.TempDir()}
	r.git("init", "-q")
	r.git("config", "user.email", "t@t")
	r.git("config", "user.name", "t")
	return r
}

func (r *repo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *repo) write(name, body string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(body), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) commit(msg string) string {
	r.git("add", "-A")
	r.git("commit", "-qm", msg)
	return r.git("rev-parse", "HEAD")
}

func lines(n int, changed map[int]string) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		if s, ok := changed[i]; ok {
			b.WriteString(s + "\n")
			continue
		}
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func gitTool() Tool {
	c := config.Load(config.Options{Env: map[string]string{"HARNESS_CMD_GIT": "git", "PATH": os.Getenv("PATH")}, Home: os.TempDir()})
	return Tool{Ctx: context.Background(), C: c}
}

// 用例表（真 git 夹具）。
func TestDiffAndResolve(t *testing.T) {
	r := newRepo(t)
	r.write("a.go", lines(30, nil))
	r.write("b.go", "keep\n")
	r.write("c.md", "# T\n\n## 一、背景\n旧\n\n## 二、方案\n不动\n")
	v1 := r.commit("v1")
	r.write("a.go", lines(30, map[int]string{10: "line 10 CHANGED"}))
	_ = os.Remove(filepath.Join(r.dir, "b.go"))
	r.write("c.md", "# T\n\n## 一、背景\n新\n\n## 二、方案\n不动\n")
	v2 := r.commit("v2")
	r.git("mv", "a.go", "d.go")
	r.git("commit", "-qm", "v3")
	v3 := r.git("rev-parse", "HEAD")

	// F3 专用夹具：改动在真实窗口 [9,15] 外、而在「字符串拼接」放大的假窗口 [9,123] 内
	r3 := newRepo(t)
	r3.write("a.go", lines(60, nil))
	w1 := r3.commit("v1")
	r3.write("a.go", lines(60, map[int]string{50: "line 50 CHANGED"}))
	w2 := r3.commit("v2")

	g := gitTool()
	d := r.dir
	now := time.Now().UTC().Format(time.RFC3339)
	future := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	changed := g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 12, From: v1, To: v2})
	cases := []struct {
		name string
		got  Result
		ok   func(Result) bool
	}{
		// @positive-control: 改动落在锚点 ±3 行却报 unchanged = 工具坏了
		{"改动落在锚点 ±3 行 → changed", changed, func(x Result) bool { return x.Status == "changed" && strings.Contains(x.Hunk, "CHANGED") }},
		{"远离锚点 → unchanged", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 25, From: v1, To: v2}), status("unchanged")},
		{"锚点窗口边界 ±3（line 13 → [10,16] 含 10）", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 13, From: v1, To: v2}), status("changed")},
		{"锚点窗口边界外（line 14 → [11,17]）", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 14, From: v1, To: v2}), status("unchanged")},
		{"文件删了 → file_deleted", g.DiffAt(DiffOpts{Repo: d, File: "b.go", Line: 1, From: v1, To: v2}), status("file_deleted")},
		{"review 时就没有该文件 → anchor_missing", g.DiffAt(DiffOpts{Repo: d, File: "zzz.go", Line: 1, From: v1, To: v2}), status("anchor_missing")},
		{"行号超出文件 → anchor_missing", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 999, From: v1, To: v2}), status("anchor_missing")},
		{"没给行号也没给章节 → anchor_missing", g.DiffAt(DiffOpts{Repo: d, File: "a.go", From: v1, To: v2}), status("anchor_missing")},
		{"md 章节改了 → changed", g.DiffAt(DiffOpts{Repo: d, File: "c.md", Section: "一、背景", From: v1, To: v2}), status("changed")},
		{"md 章节没改 → unchanged", g.DiffAt(DiffOpts{Repo: d, File: "c.md", Section: "二、方案", From: v1, To: v2}), status("unchanged")},
		{"md 章节不存在 → anchor_missing", g.DiffAt(DiffOpts{Repo: d, File: "c.md", Section: "三、无", From: v1, To: v2}), status("anchor_missing")},
		{"坏 sha → ref_unresolved", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 1, From: "deadbeef", To: v2}), status("ref_unresolved")},
		{"行号为字符串 \"12\" 与数字 12 结果一致", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: ParseLine("12"), From: v1, To: v2}),
			func(x Result) bool { return x == changed }},
		{"文件改名了 → file_renamed", g.DiffAt(DiffOpts{Repo: d, File: "a.go", Line: 12, From: v2, To: v3}),
			func(x Result) bool { return x.Status == "file_renamed" && x.RenamedTo == "d.go" }},
		{"resolve：对话里的 sha 优先", g.Resolve(ResolveOpts{Repo: d, Ts: now, Shas: []string{v1[:8]}, Branch: "HEAD"}),
			func(x Result) bool { return x.Status == "ok" && x.ReviewSha == v1 && x.FinalSha == v3 }},
		{"resolve：有效 mrSha", g.Resolve(ResolveOpts{Repo: d, Ts: now, Shas: []string{v1[:8]}, MrSha: v2, Branch: "HEAD"}),
			func(x Result) bool { return x.Status == "ok" && x.ReviewSha == v1 && x.FinalSha == v2 }},
		{"resolve：无效 mrSha → ref_unresolved", g.Resolve(ResolveOpts{Repo: d, Ts: now, Shas: []string{v1[:8]}, MrSha: "deadbeef", Branch: "HEAD"}), status("ref_unresolved")},
		{"resolve：无 sha 按时间取", g.Resolve(ResolveOpts{Repo: d, Ts: future, Branch: "HEAD"}),
			func(x Result) bool { return x.Status == "ok" && x.ReviewSha == v3 }},
		{"resolve：没 sha 也没时间 → ref_unresolved", g.Resolve(ResolveOpts{Repo: d}), status("ref_unresolved")},
		{"resolve：不是 git 仓 → ref_unresolved", g.Resolve(ResolveOpts{Repo: t.TempDir(), Ts: now}), status("ref_unresolved")},
		{"F3：改动在真实窗口 [9,15] 外、假拼接窗口 [9,123] 内 → 必须仍是 unchanged",
			g.DiffAt(DiffOpts{Repo: r3.dir, File: "a.go", Line: ParseLine("12"), From: w1, To: w2}), status("unchanged")},
	}
	for _, tc := range cases {
		if !tc.ok(tc.got) {
			t.Errorf("FAIL %s: %+v", tc.name, tc.got)
		}
	}
}

func status(s string) func(Result) bool { return func(x Result) bool { return x.Status == s } }

func TestSectionRange(t *testing.T) {
	txt := "# T\n## 一\na\n### 子\nb\n## 二\nc"
	s, e, ok := SectionRange(txt, "一")
	s2, e2, ok2 := SectionRange(txt, "二")
	_, _, ok3 := SectionRange(txt, "无")
	if !ok || s != 2 || e != 5 || !ok2 || s2 != 6 || e2 != 7 || ok3 {
		t.Errorf("章节区间不对：%d %d %v / %d %d %v / %v", s, e, ok, s2, e2, ok2, ok3)
	}
}

func TestCLI(t *testing.T) {
	call := func(env map[string]string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		c := config.Load(config.Options{Env: env, Home: t.TempDir()})
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	gitEnv := map[string]string{"HARNESS_CMD_GIT": "git", "PATH": os.Getenv("PATH")}
	c0, _, e0 := call(map[string]string{}, "resolve")
	c1, o1, _ := call(gitEnv, "nope")
	c2, o2, _ := call(gitEnv, "resolve", "--repo", t.TempDir())
	if c0 != 0 || !strings.Contains(e0, "⏭ 未配置 git") {
		t.Errorf("没配 git 应跳过 exit 0：%d %s", c0, e0)
	}
	if c1 != 2 || !strings.Contains(o1, "子命令只有 resolve / diff-at") {
		t.Errorf("坏子命令应 exit 2：%d %s", c1, o1)
	}
	if c2 != 0 || !strings.Contains(o2, `"status":"ref_unresolved"`) {
		t.Errorf("非 git 仓应 ref_unresolved：%d %s", c2, o2)
	}
}
