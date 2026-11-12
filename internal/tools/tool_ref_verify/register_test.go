package tool_ref_verify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
)

// fakeRunner 代替 `sh -c <catalog>`：按关键词回 catalog JSON（purpose → id）。
type fakeRunner struct {
	purpose map[string]string // 工具 id → purpose（也是查询关键词）
	shell   func(args []string) (sysexec.Result, error)
}

func (f fakeRunner) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Path != "sh" {
		return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Code: 1}
	}
	if f.shell != nil {
		return f.shell(c.Args)
	}
	items := []map[string]string{}
	for id, p := range f.purpose {
		if len(c.Args) > 3 && c.Args[3] == p {
			items = append(items, map[string]string{"id": id, "purpose": p})
		}
	}
	b, _ := json.Marshal(map[string]any{"result": items})
	return sysexec.Result{Stdout: b}, nil
}

func write(t *testing.T, p, body string) {
	t.Helper()
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

type fixture struct {
	tmp, A, B, doc string
	runner         fakeRunner
}

// 🔴 夹具造它真实运行环境的那个场景：「文档里写了一个不存在的路径 + 一句假的『没有工具』」。
func newFixture(t *testing.T) fixture {
	tmp := t.TempDir()
	fx := fixture{tmp: tmp, A: filepath.Join(tmp, "repoA"), B: filepath.Join(tmp, "repoB"), doc: filepath.Join(tmp, "fake.md")}
	write(t, filepath.Join(fx.A, "tools", "bin", "tool-a.js"), "// tool\n")
	write(t, filepath.Join(fx.B, "tools", "tool-b.js"), "// tool\n")
	write(t, filepath.Join(fx.A, "hooks", "sync-guard.js"), "// 🔴 2020-06-01 改造：运行位从「拷贝镜像」改成「软链」\n")
	write(t, fx.doc, strings.Join([]string{
		"| 干活 | `tools/bin/definitely-not-exist-xyz.js` |",
		"| 示例工具甲 | 🔴 没有工具，去工单系统页面手建 |",
		"| 正常的 | `tools/bin/tool-a.js` |",
		"- 第二个工具仓的工具不该被当成没了：`tools/tool-b.js`",
		"- 🔴 2020-01-01 定：必须走 `hooks/sync-guard.js`（实现自述 2020-06-01 改造，倒挂）",
		"- 这条讲的是过去的错结论，不该报：🔴 必须手建 —— 已被 2020-06-01 改造推翻",
		"- 这是 json 不是 js，不该报成路径不存在：`tools/sub/x.default.json`",
		"- 省前缀的引用要被抓到：`alpha/sub/x-tool.js`",
	}, "\n"))
	fx.runner = fakeRunner{purpose: map[string]string{"tool-a": "示例工具甲", "tool-b": "示例工具乙"}}
	return fx
}

func (fx fixture) verifier(env map[string]string) *Verifier {
	if env == nil {
		env = map[string]string{"HARNESS_TRV_CATALOG_CMD": "my-catalog"}
	}
	c := config.Load(config.Options{Env: env, Home: fx.tmp, Runner: fx.runner})
	v := NewVerifier(context.Background(), c)
	v.Repos = []Repo{{"repoA", fx.A}, {"repoB", fx.B}}
	v.BareDirs = bareDirs([]string{"alpha"})
	return v
}

func (fx fixture) scan(v *Verifier) ([]Finding, []string) {
	pat := v.LoadPatterns()
	fds := v.Scan([]string{fx.doc}, "selftest", fx.tmp, pat, v.CatalogIDs(), v.BasenameIndex())
	return fds, v.ConfirmAbsence(fds, pat.Absence)
}

func kinds(fds []Finding) map[string]bool {
	out := map[string]bool{}
	for _, f := range fds {
		out[f.Kind] = true
	}
	return out
}

func anyRef(fds []Finding, pred func(Finding) bool) bool {
	for _, f := range fds {
		if pred(f) {
			return true
		}
	}
	return false
}

// 用例表。
func TestSelfTestCases(t *testing.T) {
	fx := newFixture(t)
	fds, errs := fx.scan(fx.verifier(nil))
	k := kinds(fds)
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 夹具里不存在的 definitely-not-exist-xyz.js 必然报 PATH_GONE——抓不到就只可能是本工具坏了
		{"能抓到不存在的路径", k["PATH_GONE"]},
		{"FALSE_ABSENCE 能抓到假的「没有工具」", k["FALSE_ABSENCE"]},
		{"存在的路径不误报", !anyRef(fds, func(f Finding) bool { return f.Ref == "tools/bin/tool-a.js" && f.Level == "DRIFT" })},
		{"catalog 可用（查询未抛错）", len(errs) == 0},
		{"第二个工具仓的工具不误报成 PATH_GONE", !anyRef(fds, func(f Finding) bool { return f.Ref == "tools/tool-b.js" })},
		{"STALE_HARD_CLAIM 能抓到「实现自述改造晚于断言」", k["STALE_HARD_CLAIM"]},
		{"「已被…推翻」的历史记录不误报", !anyRef(fds, func(f Finding) bool { return strings.Contains(f.Ref, "已被 2020-06-01 改造推翻") })},
		{".json 不被截成 .js 误报", !anyRef(fds, func(f Finding) bool { return strings.HasSuffix(f.Ref, "x.default.js") })},
		{"省略 tools/ 前缀的引用能抓到", anyRef(fds, func(f Finding) bool { return f.Kind == "BARE_PATH" && f.Ref == "alpha/sub/x-tool.js" })},
	}
	for _, tc := range cases {
		if !tc.ok {
			b, _ := json.MarshalIndent(fds, "", " ")
			t.Errorf("FAIL %s\n%s", tc.name, b)
		}
	}
}

