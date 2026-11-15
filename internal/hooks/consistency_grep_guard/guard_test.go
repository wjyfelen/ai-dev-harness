package consistency_grep_guard

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookrun"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

func kws(diff string) []string {
	out := []string{}
	for _, k := range KeywordsFromDiff(diff) {
		out = append(out, k.KW)
	}
	sort.Strings(out)
	return out
}

// 用例表，后面补边界。
func TestKeywordsFromDiff(t *testing.T) {
	cases := []struct {
		name string
		diff string
		want []string
	}{
		// @positive-control: 结论词被删、阈值被改，两类都必须抽到 —— 抽不到只可能是本门坏了
		{"删掉结论词 + 改旧常量 → 都抽到",
			"--- a/x.go\n+++ b/x.go\n-// 待拍板：上限 30\n+// 上限 50\n-const maxItems = 30\n+const maxItems = 50", []string{"30", "待拍板"}},
		{"结论词还留在 + 行 → 不算删", "-// TODO 待补\n+// TODO 待补，已加注释", []string{}},
		{"裸 skip 不抽，明确写法 it.skip 才抽", "-  it.skip(\"old\", () => {})\n+  it(\"old\", () => {})", []string{".skip(", "it.skip"}},
		{"太常见的数字 / 年份不抽", "-x := 200\n-y := 2020\n+x := 0", []string{}},
		{"带引号的旧字符串值抽到", "-mode := \"legacy-mode\"\n+mode := \"new-mode\"", []string{"legacy-mode"}},
		{"只有 + 行 → 什么都不抽", "+// 待拍板", []string{}},
		// 补：边界
		{"数字前后是 . 或字母 → 不抽", "-v := 1.25 + x30 + 30y + 3.14", []string{}},
		{"10 位数字 → 不抽（超出 2~9 位）", "-id := 1234567890", []string{}},
		{"9 位数字 → 抽", "-id := 123456789", []string{"123456789"}},
		{"纯符号字符串 → 不抽", "-sep := \"----\"", []string{}},
		{"中文字符串不算 \\w → 不抽", "-msg := \"中文提示语\"", []string{}},
		{"--- / +++ 头不算增删", "--- a/待拍板.md\n+++ b/x.md", []string{}},
	}
	for _, tc := range cases {
		if got := kws(tc.diff); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, got)
		}
	}
}

func TestIsOnlyInsideDate(t *testing.T) {
	cases := []struct {
		name, line, kw string
		want           bool
	}{
		{"日期里的数字不算命中", "a.md:3: 2020-07-30 发布", "30", true},
		{"日期外也出现 → 算命中", "a.go:9: timeout = 30 // 2020-07-30", "30", false},
		{"斜杠日期", "a.md:1: 2020/7/30", "30", true},
		{"没有日期 → false", "a.go:1: x = 30", "30", false},
	}
	for _, tc := range cases {
		if got := IsOnlyInsideDate(tc.line, tc.kw); got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

// RE2 改写对照：Numbers 等价于正则 `(?<![\w.])(\d{2,9})(?![\w.])`。
func TestNumbersLookaroundRewrite(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"a 30 b", []string{"30"}},
		{"30", []string{"30"}},
		{"x30 30x 3.30 30.5 _30", nil},
		{"(30) [45],67;", []string{"30", "45", "67"}},
		{"1 12 123456789 1234567890", []string{"12", "123456789"}},
		{"超时30秒", []string{"30"}},
	}
	for _, tc := range cases {
		if got := Numbers(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Numbers(%q)：期望 %q 实得 %q", tc.in, tc.want, got)
		}
	}
}

// RE2 改写对照：IsCommitCmd 等价于 commit(?![-\w])。
func TestIsCommitCmd(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{"git commit -m x", true},
		{"SKIP_X=1 git commit -m x", true},
		{"cd a && git -C /r commit", true},
		{"git commit", true},
		{"git commit-tree abc", false},
		{"git commitx", false},
		{"echo git commit", false},
		{"git commit-tree x; git commit -m y", true},
		{"git status", false},
	}
	for _, tc := range cases {
		if got := IsCommitCmd(tc.cmd); got != tc.want {
			t.Errorf("IsCommitCmd(%q)：期望 %v 实得 %v", tc.cmd, tc.want, got)
		}
	}
}

