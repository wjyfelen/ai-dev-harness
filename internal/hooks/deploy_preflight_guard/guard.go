// Package deploy_preflight_guard 是「部署前不查目标环境原本跑什么」的机械判据。
//
// 事件：PreToolUse:Bash。命中即 **deny 一次**（再跑一次同样的命令就放行）。
//
// 为什么是 deny 而不是提醒：共享测试环境上可能正跑着别人的版本，覆盖出去就收不回来，
// 且对方不一定能立刻发现。部署那一刻手边打开的是部署命令而不是发布规范，所以放在动作发生处。
//
// 判据：本会话里**没查过目标共享测试环境的现状**就执行部署命令 → deny，并提示先查现状。
// 「部署命令」与「查过现状」的命令形态由使用者配置（deployCommandPattern / deployPreflightPattern）。
// 🔴 默认不配 = 整个钩子不生效：部署工具因团队而异，仓里不带，猜一个默认形态只会误拦。
// 🔴 deny 只发生一次：判据是「有没有想过这件事」，不是「必须按我给的顺序做」。
package deploy_preflight_guard

import (
	"context"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "deploy-preflight-guard"

// stateName 是状态子目录名。
const stateName = "deploy-preflight"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

// State 是一个会话的记账。
type State struct {
	Checked bool `json:"checked,omitempty"`
	Denied  bool `json:"denied,omitempty"`
}

// Patterns 是两类命令形态；nil = 没配（永不命中）。
type Patterns struct {
	Deploy    *regexp.Regexp
	Preflight *regexp.Regexp
}

func matches(re *regexp.Regexp, s string) bool { return re != nil && re.MatchString(s) }

// Decide 按上一状态与本条命令给出新状态与是否 deny。
func Decide(pt Patterns, s State, cmd string) (State, bool) {
	if matches(pt.Preflight, cmd) {
		s.Checked = true
	}
	if !matches(pt.Deploy, cmd) || s.Checked || s.Denied {
		return s, false
	}
	s.Denied = true
	return s, true
}

// Reason 是 deny 文案。
const Reason = "🔴 这一轮还没查过目标环境现状就要部署。\n" +
	"那个共享测试环境上可能正跑着别人的服务版本——覆盖出去就收不回来，对方也不一定能立刻发现。\n" +
	"先跑一条查现状的命令（形态见配置 deployPreflightPattern）。\n" +
	"确实已经在别处确认过环境（比如刚看完运维平台页面），**原样再跑一次这条部署命令即放行**。"

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	pt := Patterns{
		Deploy:    c.Regex("deployCommandPattern", nil, "HARNESS_DEPLOY_COMMAND_PATTERN", ""),
		Preflight: c.Regex("deployPreflightPattern", nil, "HARNESS_DEPLOY_PREFLIGHT_PATTERN", ""),
	}
	cmd := p.Command()
	if cmd == "" || (pt.Deploy == nil && pt.Preflight == nil) {
		return hookio.Pass()
	}
	path := hookio.SessionFile(dir, p.SessionID)
	var prev State
	hookio.LoadJSON(path, &prev)
	st, deny := Decide(pt, prev, cmd)
	_ = hookio.SaveJSON(path, st) // 写不成不影响本次判定
	if !deny {
		return hookio.Pass()
	}
	return hookio.Deny(Reason)
}
