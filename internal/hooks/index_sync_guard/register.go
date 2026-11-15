// Package index_sync_guard：内容写了，索引没跟。
//
// 事件：Stop。提醒类：一会话最多提醒一次；`stop_hook_active` 为真时不再提醒（防循环）。
//
// 为什么需要：rule-reachability-guard 只盯规则仓 .md 里的无条件措辞，下面两种情形它结构上盯不到：
//
//	① 往 memory 追加了内容，但 MEMORY.md 的索引行还是旧描述（recall 按索引行判相关性，新增部分召回不到）
//	② 在知识仓的草稿目录（draftDir）下建了 `<draftDir>/<id>/` 草稿，但 `<draftDir>/README.md` 索引没登记
//
// 判据：
//
//	① 本轮改过 memory/*.md（非索引自身），而索引没在本轮被改，且不比被改条目新 → 提醒
//	② 配了 draftDir 时：本轮在 `<draftDir>/<id>/` 下写了 .md，而索引没在本轮被改、且当前也不含那个 <id> → 提醒
//
// 可配置：memoryPathPattern + memoryIndexName（默认空 = 判据 ① 不生效）、draftDir（默认空 = 判据 ② 不生效）、
// draftIdPattern、commands.git（没配 = 只读工作区那份索引）。
// 一律 fail-open：读不到 transcript、拿不到文件列表、仓库判不出来，一律放行。
package index_sync_guard

import "github.com/wjyfelen/ai-dev-harness/internal/registry"

// Name 是钩子名。
const Name = "index-sync-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"Stop"}, Kind: registry.Blocking, Status: registry.Implemented,
		HonorStopHookActive: true, Run: run,
	})
}
