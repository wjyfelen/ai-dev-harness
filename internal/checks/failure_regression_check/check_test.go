package failure_regression_check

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

// fakeAlive 是夹具里「活着」的接住件：钩子 alive-guard、门 alive-check。
func fakeAlive(kind, name string) (bool, string) {
	if (kind == "hooks" && name == "alive-guard") || (kind == "ci" && name == "alive-check") {
		return true, "已实现"
	}
	return false, "注册表里没有"
}

func repoWith(t *testing.T, ledger string) string {
	t.Helper()
	d := t.TempDir()
	if ledger == "" {
		return d
	}
	p := filepath.Join(d, filepath.FromSlash(LedgerRel))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(ledger), 0o600); err != nil {
		t.Fatal(err)
	}
	return d
}

func scan(t *testing.T, ledger string) (int, string) {
	var out bytes.Buffer
	rc := Scan(repoWith(t, ledger), fakeAlive, &out)
	return rc, out.String()
}

// 判据表：退出码 + 输出内容。
func TestSelfTest(t *testing.T) {
	r1 := "| # | 形状 | 一句话判据 | 主要载体 |\n|---|---|---|---|\n" +
		"| S1 | 存活 | … | 钩子 `alive-guard`；CI 门 `alive-check` |\n" +
		"| S2 | 死掉 | … | 每轮注入 + 钩子 `alive-guard`、`dead-guard` |\n" +
		"| S3 | 候选 | … | 每轮注入；Stop 钩子候选 `never-built` |\n"
	rc, out := scan(t, r1)
	// @positive-control: 主表声称的钩子 dead-guard 不存在必须判 1——判 0 就是本门坏了而不是判据没命中
	if rc != 1 {
		t.Errorf("🔴阳性对照：主表声称的钩子缺失必须判 1，实得 %d\n%s", rc, out)
	}
	if !strings.Contains(out, "「钩子 dead-guard」") || !strings.Contains(out, "台账第 4 行") {
		t.Errorf("没点出缺失的 dead-guard 及其行号（顿号连写没归到钩子）：\n%s", out)
	}
	if strings.Contains(out, "alive-guard」没有活着") || strings.Contains(out, "alive-check」没有活着") || strings.Contains(out, "never-built") {
		t.Errorf("活着的接住件或候选被误报：\n%s", out)
	}

	cases := []struct {
		name, ledger string
		code         int
		want         string
	}{
		{"全活 → 干净放行", "| S1 | 存活 | … | 钩子 `alive-guard`；CI 门 `alive-check` |\n", 0, "2 个声称已落地的接住件都还活着"},
		{"主表声称的 CI 门缺失 → 判 1", "| S1 | 存活 | … | CI 门 `gone-check` |\n", 1, "「门 gone-check」"},
		{"正文里的裸名 / 链接不算声称", "| S1 | 存活 | … | 每轮注入 |\n另见 [x](../gone-guard.md) 与 `gone-check`\n", 0, "SKIP"},
		{"无台账仓 → SKIP exit 0", "", 0, "SKIP"},
		{"主表格式脱钩 → 判 2 不假绿", "| 1 | 旧格式 | … | 钩子 `alive-guard` |\n", 2, "失明"},
		{"主表无已落地声称 → SKIP exit 0", "| S1 | 候选 | … | 每轮注入（做不成门） |\n| S2 | 候选 | … | 语言门候选 |\n", 0, "SKIP"},
	}
	for _, c := range cases {
		rc, out := scan(t, c.ledger)
		if rc != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s：期望 %d 含 %q，实得 %d\n%s", c.name, c.code, c.want, rc, out)
		}
	}
}

// 补边界：两种「抽取脱钩」必须判 2，以及抽取细节。
func TestExtractEdges(t *testing.T) {
	cases := []struct {
		name, ledger string
		code         int
	}{
		{"载体列写了钩子+名字但名字不合抽取形态 → 2", "| S1 | x | … | 钩子 `bad name!` |\n", 2},
		{"CI 门在钩子之前也各归各", "| S1 | x | … | CI 门 `alive-check`；钩子 `alive-guard` |\n", 0},
	}
	for _, c := range cases {
		if rc, out := scan(t, c.ledger); rc != c.code {
			t.Errorf("%s：期望 %d 实得 %d\n%s", c.name, c.code, rc, out)
		}
	}
	got := TableClaims([]string{"| S9 | x | … | 钩子 `a`、`b`；门候选 `c`；CI 门 `d` |"})
	var labels []string
	for _, c := range got {
		labels = append(labels, c.Label())
	}
	if strings.Join(labels, ",") != "钩子 a,钩子 b,门 d" {
		t.Errorf("主表抽取 = %v", labels)
	}
}

func TestRegistryAlive(t *testing.T) {
	cases := []struct {
		kind, name string
		want       bool
		why        string
	}{
		{"ci", Name, true, "已实现"},
		{"ci", "registry-check-alias", false, "注册表里没有"}, // 不认别名：台账必须写注册名
		{"ci", "no-such-check", false, "注册表里没有"},
		{"hooks", "no-such-guard", false, "注册表里没有"},
	}
	for _, c := range cases {
		ok, why := RegistryAlive(c.kind, c.name)
		if ok != c.want || !strings.Contains(why, c.why) {
			t.Errorf("%s/%s：得 %v %q", c.kind, c.name, ok, why)
		}
	}
	registry.RegisterCheck(registry.PlaceholderCheck("frc-test-placeholder", "x"))
	if ok, why := RegistryAlive("ci", "frc-test-placeholder"); ok || !strings.Contains(why, "占位") {
		t.Errorf("占位门不算活着：%v %q", ok, why)
	}
}

func TestEntry(t *testing.T) {
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: []string{t.TempDir()}, Stdout: &out, Stderr: &errb})
	if code != 0 || !strings.Contains(out.String(), "SKIP") {
		t.Errorf("真入口：无台账应 SKIP exit 0：%d %s", code, out.String())
	}
}
