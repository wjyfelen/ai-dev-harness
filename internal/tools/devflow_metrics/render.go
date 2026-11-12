package devflow_metrics

import (
	"fmt"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Render 是人读报告。
func Render(m Metrics) string {
	L := []string{fmt.Sprintf("# 研发体系健康度 %s（窗口 %s 天）", m.Date, toolutil.FormatNum(m.WindowDays)), ""}
	L = append(L, renderHooks(m.Hooks)...)
	L = append(L, renderReview(m.Review)...)
	L = append(L, renderRules(m)...)
	L = append(L, renderLedger(m.Ledger)...)
	L = append(L, "## 🔴 现在测不了的", "")
	for _, x := range m.NoData {
		L = append(L, "- "+x)
	}
	L = append(L, "", "> 这一节不许用估算填——测不了就写测不了，并写清楚缺什么才能测。")
	return strings.Join(L, "\n")
}

func renderHooks(h *HookStats) []string {
	if h == nil {
		return nil
	}
	L := []string{"## ① 拦住了吗", "",
		fmt.Sprintf("扫了 %d 个会话记录，钩子留痕累计 %d 次，窗口内 %d 次，其中**真拦下 %d 次**。", h.SessionsScanned, h.EventsAllTime, h.EventsInWindow, h.DeniesInWindow), "",
		"| 钩子 | 跑过（含只提醒） | 真拦下 | 涉及会话 |", "|---|---|---|---|"}
	for _, r := range h.rows {
		L = append(L, fmt.Sprintf("| %s | %d | %d | %d |", r.Name, r.Fired, r.Denied, r.Sessions))
	}
	L = append(L, "")
	if h.VerdictMarked > 0 {
		rate := "null"
		if h.FalsePositiveRateLowerBound != nil {
			rate = toolutil.FormatNum(*h.FalsePositiveRateLowerBound)
		}
		L = append(L, fmt.Sprintf("回执：已标注 %d 条（误报 %d）→ **误报率下限 %s%%**（分子只算标注过的，真实值只会更高）。", h.VerdictMarked, h.FalsePositiveMarked, rate), "")
	}
	return L
}

func renderReview(r *ReviewMarks) []string {
	if r == nil || r.WithMark == 0 {
		return nil
	}
	cov := toolutil.FormatNum(r.Coverage)
	rate := fmt.Sprintf("> 逃逸率**不算**：标记覆盖率 %s%% < %s%%。覆盖率不够时，\"没有 Escaped 标记\"分不清是\"真没漏\"还是\"漏了没人记\"。", cov, toolutil.FormatNum(CoverageMin*100))
	if r.Rate != nil {
		rate = fmt.Sprintf("**逃逸率 %s%%** = 漏到线上 ÷（抓到 + 漏到线上）。", toolutil.FormatNum(*r.Rate))
	}
	return []string{"## ③ 产出可信吗", "",
		fmt.Sprintf("窗口内已合 MR %d 个，%d 个带 `Review-Found`（覆盖率 %s%%），合计 review 抓出 **%d** 个问题；`Escaped` 标记 %d 个、漏到线上 %d 个。",
			r.MRs, r.WithMark, cov, r.Total, r.EscapedMarks, r.Escaped),
		rate, ""}
}

func renderRules(m Metrics) []string {
	r := m.Rules
	if r == nil {
		return nil
	}
	L := []string{"## ④ 成本（分母）", "",
		fmt.Sprintf("规范 %d 份（rules+docs；仓内 md 共 %d 份）/ %d 行；钩子 %d 个；工具 %d 个；skill %d 个。口径 `%s`。",
			r.MdFiles, r.AllMd, r.MdLines, r.Hooks, r.Tools, r.Skills, r.Ref)}
	if m.Ratio != nil && m.Ratio.RulesPerBlock != nil {
		L = append(L, fmt.Sprintf("规则/拦截比 **%s** —— %s", toolutil.FormatNum(*m.Ratio.RulesPerBlock), m.Ratio.Note))
	}
	return append(L, "")
}

func renderLedger(l *Ledger) []string {
	if l == nil {
		return nil
	}
	var dist []string
	for _, k := range l.ByExposure.Keys {
		dist = append(dist, fmt.Sprintf("%s %d", k, l.ByExposure.Vals[k]))
	}
	last := "✅ 每个形状要么有机械门、要么写明了做不成门"
	if l.NotMechanized > 0 {
		last = fmt.Sprintf("🔴 **仍未机械化、也没写明做不成门：%d 条** —— 下一批该升档的", l.NotMechanized)
	}
	return []string{"## 台账收敛", "",
		fmt.Sprintf("形状 %d 条（%s）。", l.Patterns, l.File),
		fmt.Sprintf("载体分布：%s；写明「做不成门」%d 条；挂着候选 %d 条。", strings.Join(dist, " / "), l.CannotGate, l.Candidates),
		last, ""}
}
