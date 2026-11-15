// Package rule_reachability_guard：常驻规则 §0.6「落地的每样东西都必须可达」的机械判据。
//
// 事件：PreToolUse，matcher Bash（只认 `git commit`）。命中即 deny 一次，原样重跑放行
// （与 consistency-grep-guard 同一机制，避免死锁）。
//
// 🔴 always-on.md 不整份豁免：「它每轮注入」只证明**看得见**，不证明**拦得住**。往它新增判据时必须
// ① 指名一个机械载体（hooks/ · ci/ · `harness hook|check <名>` · SKILL · self-test），或 ② 显式声明「做不成门 + 理由」。
// 只写「每轮注入」**不算**——用被改文件自身的性质给自己作证，是循环。
//
// 挂 `git commit` 而不是 Write|Edit 的理由：规则文档常用 Bash heredoc / 脚本改，
// `PostToolUse:Write|Edit` 对它根本不触发。
//
// 判据（三条同时成立才拦，宁可窄）：
//
//	① 提交的仓是规则仓（配置 ruleRepos 的本地路径 / ruleRepoNames 的远端仓名，任一命中）
//	② diff 里新增行落在 `.md`，且含无条件措辞（禁止/必须/一律/永远/不许/从此）或「判据」字样
//	③ 该文件不是可达载体（SKILL.md / ci/ / hooks/ / internal/{hooks,checks}/），且新增的那段文字里没有回答可达性
//
// 一律 fail-open —— 门自己出错不许挡住正常工作。
package rule_reachability_guard

import "github.com/wjyfelen/ai-dev-harness/internal/registry"

// Name 是钩子名。
const Name = "rule-reachability-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PreToolUse:Bash"}, Kind: registry.Blocking, Status: registry.Implemented, Run: run,
	})
}
