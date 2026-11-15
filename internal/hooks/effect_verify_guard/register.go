// Package effect_verify_guard 是「拿工具返回当完成依据」的机械判据。
//
// 事件：PostToolUse，matcher Bash。不拦（动作已经跑了），只在动作发生那一刻把「这件事要拿什么才算做成」
// 推到眼前（提醒档：exit 2 + stderr）。
//
// 正则一律**锚定命令边界**（行首 / ; / && / || / 子 shell 后）：heredoc 正文、引号里出现的命令字样是数据不是命令。
//
// 可配置（config.example.json）：deployCommandPattern / queryCommandPattern / configChangeCommandPattern /
// mrCreateCommandPattern / mrMergeCommandPattern（默认不配 = 那一条不提醒）；selfMergeProjects（允许 AI 自己合 MR
// 的项目：GitLab 项目路径或数字 id，其余项目的「合并 MR」一律报「这一步该由用户点」）。
//
// 🔴 Go 的 regexp 是 RE2：配置里带 lookahead / lookbehind 的正则编译失败 → 按「没配」处理（那一条不提醒）。
// 两处需要断言的判据改成了显式代码（RE2 无断言）：本地 merge 的 `merge(?![-\w])`、自合名单的两个并列 lookahead。
//
// 一律 fail-open。
package effect_verify_guard

import (
	"context"
	"regexp"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "effect-verify-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Bash"}, Kind: registry.Nudge, Status: registry.Implemented,
		Run: run,
	})
}

// 规则名（RULES 的第二列）；测试按名字断言顺序。
const (
	whatDeploy    = "部署到测试环境"
	whatPush      = "git push"
	whatMRCreate  = "提 MR"
	whatGitMerge  = "本地 git merge（把上游合进当前分支）"
	whatSelfMerge = "合并 MR（允许自合的仓）"
	whatUserMerge = "合并 MR（🔴 这一步该由用户点，不是我）"
	whatQuery     = "库或日志查询"
	whatConfig    = "改配置开关"
)

