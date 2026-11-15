// Package skills_registry_check 是「skill 的登记不许和目录本身漂」的门。
//
// 🔴 为什么要这个门：同一份 skill 名单散在好几处（安装器名单、skills/README.md 的表、README.md 散文、全景页），
// 名单漏一个 = 钩子少检查一个，而「漏检」与「检查通过」在输出上完全不可分。本门按名字逐个双向比对，不靠数字。
//
//	① 主判据：skills/<name>/SKILL.md 的 <name> 集合 == skills/README.md「## 现有 skill」小节表格里的名字集合（双向）
//	② 保险（枚举式）：正文里「N 个协议 skill」这类数字、README 的「现有 N 个：`a`、`b`」、docs/*.html 的逐个列名行，
//	   都要与实测一致（含「整片过期、一个都对不上」）
//
// 「skills/ 与 skills/README.md 都不存在」才是没有 skill、放行；任一存在却一个 SKILL.md 都读不到 → 红（读不到 ≠ 没有）。
//
// 用法：harness check skills-registry-check [仓根，默认 .]。退出码：0 干净 / 1 登记漂了 / 2 工具自己坏了。
package skills_registry_check

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

// Name 是门名。
const Name = "skills-registry-check"

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "skills/ 目录与各处 skill 登记逐名一致",
		Status: registry.Implemented, Run: run})
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func isDir(p string) bool { fi, err := os.Stat(p); return err == nil && fi.IsDir() }

// Actual 是 skills/*/SKILL.md 的 <name> 集合（与 Python glob 一致：不含点开头的隐藏目录）。
func Actual(repo string) map[string]bool {
	out := map[string]bool{}
	ms, _ := filepath.Glob(filepath.Join(repo, "skills", "*", "SKILL.md"))
	for _, p := range ms {
		if n := filepath.Base(filepath.Dir(p)); !strings.HasPrefix(n, ".") {
			out[n] = true
		}
	}
	return out
}

// regState 是登记表的读取结果。
type regState int

const (
	regOK regState = iota
	regMissing
	regNoAnchor
)

// Registered 读 skills/README.md「## 现有 skill」小节表格里登记了哪几个。
func Registered(repo string) (map[string]bool, regState, error) {
	b, err := os.ReadFile(filepath.Join(repo, "skills", "README.md"))
	if os.IsNotExist(err) {
		return nil, regMissing, nil
	}
	if err != nil {
		return nil, regOK, err
	}
	names, inside, seen := map[string]bool{}, false, false
	for _, line := range strings.SplitAfter(string(b), "\n") {
		if strings.HasPrefix(line, "## ") {
			inside = strings.HasPrefix(line, "## 现有 skill")
			seen = seen || inside
			continue
		}
		if m := rowRe.FindStringSubmatch(line); inside && m != nil {
			names[m[1]] = true
		}
	}
	if !seen {
		return nil, regNoAnchor, nil // 锚点本身没了 —— 与「表是空的」必须分开报
	}
	return names, regOK, nil
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func minus(a, b map[string]bool) []string {
	var out []string
	for _, k := range sortedKeys(a) {
		if !b[k] {
			out = append(out, k)
		}
	}
	return out
}

func intersects(a, b map[string]bool) bool {
	for k := range a {
		if b[k] {
			return true
		}
	}
	return false
}

// presence 处理「没有 SKILL.md」的两种情形：真没有（放行）/ 读不到（红）。
func presence(repo string) []string {
	hasDir, hasIdx := isDir(filepath.Join(repo, "skills")), exists(filepath.Join(repo, "skills", "README.md"))
	if !hasDir && !hasIdx {
		return nil
	}
	return []string{fmt.Sprintf("skills/ 或 skills/README.md 存在，但一个 skills/*/SKILL.md 都读不到 "+
		"（skills/ 目录=%s，登记表=%s）—— 这是「读不到」不是「没有」，不放行", pyBool(hasDir), pyBool(hasIdx))}
}

func pyBool(b bool) string {
	if b {
		return "True"
	}
	return "False"
}

// Check 返回全部问题（空 = 一致）；error = 工具自己读不了文件。
func Check(repo string) ([]string, error) {
	a := Actual(repo)
	if len(a) == 0 {
		return presence(repo), nil
	}
	r, st, err := Registered(repo)
	switch {
	case err != nil:
		return nil, err
	case st == regMissing:
		return []string{"skills/ 下有 SKILL.md，但没有 skills/README.md —— 登记表本身不存在"}, nil
	case st == regNoAnchor:
		return []string{"skills/README.md 里找不到「## 现有 skill」小节 —— " +
			"判据的锚点被改名了，本门这一轮不成立（不是\"全都没登记\"）"}, nil
	default:
		// 登记表在、锚点在：逐名比对
	}
	var probs []string
	for _, miss := range minus(a, r) {
		probs = append(probs, "skills/"+miss+"/ 存在，但 skills/README.md 的「现有 skill」表里没有它 —— 名单漏一个，钩子就少检查一个")
	}
	for _, ghost := range minus(r, a) {
		probs = append(probs, "skills/README.md 登记了 "+ghost+"，但 skills/"+ghost+"/SKILL.md 不存在")
	}
	more, err := enumerations(repo, a)
	return append(probs, more...), err
}

// enumerations 是判据 ② 的三类：计数、README 枚举、HTML 枚举。
func enumerations(repo string, a map[string]bool) ([]string, error) {
	var probs []string
	cs, err := countClaims(repo, len(a))
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		probs = append(probs, fmt.Sprintf("%s:%d 写着 %s 个 skill，实测 %d 个", c.file, c.line, c.msg, len(a)))
	}
	for _, fn := range []func(string, map[string]bool) ([]finding, error){proseRegistry, htmlRegistry} {
		fs, err := fn(repo, a)
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			probs = append(probs, fmt.Sprintf("%s:%d %s", f.file, f.line, f.msg))
		}
	}
	return probs, nil
}

func run(e *registry.Env) int {
	repo := "."
	for _, a := range e.Args {
		if a != "" && !strings.HasPrefix(a, "-") {
			repo = a
			break
		}
	}
	probs, err := Check(repo)
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 skills-registry-check 读不了文件（工具没跑成，不是通过）：%v\n", err)
		return 2
	}
	if len(probs) == 0 {
		fmt.Fprintln(e.Stdout, "✅ skill 登记与目录一致")
		return 0
	}
	fmt.Fprintln(e.Stdout, "🔴 skill 登记与目录不一致：")
	for _, p := range probs {
		fmt.Fprintln(e.Stdout, "  - "+p)
	}
	fmt.Fprintln(e.Stdout, "\n判据：skills/<name>/SKILL.md 的集合 == skills/README.md「现有 skill」表的集合，"+
		"且正文里的 skill 计数与实测相等。")
	return 1
}
