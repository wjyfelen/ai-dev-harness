package devflow_metrics

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/sysexec"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 输出是现状快照；这里只测判定部分：夹具是合成的，断言不随仓库现状漂移。

func jl(rows ...map[string]any) string {
	var b strings.Builder
	for _, r := range rows {
		x, _ := json.Marshal(r)
		b.Write(append(x, '\n'))
	}
	return b.String()
}

func TestCollectHooks(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "p"), 0o700)
	now := time.Date(2020, 9, 28, 0, 0, 0, 0, time.UTC)
	in, old := now.Add(-time.Hour).Format(time.RFC3339), now.Add(-60*24*time.Hour).Format(time.RFC3339)
	fire := func(uuid, cmd, ts, sid string) map[string]any {
		return map[string]any{"uuid": uuid, "timestamp": ts, "sessionId": sid, "type": "attachment",
			"attachment": map[string]any{"hookEvent": "PreToolUse", "command": cmd}}
	}
	deny := func(uuid, msg, ts string) map[string]any {
		return map[string]any{"uuid": uuid, "timestamp": ts, "toolDenialKind": "hook", "message": map[string]any{"content": msg}}
	}
	body := jl(
		fire("u1", `"/bin/harness" hook go-lint-guard`, in, "s1"),
		fire("u1", `"/bin/harness" hook go-lint-guard`, in, "s1"), // 同 uuid 去重
		fire("u2", `"/bin/harness" hook pii-log-guard`, in, "s2"),
		fire("u3", `"/bin/harness" hook go-lint-guard`, old, "s3"),                                                    // 窗口外：只进累计
		map[string]any{"uuid": "u4", "type": "attachment", "attachment": map[string]any{"hookEvent": "SessionStart"}}, // 无 command
		deny("u5", "hook error: [\"/opt/harness\" hook git-branch-guard]: 不许", in),
		deny("u6", "hook error: [\"/bin/harness\" hook mr-sha-guard]: 不许", in),
		deny("u7", "按判据拦下", in),                     // 认不出来源 → 未识别来源
		deny("u8", "Permission denied by user", in), // 不像钩子 → 不算
	) + "not json with \"hookEvent\"\n"
	_ = os.WriteFile(filepath.Join(root, "p", "s.jsonl"), []byte(body), 0o600)
	_ = os.WriteFile(filepath.Join(root, "notadir.jsonl"), []byte(body), 0o600)
	st := CollectHooks(root, now.Add(-30*24*time.Hour).UnixMilli(), 30)
	fb := filepath.Join(t.TempDir(), "feedback.jsonl")
	_ = os.WriteFile(fb, []byte(jl(map[string]any{"ts": in, "verdict": "false-positive"}, map[string]any{"ts": in, "verdict": "correct"},
		map[string]any{"ts": old, "verdict": "false-positive"})), 0o600)
	marked := st.AddFeedback(fb, now.Add(-30*24*time.Hour).UnixMilli())
	get := func(n string) HookRow { v, _ := st.ByHook.Get(n); r, _ := v.(HookRow); return r }
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 一条 `harness hook go-lint-guard` 的 attachment 必然记为跑过一次；记不上就只可能是解析坏了
		{"钩子跑过（同 uuid 去重）", get("go-lint-guard").Fired == 1},
		{"另一个钩子也认", get("pii-log-guard").Fired == 1},
		{"deny 按 harness hook <名> 认领 + 未识别来源", all(get("git-branch-guard").Denied == 1, get("mr-sha-guard").Denied == 1, get("未识别来源").Denied == 1)},
		{"累计含窗口外，窗口内不含", all(st.EventsAllTime == 6, st.EventsInWindow == 5, st.DeniesInWindow == 3)},
		{"只扫 <项目>/*.jsonl", st.SessionsScanned == 1},
		{"误报率下限 = 1/5", all(marked, st.FalsePositiveMarked == 1, st.VerdictMarked == 2, *st.FalsePositiveRateLowerBound == 20)},
		{"按事件数降序", anyOf(st.ByHook.Keys[0] == "go-lint-guard", get(st.ByHook.Keys[0]).Fired+get(st.ByHook.Keys[0]).Denied >= 1)},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s：%+v", tc.name, st.rows)
		}
	}
	empty := CollectHooks(root, 0, 30)
	if empty.AddFeedback(filepath.Join(t.TempDir(), "none"), 0) || empty.FalsePositiveRateLowerBound == nil {
		t.Error("没有回执 → false；有事件时比例为 0 而不是 null")
	}
}

