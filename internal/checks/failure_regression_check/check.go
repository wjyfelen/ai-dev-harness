// Package failure_regression_check 是「台账声称『已机械化』的失效形状，接住件还活着吗」的回归门。
//
// 🔴 判据来源：rules/always-on.md §0.5（同一形状第二次→升级成机械门）/ §0.6（落地的东西可达，
// 否则从落地那一刻就等于没做）。要防的是：**已经机械化掉的失效，会不会因为后来某个改动又悄悄漏回去**。
// 台账里每个写成「已由钩子 / CI 门接住」的名字，都是在声称「这条失效已经被它机械化」。
// 接住件一旦被删 / 改名 / 退回占位，台账的「已做成」就静默退化成死声明。
//
// 「接住件」= **注册表里的已实现项**，只认注册名本身：钩子 `x` → 注册表里已实现的钩子 x，
// CI 门 `x` → 注册表里已实现的门 x。占位（未实现）不算活着：它永远放行 / exit 2，接不住任何东西。
// 台账里写的名字必须就是注册名（`harness list` 能查到）；改名 / 合并后台账要跟着改，否则本门判红。
//
// 台账：docs/process/failure-mode-patterns.md（形状库兼升级账本），只认这一份。声称来自主表
// （`| S<n> | 形状 | 判据 | 主要载体 |`）的「主要载体」列：`钩子 ` 后的反引号名字 → 钩子，
// `CI 门 ` 后的 → 门（顿号连写的名字都归前面那个类型）。「钩子候选」「门候选」是还没做的，不算声称。
//
// 退出码：0 干净 / 1 命中（有声称的接住件缺失）
// / 2 工具自己坏了（含「台账在、但主表认不出来或载体抽取为 0」的格式脱钩失明）。
// 台账文件不存在时：打印「⏭ SKIP」与原因、exit 0 —— 这是「不适用」，不是「通过」，输出里明说。
// 用法：harness check failure-regression-check [仓根，默认 .]
package failure_regression_check

import (
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "failure-regression-check"

// LedgerRel 是台账相对仓根的路径。
const LedgerRel = "docs/process/failure-mode-patterns.md"

var (
	rowRe     = regexp.MustCompile(`^\|[[:space:]]*S[0-9]+[[:space:]]*\|`)
	nameRe    = regexp.MustCompile("`([A-Za-z0-9._-]+)`")
	claimHint = regexp.MustCompile("(钩子|CI 门) *`")
	candRe    = regexp.MustCompile(`钩子候选|门候选`)
)

func init() {
	registry.RegisterCheck(registry.Check{
		Name: Name, Summary: "台账声称已落地的钩子 / CI 门在注册表里仍是已实现项", Status: registry.Implemented, Run: run,
	})
}

// Claim 是一条「已落地」声称。Kind 是 hooks / ci，Name 是注册名。
type Claim struct {
	Kind, Name string
}

// Label 是给人看的写法：「钩子 x」/「门 x」。
func (c Claim) Label() string { return kindLabel(c.Kind) + " " + c.Name }

// Alive 判一个接住件是不是活着（注册表里有、且已实现）。测试注入假实现。
type Alive func(kind, name string) (ok bool, why string)

// RegistryAlive 是生产实现：查注册表。
func RegistryAlive(kind, name string) (bool, string) {
	if kind == "hooks" {
		h, ok := registry.LookupHook(name)
		return aliveStatus(ok, ok && h.Status == registry.Implemented)
	}
	c, ok := registry.LookupCheck(name)
	return aliveStatus(ok, ok && c.Status == registry.Implemented)
}

func aliveStatus(found, implemented bool) (bool, string) {
	switch {
	case !found:
		return false, "注册表里没有"
	case !implemented:
		return false, "仍是占位（未实现）"
	}
	return true, "已实现"
}

// TableClaims 从主表「主要载体」列（按 `|` 切的第 5 段）抽声称。
func TableClaims(lines []string) []Claim {
	var out []Claim
	for _, ln := range lines {
		if !rowRe.MatchString(ln) {
			continue
		}
		f := strings.Split(ln, "|")
		if len(f) < 5 {
			continue
		}
		out = append(out, cellClaims(f[4])...)
	}
	return out
}

// cellClaims：候选 → 断开；`CI 门` → ci；`钩子` → hooks；之后的反引号名字都归当前类型。
func cellClaims(cell string) []Claim {
	cell = candRe.ReplaceAllString(cell, "\x01NONE\x01")
	cell = strings.ReplaceAll(cell, "CI 门", "\x01ci\x01")
	cell = strings.ReplaceAll(cell, "钩子", "\x01hooks\x01")
	var out []Claim
	kind := ""
	for _, seg := range strings.Split(cell, "\x01") {
		switch seg {
		case "NONE":
			kind = ""
			continue
		case "ci", "hooks":
			kind = seg
			continue
		}
		if kind == "" {
			continue
		}
		for _, m := range nameRe.FindAllStringSubmatch(seg, -1) {
			out = append(out, Claim{Kind: kind, Name: m[1]})
		}
	}
	return out
}

func anyRow(re *regexp.Regexp, lines []string) bool {
	for _, ln := range lines {
		if rowRe.MatchString(ln) && re.MatchString(ln) {
			return true
		}
	}
	return false
}

func countRows(lines []string) int {
	n := 0
	for _, ln := range lines {
		if rowRe.MatchString(ln) {
			n++
		}
	}
	return n
}

// uniq 按 Kind+Name 去重、排序。
func uniq(cs []Claim) []Claim {
	seen := map[string]Claim{}
	for _, c := range cs {
		seen[c.Label()] = c
	}
	out := make([]Claim, 0, len(seen))
	for _, c := range seen {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label() < out[j].Label() })
	return out
}

