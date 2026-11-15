package quality_gate_guard

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
)

func unusableNote(okCy, okDu bool) string {
	var miss []string
	if !okCy {
		miss = append(miss, "gocyclo")
	}
	if !okDu {
		miss = append(miss, "dupl")
	}
	return "配置的 " + strings.Join(miss, " / ") + " 不可执行，quality-gate-guard 本次不判定（不是检查通过）。" +
		"检查 commands.gocyclo / commands.dupl 指向的可执行文件\n"
}

func cxProblem(vs []CxViolation, meta map[string]*CycloRow) string {
	sort.SliceStable(vs, func(i, j int) bool {
		if vs[i].Cx != vs[j].Cx {
			return vs[i].Cx > vs[j].Cx
		}
		return vs[i].Name < vs[j].Name
	})
	lines := make([]string, len(vs))
	for i, v := range vs {
		where := v.Name
		if m := meta[v.Name]; m != nil {
			where = m.Full + "  " + m.File + ":" + strconv.Itoa(m.Line)
		}
		if v.Kind == "new" {
			lines[i] = fmt.Sprintf("      新增  %3d  %s", v.Cx, where)
		} else {
			lines[i] = fmt.Sprintf("      变糟  %d → %d  %s", v.BaseCx, v.Cx, where)
		}
	}
	return "**① 圈复杂度**（go-style §0.1 两个口径）：\n\n" + strings.Join(lines, "\n") + "\n\n" +
		"- 标「新增」的是本次新写的函数，绝对门槛 ≤ " + strconv.Itoa(CxLimit) + "：拆子函数 / 循环体抽 helper / 早返回降嵌套。\n" +
		"- 标「变糟」的是既有函数被你改复杂了：**不要求你把它降到 " + strconv.Itoa(CxLimit) + "**（那是另一个需求的事），\n" +
		"  只要求别往上加——把新分支挪进一个子函数即可。\n\n" +
		"**存量、你没碰的一律不在这里**，所以别顺手去改别的函数，那是越界 diff（always-on §3）。\n" +
		"确有理由（如整个函数就是一张大 switch 分派表）→ 在代码里写明为何保留，\n" +
		"然后 `SKIP_QUALITY_GATE=1` 放行并跟用户说明。"
}

func orName(v, name string) string {
	if v == "" {
		return name
	}
	return v
}

func incProblem(ratio float64, changedTotal, dupInChanged int, repo string, c *config.Config) string {
	return fmt.Sprintf("**② 增量重复率 %.2f%%** 超标（go-style §0：< %g%%）——\n", ratio*100, DupRatioLimit*100) +
		fmt.Sprintf("本次 %d 个改动行里有 %d 行落在重复块内。\n\n", changedTotal, dupInChanged) +
		"先跑这个看是哪几块，再抽公共函数：\n" +
		"      cd " + repo + " && " + orName(c.Cmd("dupl"), "dupl") + " -threshold " + DupThreshold + " -plumbing $(" +
		orName(c.Cmd("git"), "git") + " diff --name-only " + base + " -- '*.go' | grep -v '_test\\.go$')\n\n" +
		"抽之前先查仓里有没有现成惯例包（go-style §0.4 末条）——手写一个通用小工具\n" +
		"常常是既有惯例的重复实现，那样重复率没降，只是从一个文件搬到另一个文件。"
}

func ratchetProblem(baseRatio, nowRatio float64) string {
	return "**③ 工程棘轮被拉低**（go-style §0.1：重复率只进不退）——\n" +
		fmt.Sprintf("这批文件的整体重复率 %.2f%% → **%.2f%%**，被你顶高了。\n\n", baseRatio*100, nowRatio*100) +
		"注意这一栏**不要求你把存量降到 3%**，只要求别把它往上推。\n" +
		"常见成因：把一段已有逻辑复制到第二处，而不是抽出来共用。"
}

// Reason 是 deny 文案。
func Reason(problems []string) string {
	return fmt.Sprintf("🔴 go-style §0 质量门槛没过（%d 项）。这两个口径都要过：\n", len(problems)) +
		"增量按**本次碰过的函数/改动行**量，棘轮按**包/文件整体前后比**量（§0.1~0.3）。\n\n" +
		strings.Join(problems, "\n\n") + "\n\n" +
		"为什么拦在 commit：这条规则的触发时机是「要交代码」那一刻，而那一刻没有其他机械事件。\n\n" +
		"判据：docs/code/go-style.md §0.1~0.4；rules/always-on.md §0.5「抬下限」"
}
