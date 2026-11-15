package review_agent_guard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

const mark = "EXAMPLE-CHECKLIST-MARK"

// 测试自己注入的示例形态。
func testEnv() map[string]string {
	return map[string]string{
		"HARNESS_CMD_GIT":                "git",
		"HARNESS_REVIEWER_PATTERN":       `review|评审|审查`,
		"HARNESS_REVIEWER_SKILL_PATTERN": `(^|:)(code-review|requesting-code-review)$`,
		"HARNESS_REVIEW_CHECKLIST_MARK":  mark,
	}
}

type fixture struct {
	t                  *testing.T
	root, repo, target string
	n                  int
	trap               *testkit.NetLog
}

func (fx *fixture) sh(dir string, args ...string) {
	fx.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		fx.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (fx *fixture) write(rel, s string) {
	fx.t.Helper()
	p := filepath.Join(fx.repo, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		fx.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		fx.t.Fatal(err)
	}
}

// 🔴 夹具走真实那条路：真建 git 仓 + 上游、真写 transcript，调 decide 全链路。
func newFixture(t *testing.T) *fixture {
	root := t.TempDir()
	fx := &fixture{t: t, root: root, repo: filepath.Join(root, "repo"), trap: &testkit.NetLog{}}
	remote := filepath.Join(root, "remote.git")
	fx.sh(root, "init", "-q", "--bare", remote)
	fx.sh(root, "init", "-q", fx.repo)
	fx.sh(fx.repo, "config", "user.email", "t@t")
	fx.sh(fx.repo, "config", "user.name", "t")
	fx.write("a.go", "package a\n")
	fx.sh(fx.repo, "add", ".")
	fx.sh(fx.repo, "commit", "-qm", "init")
	fx.sh(fx.repo, "remote", "add", "origin", remote)
	fx.sh(fx.repo, "push", "-qu", "origin", "HEAD:main")
	fx.write("lib/parser.go", "package lib\n")
	fx.write("lib/parser_test.go", "package lib\n")
	fx.sh(fx.repo, "add", ".")
	fx.sh(fx.repo, "commit", "-qm", "feat")
	fx.target = filepath.Join(fx.repo, "lib", "parser.go")
	return fx
}

func (fx *fixture) config(env map[string]string) *config.Config {
	return config.Load(config.Options{Env: env, Home: fx.root, Runner: &testkit.TrapRunner{Log: fx.trap, Who: Name}})
}

func tu(name string, input map[string]any) string {
	b, _ := json.Marshal(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "name": name, "input": input}}}})
	return string(b)
}

func (fx *fixture) transcript(lines ...string) string {
	fx.n++
	p := filepath.Join(fx.root, "t"+strconv.Itoa(fx.n)+".jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		fx.t.Fatal(err)
	}
	return p
}

var (
	reviewer     = tu("Agent", map[string]any{"description": "Reviewer on diff", "prompt": "你是独立代码 reviewer\n- 无条件动作一：…\n- " + mark + "：对本次 diff 新增的每一处 IO…"})
	bareReviewer = tu("Agent", map[string]any{"description": "Reviewer on diff", "prompt": "你是独立代码 reviewer，规范清单在 /tmp/snippet.txt，先 cat 它"})
	other        = tu("Agent", map[string]any{"description": "Explore code", "prompt": "找一下调用方"})
)

func got(h *Hit, want string) string {
	switch {
	case h == nil:
		return "pass"
	case want == "bare" && h.BareReview:
		return "bare"
	case want == "bare":
		return "none"
	}
	return "deny"
}

