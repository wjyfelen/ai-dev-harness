package delivery_reachability_guard

import (
	"encoding/json"
	"regexp"

	"github.com/wjyfelen/ai-dev-harness/internal/pushparse"
)

// 逐行解析 transcript，口径：只认首字符是 `{` 的行、只认 `message.content` 数组
// （不像 internal/transcript 那样回落到整行），所以这里不复用那个包。

// contentItems 返回 message.content 数组里的对象元素、role，以及 content 是不是数组。
func contentItems(ln string) ([]map[string]any, string, bool) {
	if ln == "" || ln[0] != '{' {
		return nil, "", false
	}
	var o map[string]any
	if json.Unmarshal([]byte(ln), &o) != nil {
		return nil, "", false
	}
	msg, _ := o["message"].(map[string]any)
	if msg == nil {
		return nil, "", false
	}
	role, _ := msg["role"].(string)
	arr, isArr := msg["content"].([]any)
	var out []map[string]any
	for _, x := range arr {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out, role, isArr
}

type orderedSet struct {
	seen map[string]bool
	list []string
}

func (s *orderedSet) add(v string) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if !s.seen[v] {
		s.seen[v] = true
		s.list = append(s.list, v)
	}
}

// ExtractTouched 是本轮写过的文件路径（Write / Edit / NotebookEdit 的 file_path；同 index-sync-guard 的口径）。
// Bash 里的 heredoc / python 改文件认不出来。
func ExtractTouched(lines []string) []string {
	var s orderedSet
	for _, ln := range lines {
		items, _, _ := contentItems(ln)
		for _, it := range items {
			name, _ := it["name"].(string)
			if it["type"] != "tool_use" || (name != "Write" && name != "Edit" && name != "NotebookEdit") {
				continue
			}
			in, _ := it["input"].(map[string]any)
			if fp, ok := in["file_path"].(string); ok && fp != "" {
				s.add(fp)
			}
		}
	}
	return s.list
}

// ExtractPushedBranches 是本轮 push 过的分支（用于回查 MR 状态）。解析走共用库 internal/pushparse；
// 裸 push / HEAD 推的是当前分支，transcript 里判不出是哪条 → 不猜。
func ExtractPushedBranches(lines []string) []string {
	var s orderedSet
	for _, ln := range lines {
		items, _, _ := contentItems(ln)
		for _, it := range items {
			if it["type"] != "tool_use" || it["name"] != "Bash" {
				continue
			}
			in, _ := it["input"].(map[string]any)
			cmd, _ := in["command"].(string)
			for _, b := range pushparse.PushedBranches(cmd, "") {
				s.add(b)
			}
		}
	}
	return s.list
}

// AlreadyDisclosed：本轮回复里是否已如实交代「还没到位」（最近 40 条 assistant 消息的文字）。
func AlreadyDisclosed(lines []string, pat *regexp.Regexp) bool {
	tail := ""
	for i, n := len(lines)-1, 0; i >= 0 && n < 40; i-- {
		items, role, isArr := contentItems(lines[i])
		if role != "assistant" || !isArr {
			continue
		}
		for _, it := range items {
			if it["type"] == "text" {
				t, _ := it["text"].(string)
				tail += t
			}
		}
		n++
	}
	return pat.MatchString(tail)
}
