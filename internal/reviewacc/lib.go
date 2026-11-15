package reviewacc

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// DOC 是判据文档。
const DOC = "docs/process/review-accuracy.md"

var redactRules = []struct {
	re *regexp.Regexp
	to string
}{
	{regexp.MustCompile(`(?i)(PRIVATE-TOKEN:\s*)\S+`), "${1}<REDACTED>"},
	{regexp.MustCompile(`glpat-[\w-]{10,}`), "glpat-<REDACTED>"},
	{regexp.MustCompile(`(hook/)[0-9a-fA-F-]{8,}`), "${1}<REDACTED>"},
	{regexp.MustCompile(`(hooks\.slack\.com/services/)\S+`), "${1}<REDACTED>"},
	{regexp.MustCompile(`(Bearer\s+)[\w.-]+`), "${1}<REDACTED>"},
	{regexp.MustCompile(`(?i)(cookie:\s*)[^\n]+`), "${1}<REDACTED>"},
	{regexp.MustCompile(`\bsk-[\w-]{16,}`), "sk-<REDACTED>"},
}

// Redact 脱敏凭证形态（token、webhook、Bearer、cookie …）。
func Redact(s string) string {
	for _, r := range redactRules {
		s = r.re.ReplaceAllString(s, r.to)
	}
	return s
}

// Quote 脱敏 + 压空白 + 截 80 字（超出补 …）。
func Quote(s string) string {
	t := strings.Join(strings.Fields(Redact(s)), " ")
	if len([]rune(t)) > 80 {
		return toolutil.Clip(t, 80) + "…"
	}
	return t
}

var jsonBlockRe = regexp.MustCompile("(?s)```json\\s*\\n(.*?)\\n```")

// ParseModelJSON 从模型输出里取 JSON：优先最后一个 ```json 代码块，没有则取首个 {/[ 到最后一个 }/]；
// 都解析不了 → nil（JSON 字面量 null 也是 nil）。
func ParseModelJSON(s string) any {
	var cands []string
	for _, m := range jsonBlockRe.FindAllStringSubmatch(s, -1) {
		cands = append([]string{m[1]}, cands...)
	}
	if len(cands) == 0 {
		if c, ok := bareJSON(s); ok {
			cands = append(cands, c)
		}
	}
	for _, c := range cands {
		var v any
		if json.Unmarshal([]byte(c), &v) == nil {
			return v
		}
	}
	return nil
}

func bareJSON(s string) (string, bool) {
	i := -1
	for _, ch := range []string{"{", "["} {
		if k := strings.Index(s, ch); k >= 0 && (i < 0 || k < i) {
			i = k
		}
	}
	j := strings.LastIndex(s, "}")
	if k := strings.LastIndex(s, "]"); k > j {
		j = k
	}
	if i < 0 || j <= i {
		return "", false
	}
	return s[i : j+1], true
}