// 用例表。
func TestDecideEndToEnd(t *testing.T) {
	fx := newFixture(t)
	c := fx.config(testEnv())
	j, ok := newJudge(c)
	if !ok {
		t.Fatal("注入了 HARNESS_REVIEWER_PATTERN 却判成没配")
	}
	edit := tu("Edit", map[string]any{"file_path": fx.target})
	editWt := tu("Edit", map[string]any{"file_path": "/tmp/wt-x/repo/lib/parser.go"})
	push := "git push origin HEAD"
	cases := []struct {
		cmd   string
		lines []string
		want  string
		why   string
	}{
		// @positive-control: 改了 Go、只起过非 review 的 Agent 就 push，必须拦；不拦只可能是门坏了
		{push, []string{edit, other}, "deny", "改了 Go 未 review → 拦"},
		{push, []string{editWt}, "deny", "worktree 路径改的同一文件 → 仍拦"},
		{push, []string{edit, reviewer}, "pass", "编辑后起过 reviewer → 放行"},
		{push, []string{edit, reviewer, edit}, "pass", "review 后按结论再改 → 放行（不逼重起）"},
		{push, []string{reviewer, edit}, "deny", "review 在编辑之前 → 拦"},
		{push, []string{edit, bareReviewer}, "bare", "起了 reviewer 但没贴清单原文 → 拦（单独说明）"},
		{push, []string{edit, bareReviewer, reviewer}, "pass", "后来补起贴了清单的 reviewer → 放行"},
		{push, []string{edit, tu("Skill", map[string]any{"skill": "code-review"})}, "bare", "code-review skill 带不进清单 → 拦"},
		{push, []string{edit, tu("Workflow", map[string]any{"script": "agent(`review\n- " + mark + "：…`)"})}, "pass", "Workflow 脚本贴了清单 → 放行"},
		{push, []string{tu("Edit", map[string]any{"file_path": filepath.Join(fx.repo, "lib", "parser_test.go")})}, "pass", "只改测试 → 放行"},
		{push, nil, "pass", "本会话没改过 → 放行"},
		{"REVIEW_AGENT_GUARD_SKIP=回滚 git push", []string{edit}, "pass", "带跳过理由 → 放行"},
		{`grep "git push" x`, []string{edit}, "pass", "引号里的 git push 不算"},
		{"git push origin --delete old", []string{edit}, "pass", "删远端分支 → 放行"},
		{"cd " + fx.repo + " && git push", []string{edit}, "deny", "cd 进仓后 push → 拦"},
		// 补充边界
		{"git -C " + fx.repo + " push", []string{edit}, "deny", "git -C <仓> push → 拦"},
		{"git push origin :old", []string{edit}, "pass", "冒号删分支 → 放行"},
		{"git status", []string{edit}, "pass", "不是 push → 放行"},
	}
	for _, tc := range cases {
		h := decide(context.Background(), c, j, tc.cmd, fx.repo, fx.transcript(tc.lines...))
		if g := got(h, tc.want); g != tc.want {
			t.Errorf("%s | 期望 %s 实得 %s", tc.why, tc.want, g)
		}
	}
	if h := decide(context.Background(), c, j, push, fx.repo, filepath.Join(fx.root, "missing.jsonl")); h != nil {
		t.Errorf("transcript 读不到 → 放行，得 %+v", h)
	}
	// 合 master 带进来的提交不算：已推过的提交放行
	fx.sh(fx.repo, "push", "-q", "origin", "HEAD:main")
	fx.sh(fx.repo, "fetch", "-q", "origin")
	fx.sh(fx.repo, "branch", "-q", "--set-upstream-to=origin/main")
	if h := decide(context.Background(), c, j, push, fx.repo, fx.transcript(edit)); h != nil {
		t.Errorf("已推过的提交 → 应放行，得 %+v", h)
	}
	if e := fx.trap.Entries(); len(e) != 0 {
		t.Errorf("钩子不该发起任何网络类子命令，得 %v", e)
	}
}

// 无上游的新分支：以 <remote>/<默认分支> 的 merge-base 为界。
func TestNoUpstreamUsesMergeBase(t *testing.T) {
	fx := newFixture(t)
	fx.sh(fx.repo, "fetch", "-q", "origin")
	fx.sh(fx.repo, "checkout", "-q", "-b", "feat/x")
	c := fx.config(testEnv())
	j, _ := newJudge(c)
	edit := tu("Edit", map[string]any{"file_path": fx.target})
	if h := decide(context.Background(), c, j, "git push -u origin feat/x", fx.repo, fx.transcript(edit)); h == nil || len(h.Files) != 1 {
		t.Errorf("无上游时以默认分支为界，应拦并列出 parser.go，得 %+v", h)
	}
}

func asUse(line string) ToolUse {
	var d struct {
		Message struct {
			Content []struct {
				Name  string         `json:"name"`
				Input map[string]any `json:"input"`
			} `json:"content"`
		} `json:"message"`
	}
	_ = json.Unmarshal([]byte(line), &d)
	return ToolUse{Name: d.Message.Content[0].Name, Input: d.Message.Content[0].Input}
}

