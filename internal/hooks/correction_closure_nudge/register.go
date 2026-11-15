// Package correction_closure_nudge 治「犯错处理闭环」的元缺口：闭环自身没有触发器。
//
// 判定（全机械，零语义）：会话结束（Stop）时，若本轮用户消息命中「纠正特征词」且台账文件本轮没有任何改动
// → 提醒「这次纠正沉淀了吗」，并列出命中的消息。SessionStart 记下会话起点时间戳。
//
// 台账文件路径由配置 ledgerPath / HARNESS_LEDGER_PATH 给；没配或文件不存在 → 静默。判「台账动没动」要 git
// （commands.git）；没配 → 静默。状态目录 stateDir/correction-nudge；没配 stateDir → 静默。
//
// 🔴 降噪：「用户否定一个方案」不等于「用户纠正我犯错」。词表分两类：强特征单独命中即算；弱特征需≥2 条叠加；
// 另有排除词表（决策不是纠正）。三张词表都可在配置里追加：
// correctionStrongPatterns / correctionWeakPatterns / correctionExcludePatterns。
//
// 一个会话最多吵一次。一律 fail-open。
package correction_closure_nudge

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/gitx"
	"github.com/wjyfelen/ai-dev-harness/internal/hookio"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/transcript"
)

// Name 是钩子名。
const Name = "correction-closure-nudge"

// stateName 是状态子目录名。
const stateName = "correction-nudge"

func init() {
	registry.RegisterHook(registry.Hook{
		Name: Name, Events: []string{"SessionStart", "Stop"}, Kind: registry.Blocking, Status: registry.Implemented,
		Run: run,
	})
}

func res(ss ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(ss))
	for i, s := range ss {
		out[i] = regexp.MustCompile(s)
	}
	return out
}

// 强特征：出现即算「用户在纠正我犯的错」（连续问号 / 叹号也是强特征）。
var defaultStrong = res(
	`你(这里|这个|刚才|之前)?(说|写|做|改)?错了`,
	`不对啊?[，,。]`, `这是错的`, `搞错了`, `弄错了`, `写错`, `改错`,
	`又(犯|错|漏)了`, `重复(犯|了)`, `没(改|修)(好|对)`,
	`[？?]{3,}`, `[！!]{3,}`,
)

// 弱特征：单独出现可能只是正常讨论，需≥2 条叠加。
var defaultWeak = res(`没看懂`, `没懂`, `什么意思`, `是不是应该`, `应该是`, `不应该`, `漏了`, `少了`, `缺了`)

// 明确排除：这些是决策，不是纠正。
var defaultExclude = res(`不用这个方案`, `先不做`, `换一个思路`, `不需要了`)

// Classifier 是三张词表。
type Classifier struct {
	Strong, Weak, Exclude []*regexp.Regexp
}

// NewClassifier 是内置词表 + 配置追加（不读环境变量）。
func NewClassifier(c *config.Config) Classifier {
	return Classifier{
		Strong:  c.RegexList("correctionStrongPatterns", defaultStrong, "", ""),
		Weak:    c.RegexList("correctionWeakPatterns", defaultWeak, "", ""),
		Exclude: c.RegexList("correctionExcludePatterns", defaultExclude, "", ""),
	}
}

func count(rs []*regexp.Regexp, s string) int {
	n := 0
	for _, re := range rs {
		if re.MatchString(s) {
			n++
		}
	}
	return n
}

// Classify 返回 "strong" / "weak" / ""（不算纠正）。
func (k Classifier) Classify(msg string) string {
	switch {
	case count(k.Exclude, msg) > 0:
		return ""
	case count(k.Strong, msg) > 0:
		return "strong"
	case count(k.Weak, msg) >= 2:
		return "weak"
	}
	return ""
}

// ScanUserMessages 只取用户消息的纯文本（数组内容以空格拼接），跳过 system-reminder 与 Caveat 注入，
// 每条去首尾空白后截前 200 字。读不到 → 空。
func ScanUserMessages(path string) []string {
	var out []string
	for _, o := range transcript.Lines(path) {
		if transcript.Role(o) != "user" {
			continue
		}
		c, ok := userContent(transcript.Message(o)["content"])
		if !ok || strings.TrimSpace(c) == "" {
			continue
		}
		if strings.Contains(c, "<system-reminder>") || strings.HasPrefix(c, "Caveat:") {
			continue
		}
		out = append(out, cut(strings.TrimSpace(c), 200))
	}
	return out
}