var (
	// git push：命令边界 + 可选 `VAR=x` 前缀 + 可选 `-C <dir>`
	pushRe = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?push\b`)
	// 本地 git merge。`merge(?![-\w])`：\bmerge\b 会把 git merge-base / merge-tree 一起吃掉
	// （`-` 也算词边界）；RE2 无断言，改成「merge 后紧跟非 [-\w] 字符或结尾」，对「是否命中」等价。
	gitMergeRe = regexp.MustCompile(`(?:^|[\n;&|(]\s*)(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?merge(?:[^-\w]|$)`)
	// 自合判定的第一个条件（原 lookahead 里的 `merge_requests\/\d+\/merge\b`）
	mrMergeURLRe = regexp.MustCompile(`merge_requests/\d+/merge\b`)
	digitsRe     = regexp.MustCompile(`^\d+$`)
)

// rule 是一条判据：match 为 nil = 永不命中（没配）。
type rule struct {
	match                func(string) bool
	what, notOk, mustSee string
}

func reMatch(re *regexp.Regexp) func(string) bool {
	if re == nil {
		return nil
	}
	return re.MatchString
}

// selfMergeMatcher 实现 `(?=[\s\S]*merge_requests\/\d+\/merge\b)(?=[\s\S]*(?:<名单>))`：
// 两个并列 lookahead = 两个条件同时在命令里出现。名单空或没配合并命令形态 → nil（永不命中）。
func selfMergeMatcher(projects []string, mergeConfigured bool) func(string) bool {
	if len(projects) == 0 || !mergeConfigured {
		return nil
	}
	alts := make([]string, 0, len(projects))
	for _, p := range projects {
		if digitsRe.MatchString(p) {
			alts = append(alts, `projects/`+p+`/`)
			continue
		}
		alts = append(alts, strings.ReplaceAll(regexp.QuoteMeta(p), "/", `(?:%2F|/)`)+`\b`)
	}
	proj, err := regexp.Compile(`(?:` + strings.Join(alts, "|") + `)`)
	if err != nil {
		return nil
	}
	return func(s string) bool { return mrMergeURLRe.MatchString(s) && proj.MatchString(s) }
}

// rules 按顺序返回判据；取第一个命中（新规则插在前面会静默遮蔽后面的规则，测试按顺序验）。
func rules(c *config.Config) []rule {
	rm, mb := c.GitRemote(), c.MainBranchNames()[0]
	mergeRe := c.Regex("mrMergeCommandPattern", nil, "HARNESS_MR_MERGE_COMMAND_PATTERN", "")
	return []rule{
		{reMatch(c.Regex("deployCommandPattern", nil, "HARNESS_DEPLOY_COMMAND_PATTERN", "")), whatDeploy,
			"部署工具 status 显示新版本、副本数正常",
			"调接口断言行为变了；日志里的版本号 / instance_id 变了。" +
				"🔴 **断言必须能区分新旧代码**：status 显示新版本、replicas 正常，但 pod 没滚、instance_id 未变时，" +
				"业务验证是拿旧代码跑绿的。写断言先问「旧代码能不能也过这条」。" +
				"判据全文：docs/ops/test-env-verify-criteria.md"},
		{pushRe.MatchString, whatPush,
			"push 命令返回成功 / Everything up-to-date / 本地跑门禁全绿",
			"git ls-remote --heads " + rm + " <branch> 比对 sha 是不是自己那个 commit ——多会话共用仓库时已推送的分支也会被别人覆盖；" +
				"\n  🔴 **本地绿 ≠ CI 绿**：CI 镜像里的工具实现（如精简版 grep）可能与本机不同。" +
				"交付判据是**流水线状态**，不是本地跑绿：查该 MR 的流水线（代码托管 API `/projects/<enc>/merge_requests/<iid>/pipelines`，" +
				"凭证从环境变量取、经 stdin 或配置文件传给请求工具，不写进命令行）"},
		// 提 MR 那一刻同样推一次 —— push 和提 MR 常常不在同一条命令里。
		// 形态来自配置 mrCreateCommandPattern；它必须认不出合并命令，否则会抢在「合并 MR」前面。
		{reMatch(c.Regex("mrCreateCommandPattern", nil, "HARNESS_MR_CREATE_COMMAND_PATTERN", "")), whatMRCreate,
			"MR 建出来了 / 本地门禁全绿",
			"MR 的**流水线**转绿：GET /merge_requests/<iid>/pipelines 看 status，failed 就去读 jobs 的 trace。" +
				"本地跑绿只证明「在本机工具实现上成立」，证明不了 CI 那套工具实现上也成立"},
		{gitMergeRe.MatchString, whatGitMerge,
			"merge 命令没报冲突",
			"残留冲突标记为 0、双方新增内容都还在、编号/链接没断——解冲突最容易「保一边丢一边」"},
		// 谁点合并看仓（rules/always-on.md §6.5）：必须排在通用「合并 MR」前面。
		{selfMergeMatcher(c.StringList("selfMergeProjects", nil, "HARNESS_SELF_MERGE_PROJECTS"), mergeRe != nil), whatSelfMerge,
			"MR 页面显示 merged / diff 看起来对",
			"合并前：每个 sha 的流水线全绿 + 无冲突 + 标题不带团队约定的暂缓标记（如有）；合并后：git show " + rm + "/" + mb +
				":<file> | grep <实际内容>，并看主干的流水线也绿"},
		{reMatch(mergeRe), whatUserMerge,
			"MR 页面显示 merged / diff 看起来对",
			"git show " + rm + "/" + mb + ":<file> | grep <实际内容> ——不要只看 MR 页面或 git log 前几行"},
		{reMatch(c.Regex("queryCommandPattern", nil, "HARNESS_QUERY_COMMAND_PATTERN", "")), whatQuery,
			"命令跑完没报错",
			"结果非空、count 字段、扫描窗口真的跑完（超时没跑完、结果文件 0 字节都不算查过）"},
		{reMatch(c.Regex("configChangeCommandPattern", nil, "HARNESS_CONFIG_CHANGE_COMMAND_PATTERN", "")), whatConfig,
			"工具返回 ok",
			"回读该 key 的实际值；再调一次受影响的接口断言行为变了"},
	}
}

// find 取第一个命中的规则；没有 → nil。
func find(rs []rule, cmd string) *rule {
	for i := range rs {
		if rs[i].match != nil && rs[i].match(cmd) {
			return &rs[i]
		}
	}
	return nil
}

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if p.HookEventName != "PostToolUse" || p.ToolName != "Bash" {
		return hookio.Pass()
	}
	cmd := p.Command()
	if cmd == "" {
		return hookio.Pass()
	}
	hit := find(rules(c), cmd)
	if hit == nil {
		return hookio.Pass()
	}
	// 递送方式：PostToolUse 的 exit 2 → stderr 递给模型（不拦动作，动作已经跑完了）。
	return hookio.Block(`⚠️ 判据提醒（不是错误，命令已正常执行）

🔴 刚发生了一个「` + hit.what + `」——跑了 ≠ 生效。

  ❌ 不算数：` + hit.notOk + `
  ✅ 要看的：` + hit.mustSee + `

在拿到 ✅ 那一栏的证据之前，不要说「已完成 / 已部署 / 已推送 / 查过了」。
只推理出来的结论要单独标「推断，未实测」。（rules/always-on.md §2b）`)
}
