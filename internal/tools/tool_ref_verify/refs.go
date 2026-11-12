package tool_ref_verify

import "strings"

// RE2 没有 lookahead / lookbehind。两条带断言的正则在这里改成显式扫描：
//
//	PATH_RE = /tools\/[A-Za-z0-9/_.-]+\.js(?![A-Za-z0-9])/g
//	BARE_RE = /(?<![A-Za-z0-9/_.-])(?:<dir>|…)\/[A-Za-z0-9/_.-]+\.js(?![A-Za-z0-9])/g
//
// 语义对齐回溯匹配：每个起点上，字符类贪婪吃到底，再从右往左找第一个「.js 且后一字符不是字母数字」
// 的位置（回溯匹配找到的正是它）；找不到 → 这个起点不成立，换下一个起点；找到 → 从匹配末尾继续扫。

func inPathClass(b byte) bool {
	return isAlnum(b) || b == '/' || b == '_' || b == '.' || b == '-'
}

func isAlnum(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// tailAt 在 s[start:] 上匹配 `[A-Za-z0-9/_.-]+\.js(?![A-Za-z0-9])`，返回匹配末尾（不含）；不成立 → -1。
func tailAt(s string, start int) int {
	end := start
	for end < len(s) && inPathClass(s[end]) {
		end++
	}
	// 贪婪回溯：p 是 `.js` 的末尾，`.js` 前至少要有一个字符类字符
	for p := end; p-4 >= start; p-- {
		if s[p-3:p] != ".js" {
			continue
		}
		if p < len(s) && isAlnum(s[p]) {
			continue
		}
		return p
	}
	return -1
}

// findRefs 找全部 `<prefix>…\.js` 引用。leftBoundary 为真时起点前一字符不能是路径字符（BARE_RE 的 lookbehind）。
// prefixes 按顺序试（交替分支的顺序）。
func findRefs(s string, prefixes []string, leftBoundary bool) []string {
	var out []string
	for i := 0; i < len(s); {
		end := matchAt(s, i, prefixes, leftBoundary)
		if end < 0 {
			i++
			continue
		}
		out = append(out, s[i:end])
		i = end
	}
	return out
}

func matchAt(s string, i int, prefixes []string, leftBoundary bool) int {
	if leftBoundary && i > 0 && inPathClass(s[i-1]) {
		return -1
	}
	for _, p := range prefixes {
		if strings.HasPrefix(s[i:], p) {
			if end := tailAt(s, i+len(p)); end >= 0 {
				return end
			}
		}
	}
	return -1
}

// pathRefs 是 PATH_RE 的匹配（`tools/…\.js`，词尾必须有边界：`x.default.json` 不能被截成 `.js`）。
func pathRefs(line string) []string { return findRefs(line, []string{"tools/"}, false) }

// bareDirs 解析 bareToolDirs：只收 [A-Za-z0-9_-]+ 的目录名；空 = 判据 5 关闭。
func bareDirs(list []string) []string {
	var out []string
	for _, x := range list {
		x = strings.TrimSpace(x)
		if x != "" && strings.Trim(x, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-") == "" {
			out = append(out, x+"/")
		}
	}
	return out
}

// bareRefs 是 BARE_RE 的匹配。dirs 为空 → nil。
func bareRefs(line string, dirs []string) []string {
	if len(dirs) == 0 {
		return nil
	}
	return findRefs(line, dirs, true)
}