func userContent(v any) (string, bool) {
	switch c := v.(type) {
	case string:
		return c, true
	case []any:
		parts := make([]string, 0, len(c))
		for _, x := range c {
			switch y := x.(type) {
			case string:
				parts = append(parts, y)
			case map[string]any:
				s, _ := y["text"].(string)
				parts = append(parts, s)
			default:
				parts = append(parts, "")
			}
		}
		return strings.Join(parts, " "), true
	}
	return "", false
}

func cut(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

// State 是会话状态（字段名固定，落盘格式）。
type State struct {
	BaseTs int64 `json:"baseTs"`
	Nudged bool  `json:"nudged"`
}

// sessionID：空 id 记作 nosid。
func sessionID(id string) string {
	if id == "" {
		return "nosid"
	}
	return id
}

func run(ctx context.Context, p *hookio.Payload, c *config.Config) hookio.Result {
	dir, ok := c.StateDir(stateName)
	if !ok {
		return hookio.Pass()
	}
	sp := hookio.SessionFile(dir, sessionID(p.SessionID))
	switch p.HookEventName {
	case "SessionStart":
		_ = hookio.SaveJSON(sp, State{BaseTs: c.Now().Unix()})
		return hookio.Pass()
	case "Stop":
		return onStop(ctx, p, c, sp)
	}
	return hookio.Pass()
}

func onStop(ctx context.Context, p *hookio.Payload, c *config.Config, sp string) hookio.Result {
	var st State
	hookio.LoadJSON(sp, &st)
	if st.Nudged {
		return hookio.Pass() // 一个会话最多吵一次
	}
	ledger := c.Path("ledgerPath", "", "HARNESS_LEDGER_PATH")
	if ledger == "" || !exists(ledger) {
		return hookio.Pass()
	}
	if _, ok := c.Need("git"); !ok {
		return hookio.Pass()
	}
	if ledgerTouched(ctx, c, ledger, st.BaseTs) {
		return hookio.Pass() // 已经记账了
	}
	k := NewClassifier(c)
	var hits [][2]string
	for _, m := range ScanUserMessages(p.TranscriptPath) {
		if kind := k.Classify(m); kind != "" {
			hits = append(hits, [2]string{m, kind})
		}
	}
	if len(hits) == 0 {
		return hookio.Pass()
	}
	st.Nudged = true
	_ = hookio.SaveJSON(sp, st)
	return hookio.Block(message(hits))
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// ledgerTouched：台账本轮有没有被改 —— 工作区脏，或有比会话起点新的 commit。读不到一律当没改。
func ledgerTouched(ctx context.Context, c *config.Config, ledger string, baseTs int64) bool {
	repo, err := gitx.Run(ctx, c, filepath.Dir(ledger), "rev-parse", "--show-toplevel")
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(repo, ledger)
	if err != nil {
		return false
	}
	if dirty, err := gitx.Run(ctx, c, repo, "status", "--porcelain", "--", rel); err == nil && dirty != "" {
		return true
	}
	ts, err := gitx.Run(ctx, c, repo, "log", "--all", "-1", "--format=%ct", "--", rel)
	if err != nil {
		return false
	}
	n, err := strconv.ParseInt(ts, 10, 64)
	return err == nil && n > baseTs
}

func message(hits [][2]string) string {
	from := 0
	if len(hits) > 5 {
		from = len(hits) - 5
	}
	lines := make([]string, 0, 5)
	for _, h := range hits[from:] {
		tag := "弱"
		if h[1] == "strong" {
			tag = "强"
		}
		lines = append(lines, "  ["+tag+"] "+cut(h[0], 70))
	}
	return `⚠️ 判据提醒（不是错误）

🔴 本轮有 ` + strconv.Itoa(len(hits)) + ` 处像是「用户在纠正我犯的错」，而**失效模式台账一个字都没动**。

` + strings.Join(lines, "\n") + `

**犯错处理纪律的 8 步里，第 5 步是记账。不记账，「第二次」这个升级触发条件永远不会被满足**
—— 表现就是同一个错反复出现，而没人知道为什么防不住。

要做的（docs/process/dev-flow.md §犯错处理纪律）：
  修当处 → 机械化排查同类 → **分诊：是规则缺失还是已有规则没遵守**
  → 抽象成规则 → 归档并**验证触发路径连通** → 记进台账（次数 +1 或新增一行）

判「这次不用记账」也行，但要说出理由（例如「这是方案讨论不是纠错」）。
`
}
