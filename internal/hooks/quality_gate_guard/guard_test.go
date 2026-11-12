package quality_gate_guard

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

func sortedLines(s LineSet) []int {
	out := []int{}
	for k := range s {
		out = append(out, k)
	}
	sort.Ints(out)
	return out
}

// 解析类用例表。
func TestParse(t *testing.T) {
	names := []struct{ in, want string }{
		{"func (d *Dao) QueryX(ctx context.Context) error {", "QueryX"},
		{"func Foo(a int) {", "Foo"},
		{"func (s Server) Start() {", "Start"},
		{"  func inner(x int) {", "inner"},
		{"type Foo struct {", ""},
		{"QueryX(ctx)", ""},
	}
	for _, n := range names {
		if got := FuncNameOfSource(n.in); got != n.want {
			t.Errorf("FuncNameOfSource(%q) = %q，期望 %q", n.in, got, n.want)
		}
	}
	if got := ParseGocycloLine("12 foo (*T).validate a/b.go:123:1"); !reflect.DeepEqual(got, &CycloRow{12, "validate", "(*T).validate", "a/b.go", 123}) {
		t.Errorf("gocyclo 方法行：%+v", got)
	}
	if got := ParseGocycloLine("35 foo HandleUpdate a/b.go:45:1"); !reflect.DeepEqual(got, &CycloRow{35, "HandleUpdate", "HandleUpdate", "a/b.go", 45}) {
		t.Errorf("gocyclo 函数行：%+v", got)
	}
	if ParseGocycloLine("(空=全部 <=10)") != nil || ParseDuplLine("Found total 0 clone groups.") != nil {
		t.Error("杂行应返回 nil")
	}
	if got := ParseDuplLine("a.go:10-12: duplicate of b.go:30-32"); !reflect.DeepEqual(got, []Span{{"a.go", 10, 12}, {"b.go", 30, 32}}) {
		t.Errorf("dupl 行：%+v", got)
	}
	cl := ChangedLinesOfDiff("+++ b/a.go\n@@ -1,0 +5,3 @@\n@@ -9,1 +20 @@\n+++ b/b.go\n@@ -0,0 +1,2 @@")
	dl := DupLinesOfOutput("a.go:5-6: duplicate of b.go:1-2\nFound total 1 clone groups.")
	checks := []struct {
		name      string
		got, want any
	}{
		{"改动行：带 count", sortedLines(cl["a.go"]), []int{5, 6, 7, 20}},
		{"改动行：不带 count 视作 1 行", sortedLines(cl["b.go"]), []int{1, 2}},
		{"重复行展开", sortedLines(dl["a.go"]), []int{5, 6}},
		{"两侧都算", sortedLines(dl["b.go"]), []int{1, 2}},
		{"改动行∩重复行", IntersectSize(cl["a.go"], dl["a.go"]), 2},
		{"总行数求和", SumSizes(dl), 4},
		{"nil 集合求交 → 0", IntersectSize(nil, dl["a.go"]), 0},
	}
	for _, c := range checks {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s：期望 %v 实得 %v", c.name, c.want, c.got)
		}
	}
}

func cxOf(rows ...string) map[string]int {
	var rs []*CycloRow
	for _, r := range rows {
		if x := ParseGocycloLine(r); x != nil {
			rs = append(rs, x)
		}
	}
	return MaxByName(rs)
}

func kinds(vs []CxViolation, name string) []string {
	out := []string{}
	for _, v := range vs {
		if v.Name == name {
			out = append(out, v.Kind)
		}
	}
	return out
}

// tinyBlocked：n 行 diff 全落在克隆里（100%）时会不会被拦。
func tinyBlocked(n int) bool { return float64(n)/float64(n) >= DupRatioLimit && n >= DupMinLines }

func TestCxViolations(t *testing.T) {
	base := cxOf("40 p (*T).legacy f.go:1:1", "30 p (*T).edited f.go:50:1")
	now := cxOf("40 p (*T).legacy f.go:1:1", "32 p (*T).edited f.go:50:1", "12 p brandnew f.go:99:1", "3 p tinynew f.go:120:1")
	touched := map[string]bool{"edited": true, "brandnew": true, "tinynew": true}
	vs := CxViolations(touched, base, now)
	same := cxOf("30 p (*T).edited f.go:50:1")
	checks := []struct {
		name      string
		got, want any
	}{
		{"存量没碰 → 不报（40 也放行）", kinds(vs, "legacy"), []string{}},
		// @positive-control: 30→32 就是「把存量函数改得更糟」，必然命中；判成放行说明本门坏了。
		{"改过的既有函数变复杂 → 报（30→32）", kinds(vs, "edited"), []string{"ratchet"}},
		{"新写的函数超 10 → 报", kinds(vs, "brandnew"), []string{"new"}},
		{"新写的函数没超 → 不报", kinds(vs, "tinynew"), []string{}},
		{"改过但没变复杂 → 放行（30→30）", len(CxViolations(map[string]bool{"edited": true}, same, same)), 0},
		{"空基线 + 新函数 13 → 报 new", kinds(CxViolations(map[string]bool{"brandNew": true}, map[string]int{}, map[string]int{"brandNew": 13}), "brandNew"), []string{"new"}},
		{"空基线 + 新函数 9 → 不报", len(CxViolations(map[string]bool{"brandNew": true}, map[string]int{}, map[string]int{"brandNew": 9})), 0},
		{"小 diff 不因 100% 被拦", tinyBlocked(3), false},
	}
	for _, c := range checks {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s：期望 %v 实得 %v", c.name, c.want, c.got)
		}
	}
	for _, v := range vs {
		if v.Name == "edited" && v.BaseCx != 30 {
			t.Errorf("棘轮应带基线 30，得 %+v", v)
		}
	}
}

