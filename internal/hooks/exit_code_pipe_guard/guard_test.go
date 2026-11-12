package exit_code_pipe_guard

import (
	"context"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// 用例表。
func TestVerdict(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
		want bool
	}{
		// @positive-control: 下面三条是该形态的典型写法，必然命中；不命中就只可能是本门整个没接上。
		{"🔴形态① | tail 后读码", `sh gate.sh . 2>&1 | tail -3; echo "EXIT=$?"`, true},
		{"🔴形态② $() 后 echo 再读码", `out=$(sh g.sh); echo "$out"; echo "EXIT=$?"`, true},
		{"🔴形态③ | head 后读码", `node h.js --check 2>&1 | head -5; echo ">>> EXIT=$?"`, true},
		{"🔴管道后赋值给变量", `cmd | grep x; rc=$?`, true},
		{"🔴管道后 [ $? -eq 0 ]", `cmd | wc -l; [ $? -eq 0 ] && echo ok`, true},
		// ── 反例：不许误报 ──
		{"先拿码再处理输出 → 放行", `out=$(sh g.sh . 2>&1); rc=$?; echo "$out" | tail -3`, false},
		{"用 PIPESTATUS → 放行", `cmd | tail -3; rc=${PIPESTATUS[0]}`, false},
		{"set -o pipefail → 放行", `set -o pipefail; cmd | tail -3; echo $?`, false},
		{"只有管道不读码 → 放行", `git log | head -5`, false},
		{"只读码不接管道 → 放行", `sh g.sh .; echo "EXIT=$?"`, false},
		{"|| 不是管道 → 放行", `cmd || echo "failed $?"`, false},
		{"读码在管道之前 → 放行", `cmd; rc=$?; other | tail -1`, false},
		{"多行：管道行与读码行分开 → 放行", "a | tail -1\nb; echo $?", false},
		{"多行：同一行才拦", "a; echo 1\nb | tail -1; echo $?", true},
		// ── heredoc 豁免 ──
		{"🔴heredoc 正文里出现该形态 → 放行", "python3 - <<'PY'\nio.write('cmd | tail -3; echo $?')\nPY", false},
		{"heredoc 里出现 + 起始行本身干净 → 放行", "cat > f <<'EOS'\nout=\\$(x); echo o; echo $?\nEOS", false},
		{"🔴起始行本身真命中 → 照样拦", "cat <<'EOS' | tail -1; echo $?\nhello\nEOS", true},
		{"<<- 带 tab 缩进的结束标签也认", "cat <<-'EOS'\n\tcmd | tail; echo $?\n\tEOS\nreal_cmd", false},
		{"heredoc 之后的命令照样查", "cat > f <<'EOS'\nplain text\nEOS\nb | tail -1; echo $?", true},
	}
	for _, tc := range cases {
		if got := Verdict(tc.cmd) != nil; got != tc.want {
			t.Errorf("%s：期望 %v 实得 %v", tc.name, tc.want, got)
		}
	}
}

func TestShapeAndRun(t *testing.T) {
	if h := Verdict(`out=$(x); echo "$out"; echo $?`); h == nil || h.Shape != "echo-between" {
		t.Fatalf("形态 B 应判 echo-between，得 %+v", h)
	}
	p := &hookio.Payload{HookEventName: "PreToolUse", ToolName: "Bash",
		ToolInput: map[string]any{"command": "cmd | tail -3; echo $?"}}
	r := run(context.Background(), p, nil)
	if r.Kind != hookio.KindDeny || !strings.Contains(r.Message, "PIPESTATUS") {
		t.Fatalf("命中应 deny 且给出改法，得 %+v", r)
	}
	if r := run(context.Background(), &hookio.Payload{}, nil); !r.IsPass() {
		t.Fatalf("空命令应放行，得 %+v", r)
	}
}
