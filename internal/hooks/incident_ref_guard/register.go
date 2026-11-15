// Package incident_ref_guard 是「拿『现在的代码』解释『过去的故障』」的机械判据。
//
// 事件：PostToolUse，matcher Bash。**只提醒，不拦**（拦错的代价大于漏提醒）。
//
// 判据：本会话里**先**发生过日志查询，**后**出现 `git show <remote>/<主干>:`，
// 而**全程没取过事发版本**（日志里的版本字段 / 发布 tag，形态由 versionPattern 配）→ 提醒。
//
// 三个降噪约束：一个会话最多吵一次；只在「日志查询在前」时才吵；命令里出现过版本字段名 /
// 事发版本 tag 形态就当已经取过版本，永不吵。
//
// 可配置：logCommandPattern / HARNESS_LOG_COMMAND_PATTERN（🔴 没配 = 永不命中，本钩子不生效）；
// versionPattern / HARNESS_VERSION_PATTERN（默认认 `xxx_version=` / `version:` 与 `vX.Y.Z`，大小写不敏感）。
// 状态目录 stateDir/incident-ref；没配 stateDir → 放行。一律 fail-open。
package incident_ref_guard

import (
	"context"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "incident-ref-guard"

// stateName 是状态子目录名。
const stateName = "incident-ref"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash"}, Kind: registry.Nudge, Status: registry.Implemented,
		Run: run,
	})
}

var defaultVersion = regexp.MustCompile(`(?i)\b\w*version\s*[:=]|\bv\d+\.\d+\.\d+\b`)

// State 是会话状态（字段名固定，落盘格式）。
type State struct {
	SawLog     bool `json:"sawLog,omitempty"`
	GotVersion bool `json:"gotVersion,omitempty"`
	Warned     bool `json:"warned,omitempty"`
}

// judge 是从配置装配出的三条正则；log 为 nil = 永不命中。
type judge struct {
	log, master, version *regexp.Regexp
}

func newJudge(c *config.Config) judge {
	return judge{
		log:     c.Regex("logCommandPattern", nil, "HARNESS_LOG_COMMAND_PATTERN", ""),
		master:  c.MainRefShowRe(),
		version: c.Regex("versionPattern", defaultVersion, "HARNESS_VERSION_PATTERN", "i"),
	}
}

// decide 吃一条命令，返回新状态与这条要不要提醒。
func (j judge) decide(s State, cmd string) (State, bool) {
	if j.version.MatchString(cmd) {
		s.GotVersion = true
	}
	if j.log != nil && j.log.MatchString(cmd) {
		s.SawLog = true
	}
	warn := s.SawLog && !s.GotVersion && j.master.MatchString(cmd) && !s.Warned
	if warn {
		s.Warned = true
	}
	return s, warn
}

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	cmd := p.Command()
	if cmd == "" {
		return hookio.Pass()
	}
	path := hookio.SessionFile(dir, sessionID(p.SessionID))
	var prev State
	hookio.LoadJSON(path, &prev)
	st, warn := newJudge(c).decide(prev, cmd)
	_ = hookio.SaveJSON(path, st) // 写不成也不影响本次判定
	if !warn {
		return hookio.Pass()
	}
	return hookio.Block(message(c.GitRemote()))
}

// sessionID：空 id 记作 nosid。
func sessionID(id string) string {
	if id == "" {
		return "nosid"
	}
	return id
}

func message(remote string) string {
	return "⚠️ 判据提醒（不是错误，命令已正常执行）\n\n" +
		"🔴 这一轮先查了日志、现在拿 `" + remote + "/<主干>` 当代码依据，" +
		"而全程没取过事发版本。\n" +
		"  panic 栈给的是**行号**，行号只在**事发时跑的那个版本**里有意义；" +
		"中间有过发布，就会拿改后的代码解释改前的故障。\n" +
		"  正确顺序：先从日志取事发版本（日志里的版本字段 / 发布 tag），" +
		"再 `git show <该版本对应的 tag 或 commit>:<file>`。\n" +
		"  （判据出处：rules/always-on.md §1「代码证据以哪个 ref 为准」）\n"
}
