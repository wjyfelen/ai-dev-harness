// Package consistency_grep_guard：「五者一致只查了在视野里的那两个」的机械判据。
//
// 事件：PreToolUse，matcher Bash，只在 `git commit` 时动作。命中则 deny 一次。
//
// 为什么触发点是 commit：「每次改完就查一致」不是可观测事件，那个触发点等于没有。
// `git commit` 是唯一必然触发的边界——**一个在提交时必然触发的检查，胜过一个从不触发的检查**。
//
// 为什么需要它（失败方向是系统性的）：代码与注释同文件，改的时候就看见；单测 / 文档 / 知识库在别的文件，
// 要主动去开——所以漏的总是后三者。而"跑测试"**看不见过期注释和作废的测试意图**（它们全绿）。
//
// 做法：从本次 diff 的 `-` 行抽两类关键词，反向 grep：
//
//	结论词 → 扫当前仓 + 配置 consistencyExtraRepos 列的附加仓（规范仓 / 知识仓等，扫它们的远端默认分支）
//	裸字面量 → 只扫当前仓（含测试）；跨仓扫裸数字全是噪声
//
// 命中就列出来要求逐条读。**只报本次没改到的文件**（改到的那些正在处理）。
// fail-open：任何错误放行。
package consistency_grep_guard

import "github.com/wjyfelen/ai-dev-harness/internal/registry"

// Name 是钩子名。
const Name = "consistency-grep-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented, Run: run,
	})
}
