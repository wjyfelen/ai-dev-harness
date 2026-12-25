package knowledge_backfill_nudge

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/testkit"
)

// 测试自己注入的「调查类命令」形态。
const probeCmd = `(?:^|[\n;&|(]\s*)(?:\S*/)?(?:tool-a|tool-b|tool-c)\b`

func load(env map[string]string) *config.Config {
	return config.Load(config.Options{Env: env, Home: "/nonexistent-home"})
}

// 判据表，含边界。
func TestClassify(t *testing.T) {
	const dk = "/tmp/r/knowledge-selftest"
	j := newJudge(load(map[string]string{"HARNESS_PROBE_COMMAND_PATTERN": probeCmd, "HARNESS_PROBE_MCP_PATTERN": `(?i)^mcp__example__query_`}), filepath.Base(dk))
	cases := []struct {
		tool            string
		in              map[string]any
		wantProbe, want bool
		why             string
	}{
		// @positive-control: 读知识仓里的文件必然命中；仓名前缀相同的别的目录必然不命中。
		{"Read", map[string]any{"file_path": dk + "/topics/glossary.md"}, false, true, "读知识仓里的篇 → 命中知识库"},
		{"Bash", map[string]any{"command": "cat " + dk + "/index.md"}, false, true, "bash cat 知识仓文件 → 命中"},
		{"Read", map[string]any{"file_path": dk + "-old/x.md"}, false, false, "[边界] 仓名前缀相同的别的目录不算"},
		{"Read", map[string]any{"file_path": "/tmp/r/other/topics/x.md"}, false, false, "别的仓不算命中"},
		{"Bash", map[string]any{"command": "tools/tool-a --describe"}, true, false, "查库 → 调查类"},
		{"Bash", map[string]any{"command": "git log --oneline -3"}, false, false, "普通命令两个都不算"},
		// 补充边界
		{"mcp__example__query_logs", map[string]any{"q": "x"}, true, false, "MCP 日志工具 → 调查类"},
		{"mcp__example__read_doc", map[string]any{"q": "x"}, false, false, "非调查类 MCP 不算"},
		{"Grep", map[string]any{"pattern": "x", "path": dk + "/topics"}, false, true, "Grep 的 path 落在知识仓 → 命中"},
		{"Bash", map[string]any{"command": `echo "tools/tool-a"`}, false, false, "引号里提到查库命令不算调查"},
	}
	for _, tc := range cases {
		p, h := j.classify(tc.tool, tc.in)
		if p != tc.wantProbe || h != tc.want {
			t.Errorf("%s：期望 probe=%v hit=%v 实得 probe=%v hit=%v", tc.why, tc.wantProbe, tc.want, p, h)
		}
	}
	none := newJudge(load(map[string]string{}), "k")
	if p, _ := none.classify("mcp__example__query_logs", map[string]any{"command": "tool-a"}); p {
		t.Error("没配 probe 形态 → 永不算调查类")
	}
}

type fixture struct {
	root, dk, tp string
	env          map[string]string
}

func newFixture(t *testing.T) fixture {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fx := fixture{root: root, dk: filepath.Join(root, "kb"), tp: filepath.Join(root, "t.jsonl")}
	if err := os.MkdirAll(filepath.Join(fx.dk, "topics"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fx.dk, "topics", "a.md"), "# a\n")
	fx.git(t, "init", "-q")
	fx.git(t, "add", "-A")
	fx.git(t, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "init")
	fx.env = map[string]string{"HARNESS_KNOWLEDGE_REPO": fx.dk, "HARNESS_STATE_DIR": filepath.Join(root, "st"),
		"HARNESS_CMD_GIT": "git", "HARNESS_PROBE_COMMAND_PATTERN": probeCmd}
	return fx
}

func (fx fixture) git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", fx.dk}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (fx fixture) config(env map[string]string) *config.Config {
	return config.Load(config.Options{Env: env, Home: fx.root, Runner: &testkit.TrapRunner{Log: &testkit.NetLog{}, Who: Name}})
}

func probe(sid string) *hookio.Payload {
	return &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Bash", SessionID: sid,
		ToolInput: map[string]any{"command": "tools/tool-b --x"}}
}

func stop(sid string) *hookio.Payload {
	return &hookio.Payload{HookEventName: "Stop", SessionID: sid}
}

func feed(c *config.Config, sid string, n int) {
	for i := 0; i < n; i++ {
		run(context.Background(), probe(sid), c)
	}
}

