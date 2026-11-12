package review_accuracy_weekly

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

func envOf(list []string) map[string]string {
	out := map[string]string{}
	for _, kv := range list {
		if i := strings.Index(kv, "="); i >= 0 {
			out[kv[:i]] = kv[i+1:]
		}
	}
	return out
}

// agent 子进程环境走白名单：只留基础变量与 keepEnv 列出的；GitLab token 列进 keepEnv 也不传。
func TestAgentEnv(t *testing.T) {
	conf := filepath.Join(t.TempDir(), "c.json")
	_ = os.WriteFile(conf, []byte(`{"gitlab":{"url":"https://gitlab.example.com","tokenEnv":"TEAM_GL_TOKEN"},"keepEnv":["AGENT_OAUTH_TOKEN","TEAM_GL_TOKEN","GITLAB_TOKEN"]}`), 0o600)
	c := config.Load(config.Options{Env: map[string]string{"HARNESS_HOOKS_CONFIG": conf}, Home: t.TempDir()})
	e := envOf(AgentEnv(c, []string{"PATH=/bin", "GITLAB_TOKEN=a", "MY_CI_TOKEN=b", "SOME_SECRET=c", "HOME=/h", "db_password=d",
		"TEAM_GL_TOKEN=e", "NOEQ", "OPENAI_API_KEY=k", "SESSION_COOKIE=s", "AWS_ACCESS_KEY_ID=x", "AGENT_OAUTH_TOKEN=o", "LANG=C"}))
	// @positive-control: 白名单之外的变量（*_API_KEY、*_COOKIE、AWS_ACCESS_KEY_ID…）进了 agent 子进程 = 凭证外泄给模型服务
	if e["PATH"] != "/bin" || e["HOME"] != "/h" || e["LANG"] != "C" || e["AGENT_OAUTH_TOKEN"] != "o" || len(e) != 4 {
		t.Errorf("agent 子进程只该有白名单变量，得 %v", e)
	}
	if got := AgentEnv(c, nil); got == nil {
		t.Error("空环境也要返回非 nil（nil = 子进程继承整个父进程环境）")
	}
	plain := config.Load(config.Options{Env: map[string]string{"HARNESS_AGENT_KEEP_ENV": "X_LOGIN"}, Home: t.TempDir()})
	if e := envOf(AgentEnv(plain, []string{"X_LOGIN=1", "Y=2"})); len(e) != 1 || e["X_LOGIN"] != "1" {
		t.Errorf("HARNESS_AGENT_KEEP_ENV 追加白名单：%v", e)
	}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// agentRunner 冒充 agent CLI：记下环境与 prompt；打标签腿按 prompt 写 labels。
type agentRunner struct {
	mu      sync.Mutex
	envs    [][]string
	prompts []string
}

func (a *agentRunner) Run(_ context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if c.Path != "fake-claude" {
		return sysexec.Result{ExitCode: 1}, &sysexec.ExitError{Code: 1}
	}
	prompt := c.Args[len(c.Args)-1]
	a.envs, a.prompts = append(a.envs, c.Env), append(a.prompts, prompt)
	if m := outFileRe.FindStringSubmatch(prompt); m != nil {
		_ = os.WriteFile(m[1], []byte(`{"reviewId":"t1","item":0,"verdict":"采纳","file":null}`+"\n"), 0o600)
	}
	return sysexec.Result{}, nil
}

func sessionDir(t *testing.T) string {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "p"), 0o700)
	line, _ := json.Marshal(map[string]any{"type": "assistant", "timestamp": time.Now().UTC().Format(time.RFC3339),
		"message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "tool_use", "name": "Agent", "id": "t1", "input": map[string]any{"description": "Review x"}}}}})
	_ = os.WriteFile(filepath.Join(root, "p", "s.jsonl"), append(line, '\n'), 0o600)
	return root
}

func call(t *testing.T, env map[string]string, r sysexec.Runner, tr http.RoundTripper, args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: env, Home: t.TempDir(), Runner: r, Transport: tr})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