// Scan 对仓根 root 对账，输出写到 w。返回退出码。
func Scan(root string, alive Alive, w io.Writer) int {
	b, err := os.ReadFile(root + "/" + LedgerRel)
	if err != nil {
		fmt.Fprintf(w, "⏭ SKIP failure-regression：本仓没有 %s，没有可对账的声称——本门未检查任何东西（不是通过）\n", LedgerRel)
		return 0
	}
	lines := strings.Split(string(b), "\n")
	rows := countRows(lines)
	if rows == 0 {
		fmt.Fprintf(w, "🔴 failure-regression：%s 里认不出主表行（| S<n> | 形状 | 判据 | 主要载体 |）——格式与本门脱钩，本门已失明\n", LedgerRel)
		return 2
	}
	claims := uniq(TableClaims(lines))
	if len(claims) == 0 && anyRow(claimHint, lines) {
		fmt.Fprintln(w, "🔴 failure-regression：主表载体列写了「钩子 / CI 门 + 名字」，却抽出 0 个——抽取与台账格式脱钩，本门已失明")
		return 2
	}
	if len(claims) == 0 {
		fmt.Fprintf(w, "⏭ SKIP failure-regression：主表 %d 行都没有声称已落地的钩子 / CI 门（全是每轮注入 / 候选）——没有可对账的东西\n", rows)
		return 0
	}
	return verdict(lines, rows, claims, alive, w)
}

func lineOf(lines []string, s string) string {
	for i, ln := range lines {
		if strings.Contains(ln, s) {
			return fmt.Sprint(i + 1)
		}
	}
	return ""
}

func verdict(lines []string, rows int, claims []Claim, alive Alive, w io.Writer) int {
	bad := 0
	for _, c := range claims {
		ok, why := alive(c.Kind, c.Name)
		if ok {
			continue
		}
		fmt.Fprintf(w, "🔴 台账第 %s 行声称已落地的接住件「%s」没有活着的实现（%s）—— 这条失效的机械门已经悄悄失效\n",
			lineOf(lines, "`"+c.Name+"`"), c.Label(), why)
		bad++
	}
	if bad == 0 {
		fmt.Fprintf(w, "✅ failure-regression：主表 %d 行，%d 个声称已落地的接住件都还活着\n", rows, len(claims))
		return 0
	}
	fmt.Fprintln(w, "")
	fmt.Fprintf(w, "🔴 failure-regression：%d 处台账声称的接住件缺失——机械门坏了。判据见 rules/always-on.md §0.6。\n", bad)
	return 1
}

func kindLabel(kind string) string {
	if kind == "ci" {
		return "门"
	}
	return "钩子"
}

func run(e *registry.Env) int {
	root := "."
	if len(e.Args) > 0 {
		root = e.Args[0]
	}
	return Scan(root, RegistryAlive, e.Stdout)
}
