package deny_words_check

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

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runCheck(t *testing.T, env map[string]string, root string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: env, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: []string{root}, Stdout: &out, Stderr: &errb})
	return code, out.String() + errb.String()
}

// 夹具：夹具与词表都在临时目录现场生成，仓里不留任何词。
func fixture(t *testing.T) (dir, w1, w2 string) {
	d := t.TempDir()
	w1, w2 = "zq"+"xwidgetco", "in"+"ternal-zqx"
	writeFile(t, filepath.Join(d, "words"), "# 注释行不算词\n\n"+w1+"\n"+w2+`\.example`+"\n")
	writeFile(t, filepath.Join(d, "repo", "hit.md"), "made by "+"ZQXWidgetCo"+"\n")
	writeFile(t, filepath.Join(d, "repo", "sub", "b.js"), `const u = "`+w2+`.example";`+"\n")
	writeFile(t, filepath.Join(d, "repo", "clean.md"), "一个干净的文件\n# 注释行不算词\n")
	writeFile(t, filepath.Join(d, "repo", ".git", "config"), w1+"\n") // .git 下不扫
	writeFile(t, filepath.Join(d, "badwords"), "[unclosed\n")
	return d, w1, w2
}

func TestScan(t *testing.T) {
	d, w1, w2 := fixture(t)
	words, _ := os.ReadFile(filepath.Join(d, "words"))
	var out bytes.Buffer
	rc := Scan(filepath.Join(d, "repo"), strings.Split(strings.TrimSuffix(string(words), "\n"), "\n"), &out)
	s := out.String()
	checks := []struct {
		name string
		ok   bool
	}{
		// @positive-control: hit.md 与 sub/b.js 必然命中（大小写不同也算），漏检就只可能是本门坏了
		{"有命中时应返回 1", rc == 1},
		{"hit.md（大小写不同）被检出", strings.Contains(s, "/hit.md:1")},
		{"sub/b.js 被检出", strings.Contains(s, "/sub/b.js:1")},
		{"词表行号是原文件行号（第 4 行）", strings.Contains(s, "[词表第 4 行]")},
		{"clean.md / .git 不该命中", !strings.Contains(s, "clean.md") && !strings.Contains(s, ".git/")},
		{"输出里不出现词本身", !strings.Contains(strings.ToLower(s), w1) && !strings.Contains(strings.ToLower(s), w2)},
	}
	for _, c := range checks {
		if !c.ok {
			t.Errorf("%s：\n%s", c.name, s)
		}
	}
}

func TestEntry(t *testing.T) {
	d, _, _ := fixture(t)
	repo := filepath.Join(d, "repo")
	cases := []struct {
		name string
		env  map[string]string
		code int
		want string
	}{
		{"没设变量应打印跳过并 exit 0", map[string]string{}, 0, "跳过"},
		{"变量指向不存在的文件应返回 2", map[string]string{EnvWordsFile: filepath.Join(d, "no-such-file")}, 2, "读不到"},
		{"真入口有命中应 exit 1", map[string]string{EnvWordsFile: filepath.Join(d, "words")}, 1, "命中了仓外词表"},
		{"正则写错应返回 2", map[string]string{EnvWordsFile: filepath.Join(d, "badwords")}, 2, "正则写错"},
		{"残留 HARNESS_SELF_TEST 不改变行为", map[string]string{"HARNESS_SELF_TEST": "1"}, 0, "跳过"},
	}
	for _, c := range cases {
		code, out := runCheck(t, c.env, repo)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s：得 %d\n%s", c.name, code, out)
		}
	}
	empty := t.TempDir()
	writeFile(t, filepath.Join(empty, "ok.md"), "fine\n")
	if code, out := runCheck(t, map[string]string{EnvWordsFile: filepath.Join(d, "words")}, empty); code != 0 || !strings.Contains(out, "✅") {
		t.Errorf("干净目录应 exit 0：%d %s", code, out)
	}
}
