package local_path_check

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

// 路径前缀用拼接——本测试文件自己不该被本门扫中。
const users, home = "/" + "Users", "/" + "home"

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

// 命中 / 不命中夹具。
func TestSelfTestFixtures(t *testing.T) {
	d := t.TempDir()
	hit := map[string]string{
		"a": `CONF="` + users + `/alice/src/tool-local/.config/local.json"` + "\n",
		"b": "const p = '" + home + "/bob/src/x'\n",
		"h": "cd ~/src/tool-remote/tools && bin/q\n",
	}
	clean := map[string]string{
		"c": `CONF="$HOME/src/tool-local/.config/local.json"` + "\n",
		"i": "const P = '" + users + "/x/.claude/memory/a.md'\n",
		"e": "path.join(os.homedir(), 'code', 'x')\n",
		"f": "本地目录叫 tool-local（上游仓名叫 tool-remote）\n",
		"g": "git clone https://example.com/team/tool-remote.git\n",
	}
	for n, s := range hit {
		writeFile(t, filepath.Join(d, n), s)
	}
	for n, s := range clean {
		writeFile(t, filepath.Join(d, n), s)
	}
	// deny 模式：上游仓名只在「紧跟 /tools」或「cd 进去」时才算本地路径用法（含 `|`，标签拼接不许断）
	writeFile(t, filepath.Join(d, DenyFile), "# 上游仓名当本地路径用\ntool-remote/(tools|\\.config)\n")
	code, out := runCheck(t, d)
	// @positive-control: 夹具 a、b、h 三条写死的本机路径必然命中——抓不到就只可能是本门坏了
	if code != 1 {
		t.Fatalf("有命中却没返回 1（rc=%d）：\n%s", code, out)
	}
	for n := range hit {
		if !strings.Contains(out, "/"+n+":1") {
			t.Errorf("%s 该命中却没命中：\n%s", n, out)
		}
	}
	for n := range clean {
		if strings.Contains(out, "/"+n+":") {
			t.Errorf("%s 是反例，不该命中却命中了：\n%s", n, out)
		}
	}
	if !strings.Contains(out, `[deny: tool-remote/(tools|\.config)]`) || !strings.Contains(out, "3 处写死了本机路径") {
		t.Errorf("deny 标签 / 计数不对：\n%s", out)
	}
}

func TestEdges(t *testing.T) {
	cases := []struct {
		name string
		line string
		want bool
	}{
		{"单字母用户名是夹具占位，不报", users + "/x/a", false},
		{"两字母用户名报", users + "/ab/a", true},
		{"大写用户名不在判据内", users + "/Alice/a", false},
		{"home 下带点的用户名", home + "/a.b/x", true},
		{"没有尾随斜杠不算路径", users + "/alice", false},
	}
	for _, c := range cases {
		if got := homeRe.MatchString(c.line); got != c.want {
			t.Errorf("%s：期望 %v 实得 %v", c.name, c.want, got)
		}
	}
}

func TestBrokenAndClean(t *testing.T) {
	d := t.TempDir()
	writeFile(t, filepath.Join(d, "ok.md"), "$HOME/x\n")
	if code, out := runCheck(t, d); code != 0 || !strings.Contains(out, "✅") {
		t.Errorf("干净目录应 exit 0：%d %s", code, out)
	}
	writeFile(t, filepath.Join(d, DenyFile), "[unclosed\n")
	if code, out := runCheck(t, d); code != 2 || !strings.Contains(out, "正则写错") {
		t.Errorf("deny 正则写错应 exit 2：%d %s", code, out)
	}
	if code, _ := runCheck(t, filepath.Join(d, "nope")); code != 2 {
		t.Errorf("扫描根不存在应 exit 2，实得 %d", code)
	}
}
