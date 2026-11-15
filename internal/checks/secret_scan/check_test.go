package secret_scan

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

// 🔴 假凭证要**拼出来**，不能在源码里写成完整形态 —— 否则本门在仓根扫中自己的测试。

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runCheck(t *testing.T, root string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: []string{root}, Stdout: &out, Stderr: &errb})
	return code, out.String() + errb.String()
}

// 夹具表（文件名 a…q 不变）。
func fixtures() (hit, clean map[string]string) {
	hit = map[string]string{
		"a": `token = "glpat-` + strings.Repeat("A", 22) + `"` + "\n",
		"b": "AWS_KEY=AKIA" + "ABCDEFGHIJKLMNOP\n",
		"c": "-----BEGIN RSA " + "PRIVATE KEY-----\n",
		"e": "url: https://user:" + "supersecret" + "@example.com/x.git\n",
		// 内联 DB 密码：`MYSQL_PWD=<字面量>` 这种写法前面几条模式都不认，单列一条。
		"h": "MYSQL_PWD=" + "'hunter2xx'" + " mysql -h db -u u\n",
		// IM 群机器人 webhook 明文（Slack、飞书/Lark 两种形态）
		"j": "curl -X POST https://open.larksuite.com/open-apis/bot/v2/hook/" + "00000000-1111-2222-3333-444444444444\n",
		"l": "curl -X POST https://hooks.slack.com/services/T" + "0000000AA" + "/B" + "0000000BB" + "/" + "abcdefghijklmnopqrstuvwx\n",
		// 代码托管 / IM / 云厂商的结构化 token
		"m": "GH=ghp_" + "abcdefghijklmnopqrstuvwxyz0123456789\n",
		"n": "GH=github_pat_" + "11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz\n",
		"o": "SLACK=xoxb-" + "123456789012-abcdefghijkl\n",
		"p": "KEY=AIza" + "SyA-abcdefghijklmnopqrstuvwxyz012345\n",
	}
	clean = map[string]string{
		// 反例：带变量占位的 CI clone URL，不是凭证
		"f": `git clone "https://gitlab-ci-token:${CI_JOB_TOKEN}@${CI_SERVER_HOST}/x/y.git"` + "\n",
		// 反例：正文里讨论凭证怎么取
		"g": "PAT 放在本地配置的 secrets.api_token 里，别用正则抠\n",
		// 反例：从环境变量取密码，正是我们要求的写法
		"i": `MYSQL_PWD="$APP_TEST_DB_PASSWORD" mysql -h db -u u` + "\n",
		// 反例：正文里提到这些前缀本身
		"q": "前缀 ghp_ / github_pat_ / xoxb- / AIza 的串都按凭证处理\n",
		// 反例：从环境变量取 webhook
		"k": `curl -X POST "$ALERT_WEBHOOK_URL" -d @payload.json` + "\n",
	}
	return hit, clean
}

func TestSelfTestFixtures(t *testing.T) {
	d := t.TempDir()
	hit, clean := fixtures()
	for n, s := range hit {
		writeFile(t, filepath.Join(d, n), s)
	}
	for n, s := range clean {
		writeFile(t, filepath.Join(d, n), s)
	}
	code, out := runCheck(t, d)
	// @positive-control: 夹具 a b c e h j l m n o p 十一条拼出来的假凭证必然命中，漏检就只可能是本门坏了
	if code != 1 {
		t.Errorf("有真凭证应 exit 1，实得 %d：\n%s", code, out)
	}
	for n := range hit {
		if !strings.Contains(out, "/"+n+":1") {
			t.Errorf("%s 这条假凭证**没被检出**", n)
		}
	}
	for n := range clean {
		if strings.Contains(out, "/"+n+":") {
			t.Errorf("%s 是反例，**不该命中**却命中了", n)
		}
	}
	for _, s := range hit {
		if strings.Contains(out, strings.TrimSpace(s)) {
			t.Errorf("输出里出现了凭证原文（只许给位置）：%q", s)
		}
	}
}

