// Package self_retraction_guard 是常驻规则 §8a 的机械载体。
//
// 治的是：**把用户的追问读成否定，撤回本来正确的结论。**
//
// 判据（两侧同时成立才提醒，宁可窄）：
//
//	① 我本轮的输出里出现**显式自我推翻**措辞（我这个判断是错的 / 我错了 / 撤回上一轮 / 纠过头 …）
//	② 触发它的那条用户消息是**纯追问**：命中疑问句式，且不命中「明确纠错」词表，且不含新事实
//
// 窗口只看「最后一条用户消息之后」；同一条撤回句一会话只提醒一次（需配 stateDir）。
// 一律 fail-open。档位：Stop 时 stderr + exit 2。
package self_retraction_guard

import (
	"context"
	"regexp"
	"strings"
	"unicode"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/transcript"
)

// Name 是钩子名。
const Name = "self-retraction-guard"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"Stop"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

// matcher 是一条词表项：正则或显式函数（带 lookbehind / lookahead 的条目在 RE2 里写不出，改成函数）。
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

// ① 显式自我推翻。只认把上一轮结论判死的说法。
var retract = []matcher{
	re(`我(这个|那个|刚才的|上一轮的)?(判断|结论|说法|理解)(是)?错(了|的)`),
	re(`我(说|判|写|做)错了`), re(`是我错了`), re(`我错了`),
	re(`撤回(上一轮|上面|之前|刚才|那个)`), re(`我上一轮.*(错|撤回|收回)`),
	re(`纠过头`), re(`之前的结论作废`), re(`推翻(我)?(自己)?(上一轮|之前)的结论`),
}

// ② 纯追问句式。
var question = []matcher{
	re(`为(什么|啥)`), re(`是不是`), re(`确定(吗|么)`), re(`真的(吗|么)`),
	re(`[吗么呢][？?]`), re(`怎么(会|能|讲|说)`), re(`凭什么`),
	re(`是吧`), notPrecededBy("对吧", "不"), re(`对不对`), re(`[吗么呢]$`),
}

// 明确纠错：这种情况下撤回结论是对的，不该提醒。
var explicitCorrection = []matcher{
	re(`你(这里|这个|刚才|之前)?(说|写|做|改)?错了`), re(`这是错的`),
	buDui, // (?<!对)不对(吧|啊|呀)?(?=[，,。！!？?\s]|$)
	re(`搞错了`), re(`弄错了`), re(`写错`), re(`改错`), re(`怎么又`), re(`还是没`), re(`没(改|修)(好|对)`),
	re(`[？?]{3,}`), re(`[！!]{3,}`), re(`记住[，,]`), re(`下次(注意|别|要)`),
}

// 新事实：只认「断言型措辞」和「可定位的证据」，不认字面数字（追问常复述我自己那句话里的数字）。
var newFact = []matcher{
	re(`实际(上)?(是|不是)`), re(`我看到`), re(`日志(里|显示|中)`), re(`报错`), re(`返回(的)?是`),
	re(`不是.*(而是|是)`), re(`查(了|到)`),
	re(`\.(go|js|ts|md|py|sh|yml|json)\b`), re(`:\d+`), re(`表里`), re(`库里`), re(`产线(上|里)?(是|有)`),
	re(`明明(有|是|已经)`), re(`我(试|跑|点)过`),
}

// notPrecededBy 实现 `(?<!prev)word`：word 的某次出现前面紧挨的不是 prev。
func notPrecededBy(word, prev string) matcher {
	return func(s string) bool {
		for i := 0; ; {
			j := strings.Index(s[i:], word)
			if j < 0 {
				return false
			}
			at := i + j
			if !strings.HasSuffix(s[:at], prev) {
				return true
			}
			i = at + len(word)
		}
	}
}

// buDui 实现 `(?<!对)不对(吧|啊|呀)?(?=[，,。！!？?\s]|$)`：排除「对不对」，且后面紧跟标点 / 空白 / 结尾。
func buDui(s string) bool {
	const word = "不对"
	for i := 0; ; {
		j := strings.Index(s[i:], word)
		if j < 0 {
			return false
		}
		at := i + j
		i = at + len(word)
		if strings.HasSuffix(s[:at], "对") {
			continue
		}
		rest := s[i:]
		if terminated(rest) {
			return true
		}
		for _, tail := range []string{"吧", "啊", "呀"} {
			if strings.HasPrefix(rest, tail) && terminated(rest[len(tail):]) {
				return true
			}
		}
	}
}

