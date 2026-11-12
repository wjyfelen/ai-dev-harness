// Package memory_rule_placement_nudge 是「行为准则放进事实库」的机械判据。
//
// 事件：PostToolUse，matcher Write|Edit。**只提醒，不拦**（写 memory 本身没错，错的是只写在那）。
//
// 判据：往 memory 目录写文件 + frontmatter 是 `type: feedback` + 正文含无条件措辞
// （每次 / 一律 / 禁止 / 必须 / 永远 / 不许 / 从此）→ 提醒：这是行为准则，
// 该进团队规范仓 + 常驻规则，memory 只留指针。
//
// memory 目录的路径正则：配置 memoryPathPattern / HARNESS_MEMORY_PATH_PATTERN；没配 = 本钩子关闭
// （与 index-sync-guard 同一个键、同一语义：匹配 memory 目录本身；本钩子再要求是其下的 .md 文件）。
// 「作者已处理过归属」的标记措辞：memoryHandledPattern / HARNESS_MEMORY_HANDLED_PATTERN（默认空 = 不认标记）。
//
// 一律 fail-open。档位：PostToolUse 的 stderr + exit 2。
package memory_rule_placement_nudge

import (
	"context"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是钩子名。
const Name = "memory-rule-placement-nudge"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"PostToolUse:Write|Edit"}, Kind: registry.Nudge, Status: registry.Implemented,
		Run: run,
	})
}

var (
	absoluteRe     = regexp.MustCompile(`每次|一律|禁止|必须|永远|不许|从此`)
	feedbackTypeRe = regexp.MustCompile(`(?m)^\s*type:\s*feedback\s*$`)
	memoryIndexRe  = regexp.MustCompile(`MEMORY\.md$`)
)

// judge 是从配置装配出的判据。
type judge struct {
	mem     *regexp.Regexp // memory 目录下的 .md 文件
	handled *regexp.Regexp // 「作者已处理过归属」的标记；nil = 没配，不认标记
}

// newJudge 装配判据；没配 memoryPathPattern（或拼出的正则编译失败）→ ok=false（本钩子关闭）。
func newJudge(c *config.Config) (judge, bool) {
	dir, ok := c.NeedRegex("memoryPathPattern", "HARNESS_MEMORY_PATH_PATTERN", "")
	if !ok {
		return judge{}, false
	}
	mem, err := regexp.Compile(`(?:` + dir.String() + `)[^/]+\.md$`)
	if err != nil {
		return judge{}, false
	}
	return judge{mem: mem, handled: c.Regex("memoryHandledPattern", nil, "HARNESS_MEMORY_HANDLED_PATTERN", "")}, true
}

// verdict 返回 "" = 不提醒，否则是命中的无条件措辞。
func (j judge) verdict(filePath, content string) string {
	if filePath == "" || !j.mem.MatchString(filePath) || memoryIndexRe.MatchString(filePath) {
		return ""
	}
	if !feedbackTypeRe.MatchString(content) {
		return ""
	}
	// 写了配置里的「已处理」标记的，说明作者已经处理过归属，别再吵
	if j.handled != nil && j.handled.MatchString(content) {
		return ""
	}
	return absoluteRe.FindString(content)
}

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	j, ok := newJudge(c)
	if !ok {
		return hookio.Pass()
	}
	content := p.Input("content")
	if content == "" {
		content = p.Input("new_string")
	}
	hit := j.verdict(p.FilePath(), content)
	if hit == "" {
		return hookio.Pass()
	}
	return hookio.Block(message(hit))
}

func message(hit string) string {
	return "⚠️ 判据提醒（不是错误，文件已写好）\n\n" +
		"🔴 这条 memory 是 `type: feedback` 且带无条件措辞（「" + hit + "」），" +
		"那它是**行为准则**，不是事实。\n" +
		"  memory 只注入索引行，通用规则不绑关键词就召回不到——**写在这里等于没定**。\n" +
		"  规则正文进团队规范仓（可 review、有版本、团队可见）；\n" +
		"  触发时机是「我要说一句话」的那一刻就再进常驻规则 `rules/always-on.md`；\n" +
		"  memory 这份改成一句话 + 指针即可。\n"
}