func TestEachPatternHasAHit(t *testing.T) {
	hit, _ := fixtures()
	names := map[string]bool{}
	for _, s := range hit {
		for _, p := range Patterns {
			if p.Re.MatchString(s) {
				names[p.Name] = true
			}
		}
	}
	// 夹具不覆盖 anthropic / openai / app-secret-json，补边界
	extra := []string{
		"k=sk-ant-" + strings.Repeat("a", 20),
		"k=sk-" + strings.Repeat("a", 32),
		`"app_secret" : "` + strings.Repeat("A", 20) + `"`,
	}
	for _, s := range extra {
		for _, p := range Patterns {
			if p.Re.MatchString(s) {
				names[p.Name] = true
			}
		}
	}
	for _, p := range Patterns {
		if !names[p.Name] {
			t.Errorf("模式 %s 没有任何夹具能命中 —— 判据失效时测不出来", p.Name)
		}
	}
}

func TestBoundaries(t *testing.T) {
	cases := []struct {
		name string
		line string
		want bool
	}{
		{"glpat 19 位不够长", "glpat-" + strings.Repeat("A", 19), false},
		{"glpat 20 位", "glpat-" + strings.Repeat("A", 20), true},
		{"AKIA 后 15 位不够", "AKIA" + strings.Repeat("A", 15), false},
		{"url 密码段 5 位不够", "https://u:" + "abcde" + "@h/x", false},
		{"url 密码段带 $ 是变量占位", "https://u:" + "$TOKEN12" + "@h/x", false},
		{"PGPASSWORD 双引号字面量", "PGPASS" + "WORD=" + `"abcd"`, true},
		{"PGPASSWORD 带 $( 是取值", "PGPASS" + "WORD=" + `"$(cat f)"`, false},
		{"slack token 太短", "xoxb-" + "123456789", false},
	}
	for _, c := range cases {
		got := false
		for _, p := range Patterns {
			got = got || p.Re.MatchString(c.line)
		}
		if got != c.want {
			t.Errorf("%s：期望 %v 实得 %v", c.name, c.want, got)
		}
	}
}

func TestAllowListAndExclusions(t *testing.T) {
	d := t.TempDir()
	tok := "AKIA" + "ABCDEFGHIJKLMNOP"
	writeFile(t, filepath.Join(d, "sub", "x.txt"), tok+"\n")
	writeFile(t, filepath.Join(d, ".git", "config"), tok+"\n")
	writeFile(t, filepath.Join(d, "node_modules", "m.js"), tok+"\n")
	writeFile(t, filepath.Join(d, "bin.dat"), tok+"\x00\n")
	writeFile(t, filepath.Join(d, AllowFile), "sub/x.txt:aws-akid\n")
	code, out := runCheck(t, d)
	if code != 0 || !strings.Contains(out, "(已登记豁免)") || strings.Contains(out, "🔴") {
		t.Errorf("登记豁免后应 exit 0 且标「已登记豁免」，.git / node_modules / 二进制 / 豁免表本身不扫：%d\n%s", code, out)
	}
	// 豁免按相对路径写：扫描根传 `.` 风格的路径也认（同一份豁免表两边行为一致）
	writeFile(t, filepath.Join(d, AllowFile), "sub/x.txt:gitlab-pat\n")
	if code, out := runCheck(t, d); code != 1 || !strings.Contains(out, "命中 [aws-akid]") {
		t.Errorf("模式名对不上的豁免不该生效：%d\n%s", code, out)
	}
}

func TestCleanAndBroken(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "ok.md"), "nothing here\n")
	if code, out := runCheck(t, d); code != 0 || !strings.Contains(out, "✅") {
		t.Errorf("干净目录应 exit 0：%d %s", code, out)
	}
	if code, _ := runCheck(t, filepath.Join(d, "no-such-dir")); code != 2 {
		t.Errorf("扫描根不存在 = 工具坏了，应 exit 2，实得 %d", code)
	}
}
