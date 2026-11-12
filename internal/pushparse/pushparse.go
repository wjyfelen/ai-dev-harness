// Package pushparse 从 shell 命令里解析「git push 推的是哪些远端分支」。
// 多个钩子共用，别各写一份。
//
// 单独成库的理由：解析错时调用方都是**静默放行**，三类形状必须统一钉住：
//   - 尾部重定向 `git push origin HEAD:refs/heads/x 2>&1 | tail -1` → 不能把 `2>&1` 当分支
//   - 取值型旗标 `git push -o merge_request.create origin x` → 不能把 `-o` 或它的值当分支
//   - `HEAD:refs/heads/x` → 取右半边，不能当成「没指定分支」
//
// push 命令带重定向是常态，所以夹具必须用这种形态，干净样本测不出问题。
// 只解析，不执行；认不出来返回空，由调用方 fail-open。
package pushparse

import (
	"regexp"
	"strings"
)

// ValueFlags 是后面紧跟一个「值」的旗标（`--force-with-lease` 的值只能用 `=` 连写，不在此列）。
var ValueFlags = map[string]bool{"-o": true, "--push-option": true, "--repo": true, "--receive-pack": true, "--exec": true}

var (
	pushSegRe   = regexp.MustCompile(`^\s*\(*\s*(?:\w+=(?:"[^"]*"|'[^']*'|\S+)\s+)*git\s+(?:-C\s+\S+\s+)?push\b`)
	redirRe     = regexp.MustCompile(`^(?:\d*>>?|\d*<|&>>?)`)
	redirBareRe = regexp.MustCompile(`^(?:\d*>>?|\d*<|&>>?)$`)
	closeParen  = regexp.MustCompile(`^\)+$`)
	quoteEnds   = regexp.MustCompile(`^['"]|['"]$`)
)

// Segments 把命令按 shell 分隔符切段：换行、`;`、`&&`、`||`、`|`（`|&` 与 `2>&1` 里的单个 & 不切）。
// 等价于按正则 `[\n;]|&&|\|\||\|(?!&)` 切（RE2 无断言，显式扫描）。
func Segments(cmd string) []string {
	var out []string
	start := 0
	for i := 0; i < len(cmd); i++ {
		n := sepLen(cmd, i)
		if n == 0 {
			continue
		}
		out = append(out, cmd[start:i])
		i += n - 1
		start = i + 1
	}
	return append(out, cmd[start:])
}

func sepLen(s string, i int) int {
	switch s[i] {
	case '\n', ';':
		return 1
	case '&':
		if i+1 < len(s) && s[i+1] == '&' {
			return 2
		}
	case '|':
		if i+1 < len(s) && s[i+1] == '|' {
			return 2
		}
		if i+1 < len(s) && s[i+1] == '&' {
			return 0
		}
		return 1
	}
	return 0
}

// IsPushSeg 判一段是不是真在执行的 push（锚在段首，`echo "git push"` 不算；`VAR=x git push` 算）。
func IsPushSeg(seg string) bool { return pushSegRe.MatchString(seg) }

// Push 是单个 push 段的解析结果。Branches 为空且 Deletes/Tags 都为 false → 推的是当前分支。
type Push struct {
	Remote   string
	Branches []string // 可能含字面量 "HEAD"，由调用方换成当前分支
	Deletes  bool
	Tags     bool
}

func unquote(t string) string { return quoteEnds.ReplaceAllString(t, "") }

// ParseSeg 解析单个 push 段。
func ParseSeg(seg string) Push {
	var res Push
	toks := strings.Fields(strings.TrimLeft(strings.TrimSpace(seg), "("))
	i := indexOf(toks, "push")
	if i < 0 {
		return res
	}
	pos := positionals(toks[i+1:], &res)
	if len(pos) == 0 {
		return res
	}
	res.Remote = pos[0]
	for _, spec := range pos[1:] {
		addRefspec(&res, strings.TrimPrefix(spec, "+"))
	}
	return res
}

func indexOf(toks []string, want string) int {
	for i, t := range toks {
		if t == want {
			return i
		}
	}
	return -1
}

// positionals 跳过重定向、旗标（及取值型旗标的值）、右括号，收集位置参数；顺带记 --delete / --tags。
func positionals(toks []string, res *Push) []string {
	var pos []string
	for k := 0; k < len(toks); k++ {
		t := toks[k]
		if skip, isOpt := option(t, res); isOpt {
			if skip && k+1 < len(toks) {
				k++ // 分离式重定向的目标 / 取值型旗标的值
			}
			continue
		}
		pos = append(pos, unquote(strings.TrimRight(t, ")")))
	}
	return pos
}

// option 判一个 token 是不是非位置参数（重定向、右括号、旗标），并顺带记 --delete / --tags。
// skipNext = 下一个 token 是它的值。
func option(t string, res *Push) (skipNext, isOpt bool) {
	switch {
	case redirRe.MatchString(t):
		return redirBareRe.MatchString(t), true
	case closeParen.MatchString(t):
		return false, true
	case t == "--delete" || t == "-d":
		res.Deletes = true
		return false, true
	case t == "--tags":
		res.Tags = true
		return false, true
	case strings.HasPrefix(t, "-"):
		return ValueFlags[t], true
	}
	return false, false
}

func addRefspec(res *Push, spec string) {
	if strings.HasPrefix(spec, ":") {
		res.Deletes = true // 删远端分支
		return
	}
	name := spec
	if strings.Contains(spec, ":") {
		parts := strings.Split(spec, ":")
		name = parts[len(parts)-1] // refspec `src:dst` 推到的是 dst；dst 为空才退回 src
		if name == "" {
			name = parts[0]
		}
	}
	if strings.HasPrefix(name, "refs/tags/") {
		res.Tags = true
		return
	}
	name = strings.TrimPrefix(name, "refs/heads/")
	if name != "" {
		res.Branches = append(res.Branches, name)
	}
}

// PushedBranches 是整条命令里被推送的远端分支名（去重、保序）。`HEAD` 与「没写 refspec」都换成
// currentBranch（为空则丢弃）；删除与 tag 推送不算。
func PushedBranches(cmd, currentBranch string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(b string) {
		if b != "" && !seen[b] {
			seen[b] = true
			out = append(out, b)
		}
	}
	for _, seg := range Segments(cmd) {
		if IsPushSeg(seg) {
			for _, b := range segBranches(ParseSeg(seg), currentBranch) {
				add(b)
			}
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

// segBranches 是单段 push 推到的分支：删除 / tag 不算；没写 refspec 与 HEAD 换成当前分支。
func segBranches(r Push, currentBranch string) []string {
	if r.Deletes || r.Tags {
		return nil
	}
	if len(r.Branches) == 0 {
		return []string{currentBranch}
	}
	out := make([]string, 0, len(r.Branches))
	for _, b := range r.Branches {
		if b == "HEAD" {
			b = currentBranch
		}
		out = append(out, b)
	}
	return out
}
