package agent_review_check

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// goPkg 拼一个 Go 源文件：package + 正文。
func goPkg(pkg, body string) string { return "package " + pkg + "\n\n" + body }

const (
	// runAgent 是「包装函数」形态：本身不标注，标注落在它的每个调用处（与 review_accuracy_weekly 同款）。
	wrapper = `func runAgent(c *config.Config, prompt string) {
	bin, args := c.AgentCLI()
	_, _ = c.Runner().Run(ctx, sysexec.Cmd{Path: bin, Args: append(args, prompt)})
}
`
	bothLegs = `func deps(c *config.Config) {
	// @agent-role: draft —— 起草腿
	runAgent(c, "draft")
	// @agent-role: review —— 复核腿
	runAgent(c, "review")
}
`
)

func TestGoSource(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		code  int
	}{
		// @positive-control: 经 sysexec 注入点起 AgentCLI、上方没有任何 @agent-role、也没有调用处 —— 必然命中
		{"🔴阳性对照：Go 直接起 agent 未标注", map[string]string{"x/a.go": goPkg("x", wrapper)}, 1},
		{"包装函数 + 两条腿各自标注", map[string]string{"x/a.go": goPkg("x", wrapper+bothLegs)}, 0},
		{"🔴包装函数 + 只有起草腿", map[string]string{"x/a.go": goPkg("x", wrapper+"func d(c *config.Config) {\n\t// @agent-role: draft\n\trunAgent(c, \"p\")\n}\n")}, 1},
		{"🔴包装函数的某个调用处没标注", map[string]string{"x/a.go": goPkg("x", wrapper+bothLegs+"func e(c *config.Config) {\n\trunAgent(c, \"p\")\n}\n")}, 1},
		{"调用处在同包另一个文件", map[string]string{"x/a.go": goPkg("x", wrapper), "x/b.go": goPkg("x", bothLegs)}, 0},
		{"导出的包装函数被别的包以 <包名>.<函数> 调用", map[string]string{
			"x/a.go": goPkg("x", strings.Replace(wrapper, "runAgent", "RunAgent", 1)),
			"y/b.go": goPkg("y", strings.ReplaceAll(bothLegs, "runAgent(", "x.RunAgent(")),
		}, 0},
		{"两层包装：标注在最外层调用处", map[string]string{"x/a.go": goPkg("x", wrapper+
			"func mid(c *config.Config, p string) { runAgent(c, p) }\n"+strings.ReplaceAll(bothLegs, "runAgent(", "mid("))}, 0},
		{"直接标注在起 agent 的调用上方（solo 带理由）", map[string]string{"x/a.go": goPkg("x",
			"func q(c *config.Config) {\n\tbin, _ := c.AgentCLI()\n\t// @agent-role: solo 只读查询，不产出交付物\n\t_, _ = c.Runner().Run(ctx, sysexec.Cmd{Path: bin})\n}\n")}, 0},
		{"🔴solo 缺理由", map[string]string{"x/a.go": goPkg("x",
			"func q(c *config.Config) {\n\tbin, _ := c.AgentCLI()\n\t// @agent-role: solo\n\t_, _ = c.Runner().Run(ctx, sysexec.Cmd{Path: bin})\n}\n")}, 1},
		{"🔴exec.Command 直调 claude", map[string]string{"x/a.go": goPkg("x", "func q() { _ = exec.Command(\"claude\", \"-p\").Run() }\n")}, 1},
		{"🔴Cmd 走变量、函数里出现 sysexec.Cmd", map[string]string{"x/a.go": goPkg("x",
			"func q(c *config.Config) {\n\tbin, _ := c.AgentCLI()\n\tcmd := sysexec.Cmd{Path: bin}\n\t_, _ = c.Runner().Run(ctx, cmd)\n}\n")}, 1},
		{"不起 agent 的 Run 不吵", map[string]string{"x/a.go": goPkg("x",
			"func g(c *config.Config) {\n\tgit, _ := c.Need(\"git\")\n\t_, _ = c.Runner().Run(ctx, sysexec.Cmd{Path: git})\n}\n")}, 0},
		{"只取 AgentCLI 判有没有配、不起进程，不算调用点", map[string]string{"x/a.go": goPkg("x",
			"func m(c *config.Config) bool { bin, _ := c.AgentCLI(); return bin == \"\" }\n")}, 0},
		{"_test.go / testdata / vendor 不扫", map[string]string{
			"x/a_test.go": goPkg("x", wrapper), "x/testdata/t.go": goPkg("t", wrapper), "vendor/v/v.go": goPkg("v", wrapper),
		}, 0},
	}
	for _, c := range cases {
		if code, out := runCheck(t, map[string]string{}, repo(t, c.files)); code != c.code {
			t.Errorf("%s：期望 exit %d，实得 %d\n%s", c.name, c.code, code, out)
		}
	}
	d := repo(t, map[string]string{"x/a.go": goPkg("x", "func q(c *config.Config) {\n\t_, _ = c.Runner().Run(ctx, sysexec.Cmd{Path: \"mybot\"})\n}\n")})
	if code, _ := runCheck(t, map[string]string{EnvAgentPattern: "mybot"}, d); code != 1 {
		t.Errorf("HARNESS_AGENT_CALL_PATTERN 追加的 CLI 名在 Go 里也抓得到：实得 %d", code)
	}
	if code, _ := runCheck(t, map[string]string{}, d); code != 0 {
		t.Errorf("没设 HARNESS_AGENT_CALL_PATTERN 时 mybot 不算 agent：实得 %d", code)
	}
}

