package memory_rule_placement_nudge

import (
	"context"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 测试自己注入的 memory 目录形态（不是生产默认值）。
const memDir = `\.claude/projects/[^/]+/memory/`

func testConfig(env map[string]string) *config.Config {
	return config.Load(config.Options{Env: env, Home: "/nonexistent-home"})
}

// 判据表，含边界。
func TestVerdict(t *testing.T) {
	j, ok := newJudge(testConfig(map[string]string{"HARNESS_MEMORY_PATH_PATTERN": memDir, "HARNESS_MEMORY_HANDLED_PATTERN": "已提升到|仅留档"}))
	if !ok {
		t.Fatal("注入了 HARNESS_MEMORY_PATH_PATTERN 却判成没配")
	}
	const P = "/Users/x/.claude/projects/-Users-x/memory/feedback_foo.md"
	cases := []struct {
		name, fp, body string
		want           bool
	}{
		// @positive-control: feedback + 无条件措辞必然提醒；不提醒只可能是本门坏了
		{"feedback + 无条件措辞 → 提醒", P, "---\nname: x\nmetadata:\n  type: feedback\n---\n\n**每次**改完都要查五者一致。", true},
		{"feedback 但只是个人偏好（无无条件措辞）→ 不提醒", P, "---\nmetadata:\n  type: feedback\n---\n\n造数据时邮箱写 dev@example.com 比较好认。", false},
		{"已标「已提升到 CLAUDE.md」→ 不提醒", P, "---\nmetadata:\n  type: feedback\n---\n\n**一律**用完整路径。已提升到 常驻规则，此处仅留档。", false},
		{"type: project → 不提醒", P, "---\nmetadata:\n  type: project\n---\n\n**必须**先部署到共享测试环境。", false},
		{"不是 memory 目录 → 不提醒", "/Users/x/code/standards/docs/process/x.md", "---\nmetadata:\n  type: feedback\n---\n**禁止**裸 go test", false},
		{"MEMORY.md 索引 → 不提醒", "/Users/x/.claude/projects/-Users-x/memory/MEMORY.md", "type: feedback\n必须", false},
		// 补充边界
		{"memory 子目录下的文件不算（[^/]+ 只认直接子文件）", "/Users/x/.claude/projects/-Users-x/memory/sub/a.md", "type: feedback\n必须", false},
		{"不是 .md → 不提醒", "/Users/x/.claude/projects/-Users-x/memory/a.txt", "type: feedback\n必须", false},
		{"type: feedback 行尾带其它字 → 不算 feedback", P, "type: feedback-ish\n必须", false},
		{"空路径 → 不提醒", "", "type: feedback\n必须", false},
		{"「从此」也是无条件措辞", P, "type: feedback\n从此按这个来", true},
	}
	for _, tc := range cases {
		if got := j.verdict(tc.fp, tc.body) != ""; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
	noMark, _ := newJudge(testConfig(map[string]string{"HARNESS_MEMORY_PATH_PATTERN": memDir}))
	if noMark.verdict(P, "type: feedback\n**一律**用完整路径。已提升到 常驻规则，此处仅留档。") == "" {
		t.Error("没配 memoryHandledPattern → 不认任何标记，仍应提醒（默认值为空）")
	}
}

func TestRun(t *testing.T) {
	const P = "/Users/x/.claude/projects/-Users-x/memory/feedback_foo.md"
	payload := func(in map[string]any) *hookio.Payload {
		return &hookio.Payload{HookEventName: "PostToolUse", ToolName: "Write", ToolInput: in}
	}
	on := testConfig(map[string]string{"HARNESS_MEMORY_PATH_PATTERN": memDir})
	r := run(context.Background(), payload(map[string]any{"file_path": P, "content": "type: feedback\n一律这样"}), on)
	if r.Kind != hookio.KindBlock || !strings.Contains(r.Message, "「一律」") {
		t.Fatalf("Write 命中应提醒并带上措辞，得 %+v", r)
	}
	r = run(context.Background(), payload(map[string]any{"file_path": P, "new_string": "type: feedback\n禁止"}), on)
	if r.Kind != hookio.KindBlock {
		t.Fatalf("Edit 的 new_string 也要判，得 %+v", r)
	}
	off := testConfig(map[string]string{})
	if r := run(context.Background(), payload(map[string]any{"file_path": P, "content": "type: feedback\n必须"}), off); !r.IsPass() {
		t.Fatalf("没配 memoryPathPattern 应关闭，得 %+v", r)
	}
	bad := testConfig(map[string]string{"HARNESS_MEMORY_PATH_PATTERN": `(?=x)memory/`})
	if r := run(context.Background(), payload(map[string]any{"file_path": P, "content": "type: feedback\n必须"}), bad); !r.IsPass() {
		t.Fatalf("配了 RE2 编译不过的正则 → 按没配处理，得 %+v", r)
	}
	custom := testConfig(map[string]string{"HARNESS_MEMORY_PATH_PATTERN": memDir, "HARNESS_MEMORY_HANDLED_PATTERN": "真源在"})
	if r := run(context.Background(), payload(map[string]any{"file_path": P, "content": "type: feedback\n必须。真源在 x"}), custom); !r.IsPass() {
		t.Fatalf("自定义的已处理标记应生效，得 %+v", r)
	}
}
