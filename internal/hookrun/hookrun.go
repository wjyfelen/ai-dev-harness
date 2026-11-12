// Package hookrun 把一个注册的钩子跑成 Claude Code 钩子进程：入口闸（默认关闭）→ 读载荷 →
// 事件:matcher 过滤 → stop_hook_active → 判定 → 按协议落输出。
//
// 🔴 fail-open：任何 panic 在这里被接住，生产路径零输出 exit 0（门自己坏了不能挡住正常工作）；
// Outcome.Panic 把接住的值交给调用方——测试据此判「崩了」，cmd/harness 直接丢弃。
package hookrun

import (
	"context"
	"io"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Outcome 是一次钩子进程的结果。
type Outcome struct {
	Exit   int
	Stdout []byte
	Stderr []byte
	Panic  any // 非 nil = 钩子 panic 了（已按 fail-open 处理成零输出 exit 0）
}

const maxPayload = 16 << 20

// Dispatch 跑一次钩子。stdin 只在钩子启用时才读。
func Dispatch(ctx context.Context, h registry.Hook, stdin io.Reader, c *config.Config) (out Outcome) {
	if !c.Enabled(h.Name) {
		return Outcome{}
	}
	defer func() {
		if r := recover(); r != nil {
			out = Outcome{Panic: r}
		}
	}()
	raw, err := io.ReadAll(io.LimitReader(stdin, maxPayload))
	if err != nil {
		return Outcome{}
	}
	p, err := hookio.Parse(raw)
	if err != nil || !Matches(h, p) {
		return Outcome{}
	}
	if h.HonorStopHookActive && p.StopHookActive {
		return Outcome{}
	}
	return render(p, h.Run(ctx, p, c))
}

func render(p *hookio.Payload, r hookio.Result) Outcome {
	switch r.Kind {
	case hookio.KindDeny:
		if p.HookEventName == "PreToolUse" {
			return Outcome{Stdout: hookio.DenyJSON(p.HookEventName, r.Message)}
		}
		return Outcome{Exit: 2, Stderr: []byte(r.Message)} // deny 只在 PreToolUse 有意义，其余事件按 Block
	case hookio.KindBlock:
		return Outcome{Exit: 2, Stderr: []byte(r.Message)}
	case hookio.KindNote:
		return Outcome{Stderr: []byte(r.Message)}
	case hookio.KindSystemMessage:
		return Outcome{Stdout: hookio.SystemMessageJSON(r.Message)}
	default:
		return Outcome{}
	}
}

// Matches 判载荷的 事件 / tool_name 是否落在钩子声明的某个 事件:matcher 上。
// matcher 按 Claude Code 语义做整串正则匹配（"Write|Edit"、"mcp__.*"）；没写 matcher = 该事件全收。
func Matches(h registry.Hook, p *hookio.Payload) bool {
	for _, spec := range h.Events {
		ev, matcher, err := registry.ParseEvent(spec)
		if err != nil || ev != p.HookEventName {
			continue
		}
		if matcher == "" {
			return true
		}
		if re, err := regexp.Compile("^(?:" + matcher + ")$"); err == nil && re.MatchString(p.ToolName) {
			return true
		}
	}
	return false
}
