package registry

import (
	"context"
	"fmt"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
)

// PlaceholderHook 是未实现钩子的占位：永远放行（零输出 exit 0）。
// 实现时把整个注册项换成真实现，并把 Status 改成 Implemented。
func PlaceholderHook(name string, kind Kind, events ...string) Hook {
	return Hook{
		Name: name, Events: events, Kind: kind, Status: Placeholder,
		Run: func(context.Context, *hookio.Payload, *config.Config) hookio.Result { return hookio.Pass() },
	}
}

// PlaceholderCheck 是未实现门的占位：退出码 2（「工具自身坏了」——未实现的门不许冒充绿）。
func PlaceholderCheck(name, origin string) Check {
	return Check{
		Name: name, Summary: "未实现（原 " + origin + "）", Status: Placeholder,
		Run: func(e *Env) int {
			fmt.Fprintf(e.Stderr, "🔴 %s 尚未实现到 Go（原实现 %s）——未运行，不是通过\n", name, origin)
			return 2
		},
	}
}

// PlaceholderTool 是未实现工具的占位：退出码 2。
func PlaceholderTool(name, origin string) Tool {
	return Tool{
		Name: name, Summary: "未实现（原 " + origin + "）", Status: Placeholder,
		Describe: map[string]any{"name": name, "status": "未实现", "origin": origin},
		Run: func(e *Env) int {
			fmt.Fprintf(e.Stderr, "🔴 %s 尚未实现到 Go（原实现 %s）——未运行\n", name, origin)
			return 2
		},
	}
}