// 端到端（生产依赖）：--dry-run 真走进程内提取 + agent CLI（假 Runner），验子进程环境剥了 token、不碰 GitLab。
func TestRunDryRunRealDeps(t *testing.T) {
	st := t.TempDir()
	ar := &agentRunner{}
	var hits int
	tr := rt(func(*http.Request) (*http.Response, error) { hits++; return nil, io.EOF })
	env := map[string]string{"HARNESS_STATE_DIR": st, "HARNESS_CMD_GIT": "git", "HARNESS_CMD_CLAUDE": "fake-claude",
		"HARNESS_SESSION_LOG_DIR": sessionDir(t), "GITLAB_TOKEN": "glpat-secret", "HARNESS_HOOKS_CONFIG": testkit.WriteGitLabConf(t, t.TempDir()),
		"HARNESS_DEFAULT_BRANCH": "main", "HARNESS_NOTIFY_CMD": "should-not-run"}
	code, out, _ := call(t, env, ar, tr, "--dry-run", "--days", "x")
	var res Result
	_ = json.Unmarshal([]byte(out), &res)
	leaked := false
	for _, e := range ar.envs {
		leaked = leaked || e == nil || envOf(e)["GITLAB_TOKEN"] != ""
	}
	cases := []check{
		{"dry-run → no-improvement、exit 0", all(code == 0, res.Outcome == "no-improvement")},
		{"打标签腿真被调用（会话提取物交给 agent CLI）", all(len(ar.prompts) == 1, strings.Contains(ar.prompts[0], "打标签腿"))},
		{"agent 子进程不继承 GITLAB_TOKEN", all(!leaked, len(ar.envs) == 1)},
		{"dry-run 不碰 GitLab", hits == 0},
		{"--days 非法值兜成 7", strings.Contains(readFile(filepath.Join(res.Dir, "extract.jsonl")), `"id":"t1"`)},
	}
	report(t, cases)
}

// MR 由编排器经 internal/gitlab 开：只发往 gitlab.url 主机、token 只在请求头。
func TestGitLabCall(t *testing.T) {
	var got []*http.Request
	tr := rt(func(r *http.Request) (*http.Response, error) {
		got = append(got, r)
		return &http.Response{StatusCode: 201, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"iid":9}`))}, nil
	})
	env := map[string]string{"HARNESS_HOOKS_CONFIG": testkit.WriteGitLabConf(t, t.TempDir()), "GITLAB_TOKEN": "glpat-secret"}
	c := config.Load(config.Options{Env: env, Home: t.TempDir(), Transport: tr})
	gl := gitlabCall(context.Background(), c, io.Discard)
	v, err := gl("POST", "projects/team%2Frules/merge_requests", map[string]any{"source_branch": week40})
	none := gitlabCall(context.Background(), config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir(), Transport: tr}), io.Discard)
	_, errNone := none("GET", "projects/x/merge_requests", nil)
	cases := []check{
		{"回包解出来", all(err == nil, v.(map[string]any)["iid"] == 9.0)},
		{"发往 gitlab.url 的 API、token 只在请求头", len(got) == 1 && got[0].URL.Host == "gitlab.example.com" &&
			strings.HasPrefix(got[0].URL.EscapedPath(), "/api/v4/projects/team%2Frules/merge_requests") &&
			got[0].Header.Get("PRIVATE-TOKEN") == "glpat-secret" && !strings.Contains(got[0].URL.String(), "glpat")},
		{"未接入 → error（整周按运行异常）", all(errNone != nil, len(got) == 1)},
	}
	report(t, cases)
}

func TestRunGuards(t *testing.T) {
	c1, _, e1 := call(t, map[string]string{}, nil, nil)
	st := t.TempDir()
	env := map[string]string{"HARNESS_STATE_DIR": st, "HARNESS_CMD_GIT": "git", "HARNESS_CMD_CLAUDE": "fake-claude", "HARNESS_DEFAULT_BRANCH": "main"}
	c2, _, e2 := call(t, env, &agentRunner{}, nil)
	env["HARNESS_NOTIFY_CMD"] = "notify-x"
	shell := &notifyRunner{}
	env["HARNESS_REVIEW_ACCURACY_PROJECT"] = "team/rules"
	env["HARNESS_SESSION_LOG_DIR"] = sessionDir(t)
	c3, _, e3 := call(t, env, shell, nil)
	cases := []check{
		{"必需项没配 → 跳过 exit 0", all(c1 == 0, strings.Contains(e1, "⏭ 未配置 stateDir / git / claude"))},
		{"缺 HARNESS_REVIEW_ACCURACY_PROJECT 且非试跑 → exit 2", all(c2 == 2, strings.Contains(e2, "缺 HARNESS_REVIEW_ACCURACY_PROJECT"))},
		{"GitLab 未接入 → 运行异常 exit 1，并经通知命令报出（正文脱敏走 stdin）", c3 == 1 && strings.Contains(e3, "未配置 gitlab.url") &&
			strings.Contains(string(shell.stdin), "运行异常")},
	}
	report(t, cases)
}

// notifyRunner：agent CLI 正常写 labels；sh -c 记下通知正文。
type notifyRunner struct {
	agentRunner
	stdin []byte
}

func (n *notifyRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Path == "sh" {
		n.stdin = c.Stdin
		return sysexec.Result{}, nil
	}
	return n.agentRunner.Run(ctx, c)
}