func TestSourceScan(t *testing.T) {
	src := "package p\n\nfunc Alpha() {}\n\nfunc (r *R) Beta(x int) error { return nil }\n"
	keys := func(m map[string]bool) []string {
		out := []string{}
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	}
	checks := []struct {
		name      string
		got, want any
	}{
		{"未跟踪源码收函数名", keys(FuncNamesOfSource(src)), []string{"Alpha", "Beta"}},
		{"未跟踪源码整份算改动行", sortedLines(AllLinesOfSource(src)), []int{1, 2, 3, 4, 5, 6}},
		{"空源码不炸", keys(FuncNamesOfSource("")), []string{}},
		{"没有函数的源码 → 空集", keys(FuncNamesOfSource("package p\n\nvar X = 1\n")), []string{}},
		{"注释里的 func 不算", keys(FuncNamesOfSource("package p\n// func Fake() {}\n")), []string{}},
	}
	for _, c := range checks {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s：期望 %v 实得 %v", c.name, c.want, c.got)
		}
	}
}

// fakeTools 回放 gocyclo / dupl：仓里量的是「现在」，临时目录里量的是 base。
type fakeTools struct {
	repo, now, base, dup string
	broken               bool
}

func (f fakeTools) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	switch c.Path {
	case "fake-gocyclo", "fake-dupl":
		if f.broken {
			return sysexec.Result{ExitCode: -1}, errors.New("exec: not found")
		}
		if len(c.Args) == 1 && c.Args[0] == "-h" {
			return sysexec.Result{ExitCode: 2}, &sysexec.ExitError{Code: 2} // 打印用法退出码非 0 不算不可用
		}
		if c.Path == "fake-dupl" {
			return sysexec.Result{Stdout: []byte(f.dup)}, nil
		}
		if c.Dir == f.repo {
			return sysexec.Result{Stdout: []byte(f.now), ExitCode: 1}, &sysexec.ExitError{Code: 1}
		}
		return sysexec.Result{Stdout: []byte(f.base)}, nil
	default:
		return sysexec.OS{}.Run(ctx, c)
	}
}

func gitT(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("本机没有 git")
	}
	repo, _ := filepath.EvalSymlinks(t.TempDir())
	_ = os.WriteFile(filepath.Join(repo, "f.go"), []byte("package p\n\nfunc edited() {}\n"), 0o600)
	gitT(t, repo, "init", "-q")
	gitT(t, repo, "add", ".")
	gitT(t, repo, "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "-m", "base")
	_ = os.WriteFile(filepath.Join(repo, "f.go"), []byte("package p\n\nfunc edited() { _ = 1 }\n"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "n.go"), []byte("package p\n\nfunc brandnew() {}\n"), 0o600)
	cfg := func(ft fakeTools, gocyclo string) *config.Config {
		ft.repo = repo
		return config.Load(config.Options{Env: map[string]string{"HOME": t.TempDir(), "HARNESS_HOOKS_CONFIG": "/nonexistent",
			"HARNESS_CMD_GIT": "git", "HARNESS_CMD_GOCYCLO": gocyclo, "HARNESS_CMD_DUPL": "fake-dupl"}, Runner: ft})
	}
	call := func(c *config.Config, cmd string) hookio.Result {
		return run(context.Background(), &hookio.Payload{ToolName: "Bash", HookEventName: "PreToolUse", Cwd: repo,
			ToolInput: map[string]any{"command": cmd}}, c)
	}
	worse := fakeTools{now: "32 p edited f.go:3:1\n12 p brandnew n.go:3:1\n", base: "30 p edited f.go:3:1\n"}
	r := call(cfg(worse, "fake-gocyclo"), "git commit -m x")
	checks := []struct {
		name string
		ok   bool
	}{
		{"变糟 + 新函数超标 → deny", r.Kind == hookio.KindDeny && strings.Contains(r.Message, "变糟  30 → 32  edited  f.go:3") &&
			strings.Contains(r.Message, "新增   12  brandnew  n.go:3") && strings.Contains(r.Message, "（1 项）")},
		{"没变糟 → 放行", call(cfg(fakeTools{now: "30 p edited f.go:3:1\n", base: "30 p edited f.go:3:1\n"}, "fake-gocyclo"), "git commit -m x").IsPass()},
		{"SKIP 放行", call(cfg(worse, "fake-gocyclo"), "SKIP_QUALITY_GATE=1 git commit -m x").IsPass()},
		{"没配 gocyclo → 静默放行", call(cfg(worse, ""), "git commit -m x").IsPass()},
		{"工具不可执行 → 提示不拦", call(cfg(fakeTools{broken: true}, "fake-gocyclo"), "git commit -m x").Kind == hookio.KindNote},
		{"不是 commit → 不动作", call(cfg(worse, "fake-gocyclo"), "git status").IsPass()},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("端到端：%s 不成立（首条 %+v）", ck.name, r)
		}
	}
}

func TestDupProblems(t *testing.T) {
	e := &env{files: []string{"a.go"}, changed: map[string]LineSet{"a.go": AllLinesOfSource(strings.Repeat("\n", 19))},
		dupNow: map[string]LineSet{"a.go": AllLinesOfSource(strings.Repeat("\n", 14))}, hasRatchet: true, baseRatio: 0.1, nowRatio: 0.2,
		c: config.Load(config.Options{Env: map[string]string{"HARNESS_HOOKS_CONFIG": "/nonexistent"}}), repo: "/r"}
	ps := e.problems()
	if len(ps) != 2 || !strings.Contains(ps[0], "**② 增量重复率 75.00%**") || !strings.Contains(ps[1], "10.00% → **20.00%**") {
		t.Fatalf("增量与棘轮两项都应报，得 %q", ps)
	}
}
