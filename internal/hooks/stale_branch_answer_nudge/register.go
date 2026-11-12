// Package stale_branch_answer_nudge：「用『在途的代码』答『线上的现状』」的机械判据。
//
// 事件：PostToolUse:Read|Grep|Bash（记账）+ Stop（判定）。**只提醒，不拦**，一个会话最多吵一次。
// 两个事件都在注册项里声明，Stop 侧逻辑由端到端测试钉住。
//
// 判据：本轮读过**业务仓工作区**里的代码文件（Read/Grep/Bash cat…），而那个仓的工作副本**停在非主干分支**上，
// 且全程**没有**用过 `git show <remote>/<主干>:` 这种明确 ref 的读法 → Stop 时提醒一句。
//
// 🔴 三个降噪：① 只认业务仓（codeRoot 下、businessRepoPattern 命中、excludeRepoPattern 不命中）；
// codeRoot 默认空 = 本钩子不生效 ② 工作区在主干上就不吵 ③ 一个会话最多一次。
// 一律 fail-open。
package stale_branch_answer_nudge

import "github.com/wjyfelen/ai-dev-harness/internal/registry"

// Name 是钩子名。
const Name = "stale-branch-answer-nudge"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Read|Grep|Bash", "Stop"}, Kind: registry.Blocking,
		Status: registry.Implemented, Run: run,
	})
}
