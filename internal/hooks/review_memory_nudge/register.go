// Package review_memory_nudge 治「评审判据的**写入时刻**没有触发器」。
//
// 用户说了「记住这条」，或否掉了 review agent 的某条结论（「不用改」「本来就这样」「有历史原因」），
// 而这条判据**没被沉淀到任何层** → 下一次 review 同类改动，reviewer 读不到，又报一遍。
//
// 判据（只看最后一轮 = 最后一条真实用户消息之后）：
//
//	① 用户消息命中「记住」类措辞，或
//	② 用户这句之前最近 reviewRecency 个 assistant 轮里起过 review 类 agent，且用户消息命中「否掉结论」类措辞
//	且 ③ 本轮没有任何工具调用**写**过落点文件 → 提醒按三层判定落点。
//
// 落点文件的路径形态：reviewSinkPattern / HARNESS_REVIEW_SINK_PATTERN（没配 = 本钩子不生效）；
// review 类 agent 的识别：reviewerPattern / HARNESS_REVIEWER_PATTERN（匹配 `<工具名>:<description>`，大小写不敏感；
// 没配 = 判据 ② 不生效）。同一句用户消息只提醒一次（状态目录 stateDir/review-memory-nudge）。
//
// RE2 无断言：带 lookahead / lookbehind 的五条词表改成显式代码（见 followedBy / notPrecededBy）。
// 一律 fail-open。档位：Stop 时 stderr + exit 2。
package review_memory_nudge

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/transcript"
)

// Name 是钩子名（也是状态子目录名）。
const Name = "review-memory-nudge"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"Stop"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

const (
	// reviewRecency：否掉的必须是**最近**的 review 结论。
	reviewRecency = 6
	// maxUserLen：贴进来的长文里的「不用改」「记住」不是在对我说话。
	maxUserLen = 300
)

type matcher func(string) bool

func re(s string) matcher { return regexp.MustCompile(s).MatchString }

func anyMatch(ms []matcher, s string) bool {
	for _, m := range ms {
		if m(s) {
			return true
		}
	}
	return false
}

// notFollowedBy 实现 `word(?!bad1|bad2…)`：word 的某次出现后面不紧跟任一 bad。
func notFollowedBy(word string, bad ...string) matcher {
	return func(s string) bool {
		for i := 0; ; {
			j := strings.Index(s[i:], word)
			if j < 0 {
				return false
			}
			i += j + len(word)
			if !hasAnyPrefix(s[i:], bad) {
				return true
			}
		}
	}
}