func TestReposFromCommand(t *testing.T) {
	got := ReposFromCommand("/h", `cd ~/x && git -C "/a b" commit -m y`, "/cwd")
	if want := []string{"/a b", "/h/x", "/cwd"}; !reflect.DeepEqual(got, want) {
		t.Errorf("仓定位：%q", got)
	}
}

func newCfg(fx *testkit.Fixture, log *testkit.NetLog, extra map[string]string) *config.Config {
	e := map[string]string{"HOME": fx.Home, "HARNESS_HOOKS_CONFIG": fx.EmptyConf, "HARNESS_HOOKS_ENABLE": Name,
		"HARNESS_STATE_DIR": filepath.Join(fx.Root, "state"), "HARNESS_CMD_GIT": "git"}
	for k, v := range extra {
		e[k] = v
	}
	return config.Load(config.Options{Env: e, Home: fx.Home,
		Runner:    &testkit.TrapRunner{Inner: sysexec.OS{}, Log: log, Who: Name, Env: fx.GitEnv},
		Transport: &testkit.TrapTransport{Log: log, Who: Name}})
}

func commit(c *config.Config, cwd string) hookrun.Outcome {
	h, _ := registry.LookupHook(Name)
	b, _ := json.Marshal(map[string]any{"hook_event_name": "PreToolUse", "tool_name": "Bash", "session_id": "s1",
		"cwd": cwd, "tool_input": map[string]any{"command": "git commit -qm x"}})
	return hookrun.Dispatch(context.Background(), h, bytes.NewReader(b), c)
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

// 端到端：真 git 仓里删掉「待拍板」，另一个没改的文件还写着 → deny 一次，重跑放行。
func TestEndToEnd(t *testing.T) {
	fx := testkit.NewFixture(t)
	write(t, filepath.Join(fx.Repo, "a.go"), "package r\n\n// 待拍板：上限 30\nconst maxItems = 30\n")
	write(t, filepath.Join(fx.Repo, "doc.md"), "上限 30，仍待拍板\n")
	fx.Git(t, "add", "-A")
	fx.Git(t, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "base")
	write(t, filepath.Join(fx.Repo, "a.go"), "package r\n\n// 上限 50\nconst maxItems = 50\n")
	log := &testkit.NetLog{}
	c := newCfg(fx, log, nil)
	o1, o2 := commit(c, fx.Repo), commit(c, fx.Repo)
	out := string(o1.Stdout)
	checks := []struct {
		name string
		ok   bool
	}{
		{"别处还写着旧结论 / 旧值 → deny", strings.Contains(out, `"permissionDecision":"deny"`)},
		{"列出 doc.md 的命中", strings.Contains(out, "repo/doc.md:1:")},
		{"本次改到的 a.go 不报", !strings.Contains(out, "repo/a.go")},
		{"原样重跑 → 放行", len(o2.Stdout) == 0},
		{"零外发", len(log.Entries()) == 0},
	}
	for _, ck := range checks {
		if !ck.ok {
			t.Errorf("%s：%s", ck.name, out)
		}
	}
}

func TestFailOpen(t *testing.T) {
	fx := testkit.NewFixture(t)
	log := &testkit.NetLog{}
	for name, extra := range map[string]map[string]string{
		"没配 git":      {"HARNESS_CMD_GIT": ""},
		"没配 stateDir": {"HARNESS_STATE_DIR": ""},
		"没有 diff":     nil,
	} {
		if o := commit(newCfg(fx, log, extra), fx.Repo); len(o.Stdout)+len(o.Stderr) != 0 {
			t.Errorf("%s → 零输出，实得 %s", name, o.Stdout)
		}
	}
	if o := commit(newCfg(fx, log, nil), filepath.Join(fx.Root, "home")); len(o.Stdout) != 0 {
		t.Error("不在仓里 → 放行")
	}
}
