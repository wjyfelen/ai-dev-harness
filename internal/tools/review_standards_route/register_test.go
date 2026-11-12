package review_standards_route

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func std(hs []*Hit) map[string]*Hit {
	out := map[string]*Hit{}
	for _, h := range hs {
		out[h.Standard] = h
	}
	return out
}

func diffOf(file string, added ...string) string {
	s := "diff --git a/" + file + " b/" + file + "\n+++ b/" + file + "\n@@ -1,0 +1 @@\n"
	for _, a := range added {
		s += "+" + a + "\n"
	}
	return s
}

// 纯判定表 + 真 git 夹具端到端。
func TestRoute(t *testing.T) {
	cases := []struct {
		name  string
		files []string
		diff  string
		want  string
		hit   bool
	}{
		// @positive-control: 新增一行 `UPDATE t SET` 必然点名工程实践规范；不点名只可能是路由坏了
		{"UPDATE → engineering-practices", []string{"dao/x.go"}, diffOf("dao/x.go", `db.Exec("UPDATE t SET a=1")`), "docs/code/engineering-practices.md", true},
		{"恒定必读", nil, "", "docs/process/change-scope.md", true},
		{"注释行里的 UPDATE 不算", []string{"dao/x.go"}, diffOf("dao/x.go", "// processVar ... UPDATE ..."), "docs/code/engineering-practices.md", false},
		{"测试文件的 for range 不触发性能规范", []string{"a_test.go"}, diffOf("a_test.go", "for _, tc := range cases {"), "docs/performance/checklist.md", false},
		{"业务代码的 for range 触发性能规范", []string{"a.go"}, diffOf("a.go", "for _, x := range xs {"), "docs/performance/checklist.md", true},
		{"handler 文件 → 接口校验（文件名大小写不敏感）", []string{"internal/UserHandler.go"}, "", "docs/code/api-validation.md", true},
		{"凭证赋值", []string{"c.go"}, diffOf("c.go", `password := "x"`), "docs/security/secrets.md", true},
		{"裸 token 词不触发凭证规范", []string{"c.go"}, diffOf("c.go", "token := req.Token"), "docs/security/secrets.md", false},
		{"README 不算技术方案", []string{"README.md"}, "", "docs/writing/tech-design-template.md", false},
		{"docs/ 下的 md 算技术方案", []string{"docs/design.md"}, "", "docs/writing/tech-design-template.md", true},
		{"删除行不触发", []string{"a.go"}, "diff --git a/a.go b/a.go\n-for _, x := range xs {\n", "docs/performance/checklist.md", false},
		{"SQL 大小写不敏感", []string{"m.sql"}, "", "docs/database/table-design.md", true},
	}
	for _, tc := range cases {
		got := std(Route(t.TempDir(), tc.files, tc.diff))
		if _, ok := got[tc.want]; ok != tc.hit {
			t.Errorf("FAIL %s：期望命中=%v", tc.name, tc.hit)
		}
	}
	h := std(Route(t.TempDir(), []string{"a.go"}, diffOf("a.go", "for _, x := range xs {", "for _, y := range ys {")))
	if ev := h["docs/performance/checklist.md"].Evidence; len(ev) != 1 || !strings.Contains(ev[0], `a.go 新增行含 "for _, x := range xs {"`) {
		t.Errorf("证据要指明文件与第一条命中行：%v", ev)
	}
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

type out struct {
	Status string `json:"status"`
	Error  struct {
		Code string `json:"code"`
	} `json:"error"`
	Result struct {
		MustRead            []*Hit   `json:"must_read"`
		MissingFiles        []string `json:"missing_files"`
		TargetRepoStandards []*Hit   `json:"target_repo_standards"`
		PromptSnippet       string   `json:"prompt_snippet"`
	} `json:"result"`
}

func TestEndToEnd(t *testing.T) {
	stdRoot := t.TempDir()
	_ = os.MkdirAll(filepath.Join(stdRoot, "docs", "code"), 0o700)
	_ = os.MkdirAll(filepath.Join(stdRoot, "services", "order"), 0o700)
	_ = os.WriteFile(filepath.Join(stdRoot, "docs", "code", "go-style.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(stdRoot, "services", "order", "conventions.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(stdRoot, "services", "order", "review-memory.md"), []byte("x"), 0o600)
	repoStd := filepath.Join(t.TempDir(), "rs.json")
	_ = os.WriteFile(repoStd, []byte(`[{"match":"order-svc","standards":["services/order/conventions.md"]}]`), 0o600)

	repo := filepath.Join(t.TempDir(), "order-svc")
	_ = os.MkdirAll(filepath.Join(repo, "rules"), 0o700)
	git(t, repo, "init", "-q")
	git(t, repo, "config", "user.email", "t@t")
	git(t, repo, "config", "user.name", "t")
	_ = os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "rules", "a.md"), []byte("x"), 0o600)
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o600)
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "v1")
	_ = os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n\nfunc F(xs []int) {\n\tfor _, x := range xs {\n\t\t_ = x\n\t}\n}\n"), 0o600)
	git(t, repo, "add", ".")

	env := map[string]string{"HARNESS_CMD_GIT": "git", "PATH": os.Getenv("PATH"), "HARNESS_HOME": stdRoot,
		"HARNESS_REVIEW_REPO_STANDARDS": repoStd, "HARNESS_REVIEW_TARGET_OWN_PATHS": "rules"}
	call := func(env map[string]string, args ...string) (int, out, string) {
		var o, errb bytes.Buffer
		c := config.Load(config.Options{Env: env, Home: t.TempDir()})
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &o, Stderr: &errb})
		var r out
		_ = json.Unmarshal(o.Bytes(), &r)
		return code, r, o.String()
	}
	c1, r1, raw := call(env, "--repo", repo, "--staged")
	c2, r2, _ := call(env, "--repo", repo, "--base", "nope")
	c3, r3, _ := call(env, "--repo", filepath.Join(repo, "missing"))
	c4, _, raw4 := call(map[string]string{}, "--repo", repo)
	must := std(r1.Result.MustRead)
	cases := []struct {
		name string
		ok   bool
	}{
		{"staged diff 跑通", all(c1 == 0, r1.Status == "success")},
		{"性能规范按 diff 命中", must["docs/performance/checklist.md"] != nil},
		{"仓匹配 → 该仓特有规范 + 评审记忆", all(must["services/order/conventions.md"] != nil, must["services/order/review-memory.md"] != nil)},
		{"不存在的规范进 missing_files", all(contains(r1.Result.MissingFiles, "docs/performance/checklist.md"), !contains(r1.Result.MissingFiles, "docs/code/go-style.md"))},
		{"被审仓自己的规范：CLAUDE.md + 配置目录下的 md", len(r1.Result.TargetRepoStandards) == 2},
		{"snippet 只列存在的规范 + 无条件动作", strings.Contains(r1.Result.PromptSnippet, stdRoot+"/docs/code/go-style.md") &&
			!strings.Contains(r1.Result.PromptSnippet, "checklist.md —— ") && strings.Contains(r1.Result.PromptSnippet, "无条件动作三")},
		{"base 不存在 → DIFF_FAILED exit 2", all(c2 == 2, r2.Error.Code == "DIFF_FAILED")},
		{"repo 不存在 → MISSING_INPUT exit 2", all(c3 == 2, r3.Error.Code == "MISSING_INPUT")},
		{"没配 git → skipped exit 0", all(c4 == 0, strings.Contains(raw4, `"status":"skipped"`))},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s\n%s", tc.name, raw)
		}
	}
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}