// RE2 没有 lookaround：显式扫描必须与带断言的正则同判。
func TestRefScanners(t *testing.T) {
	cases := []struct {
		line string
		want []string
	}{
		{"`tools/bin/a.js`", []string{"tools/bin/a.js"}},
		{"`tools/sub/x.default.json`", nil},
		{"tools/a.js.bak.jsx", []string{"tools/a.js"}}, // 贪婪回溯到「后跟非字母数字」的那个 .js
		{"tools/a.js和tools/b.js", []string{"tools/a.js", "tools/b.js"}},
		{"xtools/a.js", []string{"tools/a.js"}}, // PATH_RE 没有左边界
		{"tools/.js", nil},                      // .js 前至少一个字符
		{"tools/a.jsX tools/b.js_", []string{"tools/b.js"}},
	}
	for _, tc := range cases {
		if got := pathRefs(tc.line); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("pathRefs(%q) = %v，期望 %v", tc.line, got, tc.want)
		}
	}
	dirs := bareDirs([]string{"alpha", "bad/x", " beta "})
	bare := []struct {
		line string
		want []string
	}{
		{"`alpha/sub/x.js`", []string{"alpha/sub/x.js"}},
		{"tools/alpha/x.js", nil}, // 前面是 `/`：属于 tools/ 引用，不是省前缀
		{"xalpha/x.js", nil},      // 左边界
		{"见 beta/y.js。", []string{"beta/y.js"}},
		{"bad/x/z.js", nil}, // 非法目录名被丢弃
	}
	for _, tc := range bare {
		if got := bareRefs(tc.line, dirs); strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("bareRefs(%q) = %v，期望 %v", tc.line, got, tc.want)
		}
	}
	if bareRefs("alpha/x.js", nil) != nil {
		t.Error("没配 bareToolDirs → 判据 5 关闭")
	}
}

func TestExtractCapability(t *testing.T) {
	v := newFixture(t).verifier(nil)
	abs := v.LoadPatterns().Absence
	cases := []struct {
		line string
		want string
	}{
		{"| 示例工具甲 | 🔴 没有工具，去工单系统页面手建 |", "示例工具甲"},
		{"| 🔴 没有工具 | x |", ""}, // 第一格本身就是断言词
		{"| 这一格超过十二个字符所以不算能力名 | 没有工具 |", ""},
		{"登录态修复 没有工具", "登录态修复"},
		{"目前没有工具化的登录态修复通道", "目前,登录态修复通道"},
	}
	for _, tc := range cases {
		if got := strings.Join(ExtractCapability(tc.line, abs), ","); got != tc.want {
			t.Errorf("ExtractCapability(%q) = %q，期望 %q", tc.line, got, tc.want)
		}
	}
}