func terminated(rest string) bool {
	if rest == "" {
		return true
	}
	r := []rune(rest)[0]
	return strings.ContainsRune("，,。！!？?", r) || isSpace(r)
}

// isSpace 认空白（含全角空格等 Unicode 空白）。
func isSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\v', '\f', '\r', 0x00a0, 0x1680, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff:
		return true
	}
	return r >= 0x2000 && r <= 0x200a
}

var inlineCode = regexp.MustCompile("`[^`]*`")

// stripQuoted 去掉「在引用 / 讨论这句话」的形态：Markdown 引用行整行不算；行内代码里的措辞不算。
func stripQuoted(line string) string {
	if strings.HasPrefix(strings.TrimLeftFunc(line, unicode.IsSpace), ">") {
		return ""
	}
	return inlineCode.ReplaceAllString(line, "")
}

// Turn 是 transcript 里的一条消息。
type Turn = transcript.Turn

// ReadTurns 读会话记录里的文字消息。
func ReadTurns(path string) []Turn { return transcript.TextTurns(path) }

func realUser(t Turn) bool {
	return t.Role == "user" && strings.TrimSpace(t.Text) != "" && !strings.Contains(t.Text, "<system-reminder>")
}

// LastTurn 只保留「最近一轮」：从最后一条真实用户消息起算；没有 → 空。
func LastTurn(turns []Turn) []Turn {
	for i := len(turns) - 1; i >= 0; i-- {
		if realUser(turns[i]) {
			return turns[i:]
		}
	}
	return nil
}

// Hit 是一次命中：问了什么 / 撤回了什么。
type Hit struct {
	UserMsg     string
	RetractLine string
}

// Verdict 在按时间序的消息里找「纯追问 → 显式撤回」。
func Verdict(turns []Turn) []Hit {
	var hits []Hit
	lastUser := ""
	for _, t := range turns {
		if t.Role == "user" {
			if realUser(t) {
				lastUser = strings.TrimSpace(t.Text)
			}
			continue
		}
		if t.Role != "assistant" || lastUser == "" {
			continue
		}
		line, ok := retractLine(t.Text)
		if !ok || !pureQuestion(lastUser) {
			continue
		}
		hits = append(hits, Hit{UserMsg: cut(lastUser, 90), RetractLine: cut(strings.TrimSpace(line), 110)})
	}
	return hits
}

func retractLine(text string) (string, bool) {
	for _, l := range strings.Split(text, "\n") {
		if s := stripQuoted(l); anyMatch(retract, s) {
			return s, true
		}
	}
	return "", false
}

func pureQuestion(msg string) bool {
	return anyMatch(question, msg) && !anyMatch(explicitCorrection, msg) && !anyMatch(newFact, msg)
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func run(_ context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	if _, ok := c.StateDir(Name); !ok {
		return hookio.Pass() // 没配 stateDir：带状态的钩子不生效
	}
	hits := Verdict(LastTurn(ReadTurns(p.TranscriptPath)))
	if len(hits) == 0 {
		return hookio.Pass()
	}
	h := hits[len(hits)-1]
	if !hookio.OncePerSession(c, Name, p.SessionID, h.RetractLine) {
		return hookio.Pass()
	}
	return hookio.Block(message(h))
}

func message(h Hit) string {
	return `⚠️ 判据提醒（不是错误）

🔴 常驻规则 §8a：**本轮撤回了自己上一轮的结论，而触发它的只是一句追问。**

  用户问的： ` + h.UserMsg + `
  我的回答： ` + h.RetractLine + `

那条用户消息里**没有新事实**（无数字 / 无代码位置 / 无日志 / 无「实际是」），
也不是明确纠错 —— 「他问了」不是证据。

现在回答一个问题：**对方给出的、我原结论解释不了的那条事实，是哪一条？**
  · 指得出来 → 撤回是对的，把那条事实写进回答里，别只说「我错了」
  · 指不出来 → **把结论放回去**，只答「为什么」。原结论可能本来就是对的

判据出处：rules/always-on.md §8a
`
}