// 没配清单标记（默认）：任意 reviewer 都算数，不会因为一个不存在的标记串永远拦。
func TestReviewKindWithoutMark(t *testing.T) {
	env := testEnv()
	delete(env, "HARNESS_REVIEW_CHECKLIST_MARK")
	j, _ := newJudge(config.Load(config.Options{Env: env, Home: "/x"}))
	cases := []struct {
		name, line, want string
	}{
		{"未配标记：不贴清单的 reviewer 应算数", bareReviewer, kindSnippet},
		{"未配标记：code-review skill 应算数", tu("Skill", map[string]any{"skill": "code-review"}), kindSnippet},
		{"未配标记：非 review 的 Agent 仍不算", other, kindNone},
		{"skill 名带插件前缀也认", tu("Skill", map[string]any{"skill": "superpowers:requesting-code-review"}), kindSnippet},
		{"不在 reviewerTools 里的工具不算", tu("Bash", map[string]any{"description": "review"}), kindNone},
		{"reviewerPattern 大小写不敏感", tu("Task", map[string]any{"description": "REVIEW it"}), kindSnippet},
	}
	for _, tc := range cases {
		if g := j.ReviewKind(asUse(tc.line)); g != tc.want {
			t.Errorf("%s：期望 %q 实得 %q", tc.name, tc.want, g)
		}
	}
	env["HARNESS_REVIEWER_SKILL_PATTERN"] = ""
	j2, _ := newJudge(config.Load(config.Options{Env: env, Home: "/x"}))
	if g := j2.ReviewKind(asUse(tu("Skill", map[string]any{"skill": "code-review"}))); g != kindNone {
		t.Errorf("没配 reviewerSkillPattern → 不认任何 skill，得 %q", g)
	}
}

func TestRepoDir(t *testing.T) {
	cases := []struct{ cmd, cwd, want string }{
		{"git push", "/w", "/w"},
		{"git -C /r push", "/w", "/r"},
		{"cd sub && git push", "/w", "/w/sub"},
		{`cd "/q" && git push`, "/w", "/q"},
		{"git -C ~/code/x push", "/w", "/h/code/x"},
	}
	for _, tc := range cases {
		if g := repoDir("/h", tc.cmd, tc.cwd); g != tc.want {
			t.Errorf("repoDir(%q)：期望 %s 实得 %s", tc.cmd, tc.want, g)
		}
	}
}

func TestRunDeny(t *testing.T) {
	fx := newFixture(t)
	edit := tu("Edit", map[string]any{"file_path": fx.target})
	p := &hookio.Payload{HookEventName: "PreToolUse", ToolName: "Bash", Cwd: fx.repo,
		TranscriptPath: fx.transcript(edit, bareReviewer), ToolInput: map[string]any{"command": "git push"}}
	env := testEnv()
	env["HARNESS_HOOKS_CONFIG"] = filepath.Join(fx.root, "c.json")
	if err := os.WriteFile(env["HARNESS_HOOKS_CONFIG"], []byte(`{"reviewChecklistHint":"cat 清单"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	r := run(context.Background(), p, fx.config(env))
	if r.Kind != hookio.KindDeny || !strings.Contains(r.Message, "缺「"+mark+"」") || !strings.Contains(r.Message, "下一步：① cat 清单；") ||
		!strings.Contains(r.Message, fx.target) {
		t.Fatalf("没贴清单的 reviewer → deny 且单独说明，得 %+v", r)
	}
	for _, drop := range []string{"HARNESS_CMD_GIT", "HARNESS_REVIEWER_PATTERN"} {
		e := testEnv()
		delete(e, drop)
		if r := run(context.Background(), p, fx.config(e)); !r.IsPass() {
			t.Errorf("没配 %s → 本钩子关闭，得 %+v", drop, r)
		}
	}
}

func TestReasonListsAtMostEight(t *testing.T) {
	var files []string
	for i := 0; i < 10; i++ {
		files = append(files, "f"+strconv.Itoa(i)+".go")
	}
	m := reason(&Hit{Files: files}, "", defaultHint)
	if strings.Contains(m, "f8.go") || !strings.Contains(m, "f7.go") || !strings.Contains(m, "一次独立 reviewer 都没起过") {
		t.Errorf("最多列 8 个文件：%s", m)
	}
}
