package agent_review_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func runCheck(t *testing.T, env map[string]string, root string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: env, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: []string{root}, Stdout: &out, Stderr: &errb})
	return code, out.String() + errb.String()
}

// repo 建一个只含给定文件的临时仓（路径 → 内容）。
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	d := t.TempDir()
	for p, s := range files {
		full := filepath.Join(d, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

const (
	draftCall  = "// @agent-role: draft\nconst r = spawnSync(\"claude\", [\"-p\"]);\n"
	reviewCall = "// @agent-role: review\nconst v = spawnSync(\"claude\", [\"-p\"]);\n"
)

// 用例表（20 条）。
func TestSelfTest(t *testing.T) {
	var filler strings.Builder
	filler.WriteString("// @agent-role: draft\n// @agent-role: review\n")
	for i := 0; i < 20; i++ {
		filler.WriteString("// filler\n")
	}
	filler.WriteString("const r = spawnSync(\"claude\", [\"-p\"]);\n")
	cases := []struct {
		name  string
		files map[string]string
		code  int
	}{
		// @positive-control: 「起草腿缺复核腿」这条必然命中 —— 它不命中就只可能是本门坏了
		{"🔴阳性对照：起草腿缺复核腿必须命中", map[string]string{"tools/a.js": draftCall}, 1},
		{"起草+复核成对", map[string]string{"tools/a.js": draftCall + reviewCall}, 0},
		{"🔴P0 违规在前+干净在后，仍必须红", map[string]string{"tools/a.js": draftCall, "tools/z-clean.js": "const x = spawnSync(\"git\", [\"status\"]);\n"}, 1},
		{"起 agent 未标角色", map[string]string{"tools/a.js": "const r = spawnSync(\"claude\", [\"-p\"]);\n"}, 1},
		{"🔴 标注离调用点太远不算数", map[string]string{"tools/a.js": filler.String()}, 1},
		{"solo 带理由", map[string]string{"tools/a.js": "// @agent-role: solo 只读查询，不产出任何交付物\nconst r = spawnSync(\"claude\", [\"-p\"]);\n"}, 0},
		{"solo 缺理由", map[string]string{"tools/a.js": "// @agent-role: solo\nconst r = spawnSync(\"claude\", [\"-p\"]);\n"}, 1},
		{"抓得到折行写法", map[string]string{"tools/a.js": "const r = spawnSync(\n  \"claude\",\n  [\"-p\"]);\n"}, 1},
		{"抓得到 agentCli() 入口（CLI 名可配置）", map[string]string{"tools/a.js": "const a = H.agentCli();\nconst r = spawnSync(a.bin, [...a.args, p]);\n"}, 1},
		{"嵌套目录也扫", map[string]string{"tools/sub/a.js": draftCall}, 1},
		{"不起 agent 的文件不吵", map[string]string{"tools/a.js": "const r = spawnSync(\"git\", [\"status\"]);\nconst m = /x/.exec(s);\n"}, 0},
		{"🔴无可扫文件的仓 → 跳过而不是判门坏", map[string]string{}, 0},
	}
	forms := []string{`execFileSync("claude", ["-p"])`, "execSync(`claude -p ${q}`)", `spawnSync( "claude", [])`,
		`execFile("/usr/local/bin/claude", [])`, `exec("npx claude -p")`}
	for _, f := range forms {
		cases = append(cases, struct {
			name  string
			files map[string]string
			code  int
		}{"抓得到写法：" + f, map[string]string{"tools/a.js": "const r = " + f + ";\n"}, 1})
	}
	for _, c := range cases {
		if code, out := runCheck(t, map[string]string{}, repo(t, c.files)); code != c.code {
			t.Errorf("%s：期望 exit %d，实得 %d\n%s", c.name, c.code, code, out)
		}
	}
	d := repo(t, map[string]string{"tools/a.js": "const r = spawnSync(\"mybot\", [\"-p\"]);\n"})
	if code, _ := runCheck(t, map[string]string{EnvAgentPattern: "mybot"}, d); code != 1 {
		t.Errorf("HARNESS_AGENT_CALL_PATTERN 追加的 CLI 名也抓得到：实得 %d", code)
	}
	if code, _ := runCheck(t, map[string]string{}, d); code != 0 {
		t.Errorf("没设 HARNESS_AGENT_CALL_PATTERN 时 mybot 不算 agent：实得 %d", code)
	}
}

// 补边界：输出形态、扩展名、门自身豁免、坏配置。
func TestEdges(t *testing.T) {
	d := repo(t, map[string]string{
		"x/a.sh":            "# @agent-role: solo\nnode -e 'execSync(\"claude -p\")'\n",
		"x/b.mjs":           "const r = spawnSync(\"claude\");\n",
		"x/c.cjs":           draftCall,
		"x/d.py":            "spawnSync('claude')\n",
		"node_modules/m.js": "spawnSync(\"claude\")\n",
	})
	code, out := runCheck(t, map[string]string{}, d)
	checks := []struct {
		name string
		ok   bool
	}{
		{"exit 1", code == 1},
		{"solo 缺理由报标注所在行", strings.Contains(out, "/x/a.sh:1 @agent-role: solo 没写理由")},
		{"未标角色报调用行", strings.Contains(out, "/x/b.mjs:1 起 agent，但上方 5 行内没有 @agent-role 标注")},
		{"draft 缺 review 按文件报", strings.Contains(out, "/x/c.cjs 有 @agent-role: draft")},
		{".py / node_modules 不扫", !strings.Contains(out, "d.py") && !strings.Contains(out, "node_modules")},
		{"汇总 3 个文件命中", strings.Contains(out, "—— 3 个文件命中")},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：\n%s", c.name, out)
		}
	}
	if code, out := runCheck(t, map[string]string{EnvAgentPattern: "(unclosed"}, d); code != 2 {
		t.Errorf("HARNESS_AGENT_CALL_PATTERN 不是合法正则应 exit 2：%d %s", code, out)
	}
	if code, _ := runCheck(t, map[string]string{}, filepath.Join(d, "nope")); code != 2 {
		t.Errorf("仓根不存在应 exit 2，实得 %d", code)
	}
	if code, out := runCheck(t, map[string]string{}, repo(t, map[string]string{"a.js": draftCall + reviewCall})); code != 0 || !strings.Contains(out, "扫了 1 个文件") {
		t.Errorf("干净仓：%d %s", code, out)
	}
}
