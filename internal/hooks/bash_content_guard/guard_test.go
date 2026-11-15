package bash_content_guard

import (
	"context"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 用例表，并补边界。
func TestFindViolations(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		want bool
	}{
		// @positive-control: --content 双引号值里的反引号必然命中；不命中只可能是本门坏了。
		{"--content 双引号里有反引号 → 拦", "tool doc update --content \"编号 `#12` 已修\"", true},
		{"commit -m 双引号里有 $( → 拦", `git commit -m "fix $(date) bug"`, true},
		{"--body= 连写也认 → 拦", "gh pr create --body=\"see `x`\"", true},
		{"单引号值不插值 → 放行", "git commit -m 'fix `x` bug'", false},
		{"heredoc → 放行", "cat > /tmp/b.md <<'EOF'\n`x` $(y)\nEOF\ngit commit -F /tmp/b.md", false},
		{"整条命令里的 $( 不是内容参数 → 放行", `TOKEN=$(cat f) && curl -H "X: $TOKEN" u`, false},
		{"转义过的反引号 → 放行", "git commit -m \"fix \\`x\\` bug\"", false},
		{"非 git 语境的 -m 不算内容参数 → 放行", "python3 -m \"`x`\"", false},
		{"内容参数里没有元字符 → 放行", `git commit -m "普通提交说明"`, false},
		// ── 补充边界 ──
		{"值开头就是 $( → 拦", `gh issue create --title "$(whoami)"`, true},
		{"未闭合双引号也查到末尾 → 拦", `git tag -m "x $(id)`, true},
		{"转义的 $( → 放行", `git commit -m "cost \$(x)"`, false},
		{"值里转义双引号不提前截断 → 拦", "git commit -m \"a \\\" b `c`\"", true},
		{"flag 后无值 → 放行", `git commit --message`, false},
		{"同名前缀参数不算（--bodyx）→ 放行", "x --bodyx \"`y`\"", false},
		{"空命令 → 放行", ``, false},
	}
	for _, tc := range cases {
		if got := len(FindViolations(tc.cmd)) > 0; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestRun(t *testing.T) {
	p := &hookio.Payload{HookEventName: "PreToolUse", ToolName: "Bash",
		ToolInput: map[string]any{"command": `git commit -m "fix $(date) and ` + "`x`" + `"`}}
	r := run(context.Background(), p, nil)
	if r.Kind != hookio.KindDeny || !strings.Contains(r.Message, "反引号 ` 和 命令替换 $(") || !strings.Contains(r.Message, "heredoc") {
		t.Fatalf("命中应 deny 并列出两种元字符，得 %+v", r)
	}
	for _, p := range []*hookio.Payload{{ToolName: "Bash"}, {ToolName: "Edit", ToolInput: map[string]any{"command": "git commit -m \"`x`\""}}} {
		if r := run(context.Background(), p, nil); !r.IsPass() {
			t.Fatalf("空命令 / 非 Bash 应放行，得 %+v", r)
		}
	}
	long := strings.Repeat("中", 80) + "`"
	if v := FindViolations(`x --text "` + long + `"`); len(v) != 1 || len([]rune(v[0].Sample)) != 60 {
		t.Fatalf("样本应按 rune 截 60，得 %+v", v)
	}
}