func TestLedgerAndCarrier(t *testing.T) {
	text := strings.Join([]string{
		"| 编号 | 形状 | 判据 | 主要载体 |", "|---|---|---|---|",
		"| S1 | a | x | 钩子 `go-lint-guard` |",
		"| S2 | b | x | review 清单 |",
		"| S3 | c | x | 每轮注入（做不成门） |",
		"| S4 | d | x | 文档；钩子候选 |",
		"| S5 | e | x | |",
		"| S6 | f | x | 自检 self-test 阳性对照 |",
	}, "\n")
	l := ParseLedger(text)
	cases := []struct {
		name string
		ok   bool
	}{
		{"机械门", ClassifyCarrier("CI 门 `secret-scan`") == "机械门"},
		{"「钩子候选」不算机械门", ClassifyCarrier("钩子候选 `x`") == "其它"},
		{"未标", ClassifyCarrier("  ") == "未标"},
		{"形状数", all(l != nil, l.Patterns == 6)},
		{"载体分布保序", all(l != nil, strings.Join(l.ByExposure.Keys, ",") == "机械门,review清单,每轮注入,文档,未标")},
		{"做不成门 / 候选 / 未机械化", all(l != nil, l.CannotGate == 1, l.Candidates == 1, l.NotMechanized == 3)},
		{"没有主表 → nil", ParseLedger("# 空") == nil},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s：%+v", tc.name, l)
		}
	}
}

func TestReviewMarks(t *testing.T) {
	r := &ReviewMarks{}
	for _, d := range []string{"x Review-Found: 3", "review-found: 1\nEscaped: 1", "Review-Found: 0", "Review-Found: 2", "无标记"} {
		r.AddMR(d)
	}
	r.Finish()
	low := &ReviewMarks{}
	low.AddMR("Review-Found: 1")
	low.AddMR("x")
	low.Finish()
	if r.MRs != 5 || r.WithMark != 4 || r.Total != 6 || r.Escaped != 1 || r.Coverage != 80 || r.Rate == nil || *r.Rate != 14.3 {
		t.Errorf("标记统计不对：%+v", r)
	}
	if low.Rate != nil {
		t.Error("覆盖率 < 80% 不算逃逸率")
	}
}

type rt func(*http.Request) (*http.Response, error)

func (f rt) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type sinkRunner struct {
	sysexec.OS
	stdin []byte
	code  int
}