// catalog 命令失败必须报错（exit 2），不许静默当「没有这个工具」。
func TestCatalogCommand(t *testing.T) {
	fx := newFixture(t)
	ok := fx.runner
	ok.shell = func(args []string) (sysexec.Result, error) {
		if !strings.Contains(args[1], `"$1"`) || args[3] != "示例工具甲" {
			return sysexec.Result{ExitCode: 1}, errors.New("bad args")
		}
		return sysexec.Result{Stdout: []byte(`noise {"result":[{"id":"tool-a","purpose":"示例工具甲"},{"purpose":"no id"}]}`)}, nil
	}
	fx.runner = ok
	fds, errs := fx.scan(fx.verifier(map[string]string{"HARNESS_TRV_CATALOG_CMD": "my-catalog"}))
	hit := anyRef(fds, func(f Finding) bool {
		return f.Kind == "FALSE_ABSENCE" && len(f.Candidates) == 1 && f.Candidates[0] == "tool-a"
	})
	if len(errs) != 0 || !hit {
		t.Errorf("catalog 命令可用时应按其结果判 FALSE_ABSENCE：errs=%v", errs)
	}
	bad := newFixture(t)
	bad.runner.shell = func([]string) (sysexec.Result, error) {
		return sysexec.Result{ExitCode: 3, Stderr: []byte("boom")}, &sysexec.ExitError{Code: 3}
	}
	_, errs2 := bad.scan(bad.verifier(map[string]string{"HARNESS_TRV_CATALOG_CMD": "my-catalog"}))
	if len(errs2) == 0 || !strings.Contains(errs2[0], "执行失败") {
		t.Errorf("catalog 命令失败应报错，得 %v", errs2)
	}
}

// 端到端：run 扫规范仓 rules/docs/skills，输出 JSON；catalog 失败 → exit 2。
func TestRun(t *testing.T) {
	std := t.TempDir()
	write(t, filepath.Join(std, "docs", "a.md"), "引用 `tools/gone.js`\n")
	write(t, filepath.Join(std, "rules", "r.md"), "ok\n")
	call := func(env map[string]string, args ...string) (int, string) {
		var out, errb bytes.Buffer
		c := config.Load(config.Options{Env: env, Home: t.TempDir(), Runner: fakeRunner{shell: func([]string) (sysexec.Result, error) {
			return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Code: 1}
		}}})
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
		return code, out.String()
	}
	c1, o1 := call(map[string]string{"HARNESS_HOME": std})
	write(t, filepath.Join(std, "docs", "b.md"), "| 示例工具甲 | 没有工具 |\n")
	c2, o2 := call(map[string]string{"HARNESS_HOME": std, "HARNESS_TRV_CATALOG_CMD": "x"}, "--scope", "standards")
	c3, o3 := call(map[string]string{}, "--standards-root", std, "--scope", "memory")
	if c1 != 0 || !strings.Contains(o1, `"status": "no_hit"`) || !strings.Contains(o1, `"scanned_files": 2`) || !strings.Contains(o1, "PATH_GONE") {
		t.Errorf("有漂移应 status=no_hit、exit 0：%d\n%s", c1, o1)
	}
	if c2 != 2 || !strings.Contains(o2, `"status": "failed"`) {
		t.Errorf("catalog 失败应 exit 2：%d\n%s", c2, o2)
	}
	if c3 != 0 || !strings.Contains(o3, `"status": "success"`) || !strings.Contains(o3, `"scanned_files": 0`) {
		t.Errorf("没配 memoryDir 时 --scope memory 什么都不扫：%d\n%s", c3, o3)
	}
}
