// Package git_branch_guard：「共用仓库的分支/提交不安全」的机械判据。
//
// 两个事件，共用一份 session 级状态：
//
//	PostToolUse(Write|Edit)      → 记下「这个仓，我这轮是在哪个分支上改的」（只记第一次）
//	PreToolUse(Bash, git commit) → 拿当前分支和记录比；不一致就 deny
//
// 为什么需要它：多会话共用同一批本地仓，另一个会话会把分支切走：
//   - 未提交的新文件可能被另一会话 reset 冲掉
//   - 改完、测过之后分支被切走，git commit 落在错误的分支上，随后 push 打印
//     Everything up-to-date（推的是那个 ref 而 HEAD 在别处）——「已推送」被误报成完成
//
// 顺带查未提交（同一失效模式的另一形态）：commit 时列出该仓未跟踪的新文件，
// 免得只提了一部分、剩下的等着被下一个会话冲掉。
//
// 一律 fail-open：拿不到仓、拿不到分支、状态文件坏了 → 放行，绝不挡正常工作。
//
// 可配置：sharedRepos —— 多 agent 并发写的仓（本地目录名），在它们的主工作区直接 commit 会被拦一次（默认空）。
package git_branch_guard

import "github.com/wjyfelen/ai-dev-harness/internal/registry"

// Name 是钩子名。
const Name = "git-branch-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash", "PostToolUse:Write|Edit"},
		Kind: registry.Blocking, Status: registry.Implemented, Run: run,
	})
}