func (s *sinkRunner) Run(ctx context.Context, c sysexec.Cmd) (sysexec.Result, error) {
	if c.Path == "sh" {
		s.stdin = c.Stdin
		if s.code != 0 {
			return sysexec.Result{ExitCode: s.code, Stderr: []byte("boom")}, &sysexec.ExitError{Code: s.code}
		}
		return sysexec.Result{}, nil
	}
	return s.OS.Run(ctx, c)
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestCountUnits(t *testing.T) {
	files := []string{"internal/hooks/a_guard/register.go", "internal/hooks/a_guard/guard.go", "internal/hooks/a_guard/guard_test.go",
		"internal/hooks/b_nudge/register.go", "internal/hooks/all/all.go", "internal/tools/t1/register.go", "internal/tools/all/all.go",
		"hooks/old.js", "tools/x.sh", "README.md"}
	// @positive-control: 两个钩子包必然数出 2；数成 0 就是度量失明。internal/ 之外的同名目录不算
	if got := CountUnits(files, "hooks"); got != 2 {
		t.Errorf("hooks：期望 2，实得 %d", got)
	}
	if got := CountUnits(files, "tools"); got != 1 { // 只有 t1；汇总包 all 不算
		t.Errorf("tools：期望 1，实得 %d", got)
	}
}

// 端到端：真 git 仓 + 假 GitLab 传输层 + 假指标落地命令。
func TestEndToEnd(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	git(t, repo, "config", "user.email", "t@t")
	git(t, repo, "config", "user.name", "t")
	for p, body := range map[string]string{"rules/a.md": "1\n2", "docs/process/failure-mode-patterns.md": "| S1 | a | x | 文档 |",
		"skills/s/SKILL.md": "x", "skills/README.md": "x", "internal/hooks/a_guard/register.go": "x", "internal/tools/b/register.go": "x", "README.md": "x"} {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(repo, p)), 0o700)
		_ = os.WriteFile(filepath.Join(repo, p), []byte(body), 0o600)
	}
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-qm", "v1")
	var urls []string
	tr := rt(func(r *http.Request) (*http.Response, error) {
		urls = append(urls, r.URL.String())
		body := `[{"description":"Review-Found: 2"},{"description":"Review-Found: 1 Escaped: 1"}]`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}, nil
	})
	st := t.TempDir()
	runner := &sinkRunner{}
	env := map[string]string{"HARNESS_HOME": repo, "HARNESS_CMD_GIT": "git", "PATH": os.Getenv("PATH"), "HARNESS_STATE_DIR": st,
		"HARNESS_HOOKS_CONFIG": testkit.WriteGitLabConf(t, t.TempDir()), "GITLAB_TOKEN": "t0k", "HARNESS_METRICS_GITLAB_PROJECTS": "team/a", "HARNESS_METRICS_SINK_CMD": "cat > /dev/null"}
	now := time.Date(2020, 9, 28, 0, 0, 0, 0, time.UTC)
	call := func(env map[string]string, args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		c := config.Load(config.Options{Env: env, Home: t.TempDir(), Runner: runner, Transport: tr, Now: func() time.Time { return now }})
		code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
		return code, out.String(), errb.String()
	}
	c1, o1, _ := call(env)
	report, _ := os.ReadFile(filepath.Join(st, Name, "metrics-2020-09-28.md"))
	c2, o2, _ := call(env, "--json")
	runner.code = 3
	c3, o3, _ := call(env)
	c4, o4, e4 := call(map[string]string{"HARNESS_HOME": repo}, "--json")
	cases := []struct {
		name string
		ok   bool
	}{
		{"人读报告 + 落盘 + 交给落地命令", all(c1 == 0, strings.Contains(o1, "## ④ 成本（分母）"), len(report) > 0, strings.Contains(o1, "已交给指标落地命令"))},
		{"规则总量口径", strings.Contains(o1, "规范 2 份（rules+docs；仓内 md 共 5 份）/ 3 行；钩子 1 个；工具 1 个；skill 1 个。口径 `HEAD`")},
		{"review 标记来自 GitLab，token 只在请求头", strings.Contains(o1, "合计 review 抓出 **3** 个问题") && len(urls) > 0 &&
			strings.Contains(urls[0], "/projects/team%2Fa/merge_requests?state=merged") && !strings.Contains(urls[0], "t0k")},
		{"落地命令收到一行 JSON", strings.HasPrefix(string(runner.stdin), `{"date":"2020-09-28","hook_events":0`)},
		{"--json", all(c2 == 0, strings.Contains(o2, `"ledger": {`), strings.Contains(o2, `"noData": [`))},
		{"落地命令失败 → exit 2", all(c3 == 2, strings.Contains(o3, "指标落地命令失败（退出码 3）"))},
		{"什么都没配 → 全标无数据、exit 0", all(c4 == 0, strings.Contains(o4, "未配置 git"), strings.Contains(o4, "未配置会话记录目录"), !strings.Contains(e4, "报告不落盘"))},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s\n%s\n%s", tc.name, o1, o4)
		}
	}
}