func TestGoEdges(t *testing.T) {
	code, out := runCheck(t, map[string]string{}, repo(t, map[string]string{"x/a.go": goPkg("x", wrapper+"func e(c *config.Config) {\n\trunAgent(c, \"p\")\n}\n")}))
	checks := []struct {
		name string
		ok   bool
	}{
		{"exit 1", code == 1},
		{"报到没标注的调用处那一行（第 8 行）", strings.Contains(out, "/x/a.go:8 起 agent")},
		{"不重复报包装函数内部那一行", !strings.Contains(out, "/x/a.go:5 ")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：\n%s", c.name, out)
		}
	}
	if code, out := runCheck(t, map[string]string{}, repo(t, map[string]string{"x/a.go": "package x\nfunc (\n"})); code != 2 {
		t.Errorf("Go 源码解析失败 = 门自己坏了，应 exit 2：%d %s", code, out)
	}
}

// 真实载荷：本仓自己的 Go 源码。门必须看得见 review_accuracy_weekly 起 agent 的那处，且判它合规；
// 把那份源码里的 @agent-role 标注删掉后必须红 —— 否则本门在本仓是瞎的（本仓只有 Go 源码，脚本判据在这里扫不到任何东西）。
func TestRealRepo(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	agent, _ := AgentRe("")
	var out strings.Builder
	if code := Scan(root, agent, &out); code != 0 {
		t.Fatalf("本仓应干净：exit %d\n%s", code, out.String())
	}
	m := regexp.MustCompile(`直接起 agent 的调用点 (\d+) 个`).FindStringSubmatch(out.String())
	if m == nil || m[1] == "0" {
		t.Fatalf("本仓 Go 源码里至少有 1 个起 agent 的调用点，门却一个都没看见（失明）：\n%s", out.String())
	}
	src, err := os.ReadFile(filepath.Join(root, "internal", "tools", "review_accuracy_weekly", "register.go"))
	if err != nil {
		t.Fatal(err)
	}
	stripped := regexp.MustCompile(`(?m)^.*@agent-role:.*\n`).ReplaceAllString(string(src), "")
	// @positive-control: 真实的起 agent 代码去掉标注后必然命中
	if code, o := runCheck(t, map[string]string{}, repo(t, map[string]string{"w/register.go": stripped})); code != 1 {
		t.Errorf("去掉标注的真实源码应命中：exit %d\n%s", code, o)
	}
}