func hasAnyPrefix(s string, ps []string) bool {
	for _, p := range ps {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// followedByBoundary 实现 `<pattern>(?=$|[，。,.！!？?\s了吧啊])`：pattern 的某次出现后面是句界或结尾。
func followedByBoundary(pattern string) matcher {
	r := regexp.MustCompile(pattern)
	return func(s string) bool {
		for _, loc := range r.FindAllStringIndex(s, -1) {
			if boundary(s[loc[1]:]) {
				return true
			}
		}
		return false
	}
}

func boundary(rest string) bool {
	if rest == "" {
		return true
	}
	c, _ := utf8.DecodeRuneInString(rest)
	return strings.ContainsRune("，。,.！!？?了吧啊", c) || isSpace(c)
}

// notPrecededBy 实现 `(?<!prev)<pattern>`：pattern 的某次出现前面紧挨的不是 prev。
func notPrecededBy(pattern, prev string) matcher {
	r := regexp.MustCompile(pattern)
	return func(s string) bool {
		for _, loc := range r.FindAllStringIndex(s, -1) {
			if !strings.HasSuffix(s[:loc[0]], prev) {
				return true
			}
		}
		return false
	}
}

// isSpace 认空白（含全角空格等 Unicode 空白）。
func isSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

// ① 「记住」类：用户在要求沉淀一条长期规则。
var rememberRe = []matcher{
	notFollowedBy("记住", "了吗", "了么", "了没", "没"), // 记住(?!了[吗么没]|没)
	notFollowedBy("记一下", "进度", "上下文"),          // 记一下(?!进度|上下文)
	re(`记下来`), re(`沉淀(一下|下来)?`),
	re(`以后(都|就)?(这样|这么|按这个)`), re(`下次(都|就)?(这样|这么|按这个)`),
}

// ② 「否掉 review 结论」类：只在本会话最近起过 review agent 时才算。句界避免「不修改」「不是问题的关键」半截命中。
var rejectRe = []matcher{
	re(`(不用|不需要|不必)(改|修|动)`), followedByBoundary(`不修`), re(`不改了`),
	re(`本来就(是|这样|这么)`), re(`设计(就)?(如此|是这样|就是这样)`), re(`就是这么设计`),
	notPrecededBy(`是故意(的|这么)`, "不"), re(`历史原因`), followedByBoundary(`不(是|算)问题`), re(`(?i)不是 ?bug`),
	re(`不用管`), re(`没必要`), re(`意义不大`), re(`忽略(掉|吧|它|$)`),
}

// transcript 里 role=user 的不全是用户打的字：既不能触发，也不能当窗口起点。
var injectedRe = []matcher{
	re(`<system-reminder>`), re(`<task-notification>`), re(`^Base directory for this skill`),
	re(`^This session is being continued`), re(`^Caveat:`), re(`^<command-`), re(`^Stop hook feedback`),
	re(`^\[SYSTEM NOTIFICATION`), re(`^\[Subagent hand-back\]`), re(`^Another Claude session sent a message`),
}

// 🔴 只认写：Read、ls、给 reviewer 的 prompt 里提到文件名，都不算沉淀。
var bashWriteRe = regexp.MustCompile(`sed -i|>|\btee\b|python|perl|git (apply|am)\b`)

// Tool 是一次工具调用。
type Tool struct {
	Name  string
	Input map[string]any
}

// Turn 是一条消息：文字 + 工具调用。
type Turn struct {
	Role  string
	Text  string
	Tools []Tool
}

// ReadTurns 读 transcript：tool_use 单独保留；isMeta 行与只有 tool_result 的行跳过。
func ReadTurns(path string) []Turn {
	var out []Turn
	for _, o := range transcript.Lines(path) {
		if meta, _ := o["isMeta"].(bool); meta {
			continue // isMeta 行不是用户打的字，不跳过会被当成「本轮」起点
		}
		role := transcript.Role(o)
		if role != "user" && role != "assistant" {
			continue
		}
		t := parseContent(role, transcript.Message(o)["content"])
		if strings.TrimSpace(t.Text) == "" && len(t.Tools) == 0 {
			continue // tool_result 行（role=user、无文本）不算用户消息
		}
		out = append(out, t)
	}
	return out
}

func parseContent(role string, c any) Turn {
	t := Turn{Role: role}
	switch v := c.(type) {
	case string:
		t.Text = v
	case []any:
		var sb strings.Builder
		for _, x := range v {
			appendItem(&sb, &t, x)
		}
		t.Text = sb.String()
	}
	return t
}

func appendItem(sb *strings.Builder, t *Turn, x any) {
	if s, ok := x.(string); ok {
		sb.WriteString(s + "\n")
		return
	}
	m, ok := x.(map[string]any)
	if !ok {
		return
	}
	switch m["type"] {
	case "text":
		s, _ := m["text"].(string)
		sb.WriteString(s + "\n")
	case "tool_use":
		name, _ := m["name"].(string)
		in, _ := m["input"].(map[string]any)
		if in == nil {
			in = map[string]any{}
		}
		t.Tools = append(t.Tools, Tool{Name: name, Input: in})
	}
}

func isRealUser(t Turn) bool {
	if t.Role != "user" {
		return false
	}
	s := strings.TrimSpace(t.Text)
	return s != "" && !anyMatch(injectedRe, s)
}

// LastTurn 是最后一条真实用户消息起算的窗口；没有 → 空。
func LastTurn(turns []Turn) []Turn {
	for i := len(turns) - 1; i >= 0; i-- {
		if isRealUser(turns[i]) {
			return turns[i:]
		}
	}
	return nil
}

// Judge 是从配置装配出的两条正则。sink 必须有；reviewer 为 nil = 判据 ② 不生效。
type Judge struct {
	Sink, Reviewer *regexp.Regexp
}

// Hit 是一次命中。
type Hit struct {
	Kind    string // "remember" | "reject"
	UserMsg string
	Key     string
}

func (j Judge) hadRecentReviewAgent(before []Turn) bool {
	if j.Reviewer == nil {
		return false
	}
	seen := 0
	for i := len(before) - 1; i >= 0 && seen < reviewRecency; i-- {
		if before[i].Role != "assistant" {
			continue
		}
		seen++
		for _, u := range before[i].Tools {
			desc, _ := u.Input["description"].(string)
			if j.Reviewer.MatchString(u.Name + ":" + desc) {
				return true
			}
		}
	}
	return false
}

func (j Judge) isSinkWrite(u Tool) bool {
	switch u.Name {
	case "Write", "Edit":
		fp, _ := u.Input["file_path"].(string)
		return j.Sink.MatchString(fp)
	case "Bash":
		c, _ := u.Input["command"].(string)
		return j.Sink.MatchString(c) && bashWriteRe.MatchString(c)
	}
	return false
}

func (j Judge) touchedSink(win []Turn) bool {
	for _, t := range win {
		if t.Role != "assistant" {
			continue
		}
		for _, u := range t.Tools {
			if j.isSinkWrite(u) {
				return true
			}
		}
	}
	return false
}

// Verdict 判最后一轮；不提醒 → nil。
func (j Judge) Verdict(turns []Turn) *Hit {
	win := LastTurn(turns)
	if len(win) == 0 {
		return nil
	}
	before := turns[:len(turns)-len(win)]
	msg := strings.TrimSpace(win[0].Text)
	if utf8.RuneCountInString(msg) > maxUserLen {
		return nil
	}
	kind := ""
	if anyMatch(rememberRe, msg) {
		kind = "remember"
	} else if anyMatch(rejectRe, msg) && j.hadRecentReviewAgent(before) {
		kind = "reject"
	}
	if kind == "" || j.touchedSink(win) {
		return nil
	}
	userMsg := cut(collapseSpace(msg), 90)
	// 去重键带上位置：同一会话里后来又说一句一模一样的「记住」（说的是另一件事）也要提醒
	return &Hit{Kind: kind, UserMsg: userMsg, Key: strconv.Itoa(len(before)) + ":" + userMsg}
}

// collapseSpace 把连续空白（含 Unicode 空白）压成一个空格。
func collapseSpace(s string) string {
	var sb strings.Builder
	prev := false
	for _, r := range s {
		if isSpace(r) {
			if !prev {
				sb.WriteByte(' ')
			}
			prev = true
			continue
		}
		prev = false
		sb.WriteRune(r)
	}
	return sb.String()
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func newJudge(c *config.Config) (Judge, bool) {
	sink, ok := c.NeedRegex("reviewSinkPattern", "HARNESS_REVIEW_SINK_PATTERN", "")
	if !ok {
		return Judge{}, false
	}
	return Judge{Sink: sink, Reviewer: c.Regex("reviewerPattern", nil, "HARNESS_REVIEWER_PATTERN", "i")}, true
}

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if _, ok := c.StateDir(Name); !ok {
		return hookio.Pass()
	}
	j, ok := newJudge(c)
	if !ok || p.HookEventName != "Stop" {
		return hookio.Pass()
	}
	hit := j.Verdict(ReadTurns(p.TranscriptPath))
	if hit == nil {
		return hookio.Pass()
	}
	sid := p.SessionID
	if sid == "" {
		sid = "nosid"
	}
	if !hookio.OncePerSession(c, Name, sid, hit.Key) {
		return hookio.Pass() // 同一句只提醒一次
	}
	return hookio.Block(message(hit))
}

func message(h *Hit) string {
	why := "用户否掉了 review agent 的一条结论"
	if h.Kind == "remember" {
		why = "用户要求「记住」一条规则"
	}
	return `⚠️ 判据提醒（不是错误）

🔴 本轮` + why + `，但这条判据**还没落到任何一层**。

  用户消息： ` + h.UserMsg + `

先分流（docs/process/review-layers.md 第二节，按顺序问）：
  ① 换一个团队、换一家公司还成立？        → 第 1 层通用规范（docs/），起草规范修订 MR
  ② 不需要业务知识，工程负责人事先能写出？ → 第 2 层 services/<仓>/conventions.md
  ③ 要懂业务、通常被误判一次才知道？       → 第 3 层 services/<仓>/review-memory.md
                                              （格式：docs/process/review-memory.md；收录判据：dev-flow.md「按规范 review 的固定流程」第 5 步）
  · 只是个人偏好 / 与评审无关                   → 个人 memory，不是评审判据
  · 只针对当前 MR 的临时结论（业务坑不算）      → 只写代码注释，不沉淀
  · 只有代码依据 / 已有测试或 CI 门管住 / 说不清适用范围 → 不收
  · 被否掉的结论依据的是某条 RM-xxx             → 错的可能是那条记忆本身，起草 MR 复核它

判「不用沉淀」也行，但要在回复里说出属于上面哪一种。
起草后开 MR，**合入才算生效**：谁点合并按仓区分（rules/always-on.md §6.5）。
`
}