// 端到端：真 git 知识仓，PostToolUse 记账 → Stop 判定 → metrics 落盘。
func TestRunEndToEnd(t *testing.T) {
	fx := newFixture(t)
	c := fx.config(fx.env)
	ctx := context.Background()

	feed(c, "s1", 2)
	if r := run(ctx, stop("s1"), c); !r.IsPass() {
		t.Fatalf("调查不足 %d 次不吵，得 %+v", minProbes, r)
	}
	feed(c, "s1", 1)
	r := run(ctx, stop("s1"), c)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "本轮跑了 3 次调查类查询") ||
		!strings.Contains(r.Message, "一次都没命中知识库") || !strings.Contains(r.Message, "知识仓（kb）") ||
		!strings.Contains(r.Message, "提交前复查 Open MR") || !strings.Contains(r.Message, "禁止直写主干") ||
		!strings.Contains(r.Message, "代码合入后按最新主干校准") {
		t.Fatalf("≥3 次调查、知识仓没动 → 应提醒，得 %+v", r)
	}
	if r := run(ctx, stop("s1"), c); !r.IsPass() {
		t.Fatalf("一个会话最多吵一次，得 %+v", r)
	}
	b, _ := os.ReadFile(filepath.Join(fx.root, "st", "knowledge-nudge", "metrics.jsonl"))
	if got := strings.Count(string(b), "\n"); got != 3 || !strings.Contains(string(b), `{"sid":"s1","probes":3,"hits":0,"hit":false}`) {
		t.Errorf("每次 Stop 都落一行度量（只计数），得 %q", b)
	}
	checkHitAndAlreadyWriting(t, fx, c)
}

func checkHitAndAlreadyWriting(t *testing.T, fx fixture, c *config.Config) {
	ctx := context.Background()
	// 命中过知识库：提醒里不带「一次都没命中」
	feed(c, "s2", 3)
	run(ctx, &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Read", SessionID: "s2",
		ToolInput: map[string]any{"file_path": filepath.Join(fx.dk, "topics", "a.md")}}, c)
	if r := run(ctx, stop("s2"), c); r.Kind != hookio.KindBlock || strings.Contains(r.Message, "一次都没命中") {
		t.Fatalf("命中过知识库仍提醒但不带「没命中」，得 %+v", r)
	}

	// 工作区脏 → 已经在写了
	feed(c, "s3", 3)
	writeFile(t, filepath.Join(fx.dk, "topics", "b.md"), "draft\n")
	if r := run(ctx, stop("s3"), c); !r.IsPass() {
		t.Fatalf("知识仓工作区脏 → 放行，得 %+v", r)
	}
	// 会话开始后有新 commit（任意本地分支）→ 已经落过笔
	fx.git(t, "checkout", "-q", "-b", "kb/draft")
	fx.git(t, "add", "-A")
	cmd := exec.Command("git", "-C", fx.dk, "-c", "user.email=t@example.com", "-c", "user.name=t", "commit", "-qm", "draft")
	cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2099-01-01T00:00:00Z", "GIT_AUTHOR_DATE=2099-01-01T00:00:00Z")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if r := run(ctx, stop("s3"), c); !r.IsPass() {
		t.Fatalf("会话开始后有新 commit → 放行，得 %+v", r)
	}
}

func TestDisabledWithoutDeps(t *testing.T) {
	fx := newFixture(t)
	cases := []struct {
		name string
		edit func(map[string]string)
	}{
		{"没配 knowledgeRepo", func(e map[string]string) { delete(e, "HARNESS_KNOWLEDGE_REPO") }},
		{"没配 stateDir", func(e map[string]string) { delete(e, "HARNESS_STATE_DIR") }},
		{"没配 git", func(e map[string]string) { delete(e, "HARNESS_CMD_GIT") }},
		{"知识仓不存在", func(e map[string]string) { e["HARNESS_KNOWLEDGE_REPO"] = fx.dk + "-missing" }},
	}
	for i, tc := range cases {
		e := map[string]string{}
		for k, v := range fx.env {
			e[k] = v
		}
		tc.edit(e)
		c := fx.config(e)
		sid := "d" + string(rune('a'+i))
		feed(c, sid, 3)
		if r := run(context.Background(), stop(sid), c); !r.IsPass() {
			t.Errorf("%s → 应静默，得 %+v", tc.name, r)
		}
	}
}

func writeFile(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}