// IsoWeek 是 ISO 周号，如 2020-W40（按 UTC 日期算）。
func IsoWeek(t time.Time) string {
	y, w := t.UTC().ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

var rmRe = regexp.MustCompile(`(?m)^## RM-(\d{3})`)

// NextRmNumber 是评审记忆新条目的起始编号：跨文件取最大 RM-xxx + 1。
func NextRmNumber(texts []string) int {
	max := 0
	for _, t := range texts {
		for _, m := range rmRe.FindAllStringSubmatch(t, -1) {
			if n, _ := strconv.Atoi(m[1]); n > max {
				max = n
			}
		}
	}
	return max + 1
}

const outRule = "输出：只输出一个 ```json 代码块，不要任何别的文字。"

// LabelOpts 是打标签腿 prompt 的参数。
type LabelOpts struct{ Doc, ExtractFile, OutFile string }

// LabelPrompt 是打标签腿的 prompt。
func LabelPrompt(o LabelOpts) string {
	return strings.Join([]string{
		"你是 review 准确率的打标签腿。判据：" + o.Doc + "，逐节照做：## 一、筛选与标关 / ## 二、拆条 / ## 三、判定 / ## 四、否掉归类。",
		"读取 " + o.ExtractFile + "（jsonl，每行一次 Agent 调用，字段 id/description/report/window/gitEvents/mrUrls/shas/anchors）。",
		"对每条：先按第一节判是否 review 类并标关（不计的跳过）；再按第二节拆条；按第三节判定并引用 window 原文（≤80 字，引不出记「无法判定」）；否掉的按第四节归类。",
		"把结果写成 jsonl 到 " + o.OutFile + `，每条意见一行：{"reviewId","gate","item","location","severity","text","verdict","decidedBy","evidence","errorType","file","line","section"}；`,
		`每个 review 另写一行 {"reviewId","item":-1,"okCount"}。file/line/section 取意见指向的位置（仓内相对路径），取不到留 null。`,
		"reviewId 必须等于该条 extract 记录的 id（不要编造、不要改写）。errorType 只写 E1~E7 中的一个（正好两个字符：E 加一位数字），只在 verdict 为「否掉」时填，其余情形留 null。",
		"section 若填写，只写标题文字本身，不带「## 」这类 Markdown 标题前缀。verdict 只能是以下六选一：采纳、否掉、范围外另开、存疑未决、没人处理、无法判定。",
		"只写这一个文件，不改任何仓库，不提交，不联网。",
	}, "\n")
}

// OpenMR 是未合的本工具 MR（起草腿据此去重）。字段顺序固定为 iid/branch/title。
type OpenMR struct {
	IID    any `json:"iid"`
	Branch any `json:"branch"`
	Title  any `json:"title"`
}

// DraftOpts 是起草腿 prompt 的参数。
type DraftOpts struct {
	Doc, LabelsFile, StatsFile, Branch   string
	RepoDir, Project, Remote, BaseBranch string
	RmStart                              int
	OpenMrs                              []OpenMR
	History4w                            map[string]int
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// DraftPrompt 是起草腿的 prompt。
func DraftPrompt(o DraftOpts) string {
	isoWeekStr := strings.TrimPrefix(o.Branch, "auto/review-accuracy-")
	repo := or(o.RepoDir, "$HARNESS_HOME")
	base := or(o.BaseBranch, "main")
	remotePrefix, pushTo := "", ""
	if o.Remote != "" {
		remotePrefix, pushTo = o.Remote+"/", " 到 "+o.Remote
	}
	hist := o.History4w
	if hist == nil {
		hist = map[string]int{}
	}
	mrs := o.OpenMrs
	if mrs == nil {
		mrs = []OpenMR{}
	}
	return strings.Join([]string{
		"你是 review 准确率的起草腿（@agent-role: draft）。判据：" + o.Doc + " 的 ## 五、起草改进，以及 docs/process/review-layers.md、docs/process/review-memory.md（路径相对规范仓根 " + repo + "）。",
		"输入：本周 labels " + o.LabelsFile + "，统计 " + o.StatsFile + "，近 4 周各错误类型计数 " + string(toolutil.Marshal(hist, 0)) + "。",
		fmt.Sprintf("评审记忆新条目编号从 RM-%03d 起递增。上周及更早未合的本工具 MR：%s——与其中已有条目重复的不起草，周报写「见 !<号>」。", o.RmStart, toolutil.Marshal(mrs, 0)),
		"在 " + repo + " 从 " + remotePrefix + base + " 建分支 " + o.Branch + "，按判据改文件、commit、push" + pushTo + "。",
		"**不要自己开 MR**：编排器会在 " + or(o.Project, "$HARNESS_REVIEW_ACCURACY_PROJECT") + " 用你给的标题与描述开 MR（目标 " + base + "）。标题必须以 `review-accuracy " + isoWeekStr + ":` 开头（周任务靠 search=review-accuracy 找未合的本工具 MR）。",
		"描述 = 本周周报：准确率与各维度数字、每条改进对应的意见与原文、E7 提议、5 条抽样；末尾一行 `Review-Found: 0`（本 MR 由后续复核腿核）。统计数字只写在描述里，不写进文件。",
		`没有任何可起草的改进：不建分支，输出 {"mr":null,"reason":"…"}。`,
		"🔴 禁止合并任何 MR；禁止改规范仓以外的仓。你的环境里没有代码托管凭证，不要调用代码托管的 API。",
		outRule + ` 结构：{"mr":{"branch":string,"title":string,"description":string}|null,"reason":string}`,
	}, "\n")
}

// ReviewOpts 是复核腿 prompt 的参数。
type ReviewOpts struct{ Doc, Branch, LabelsFile, ExtractFile string }

// ReviewPrompt 是复核腿的 prompt。
func ReviewPrompt(o ReviewOpts) string {
	return strings.Join([]string{
		"你是 review 准确率的复核腿（@agent-role: review），只读判断 + 删除不成立的改动。判据：" + o.Doc + " 的 ## 六、复核。",
		"分支 " + o.Branch + "（规范仓）。逐条核改动能否指回 " + o.LabelsFile + " 里的意见与 window 原文；labels.jsonl 里的 evidence/text 已截到 80 字，" +
			"看不清楚时回读原始对话 " + o.ExtractFile + "（jsonl，字段见 `harness tool review-extract --describe`，按 reviewId 对应 id 查）。指不回的，在同一分支上删掉该改动并 commit、push。",
		"保留 / 删除及理由写进输出的 note 字段（编排器会把它追加到 MR 描述的「## Review Agent 复核」一节）。不做任何别的改动，禁止合并；你的环境里没有代码托管凭证，不要调用其 API。",
		outRule + ` 结构：{"kept":number,"removed":number,"empty":boolean,"note":string}（empty = 删完后分支已无任何改动）`,
	}, "\n")
}

// Shuffle 是 Fisher-Yates 洗牌（不改原切片）。rand 返回 [0,1)，可注入以复现固定轨迹。
// 校准抽样要无偏：不许用「随机比较器排序」那种有偏写法。
func Shuffle[T any](arr []T, rand func() float64) []T {
	a := append([]T(nil), arr...)
	for i := len(a) - 1; i > 0; i-- {
		j := int(rand() * float64(i+1))
		a[i], a[j] = a[j], a[i]
	}
	return a
}
