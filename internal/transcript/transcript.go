// Package transcript 读 Claude Code 的会话记录（jsonl，一行一个 JSON）。多个钩子共用，别各写一份。
//
// 读不到 / 某行解析失败一律跳过（fail-open）。只读，不改文件。
package transcript

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
)

// Turn 是一条有文字的 user / assistant 消息。
type Turn struct {
	Role string // "user" | "assistant"
	Text string // content 为数组时：字符串元素原样、对象元素取 .text，以换行拼接
}

const maxLine = 64 << 20

// Lines 返回每一行解析出的 JSON 对象（解析失败的行跳过）。
func Lines(path string) []map[string]any {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), maxLine)
	var out []map[string]any
	for sc.Scan() {
		ln := strings.TrimSpace(sc.Text())
		if ln == "" {
			continue
		}
		var o map[string]any
		if json.Unmarshal([]byte(ln), &o) == nil && o != nil {
			out = append(out, o)
		}
	}
	return out
}

// Message 取一行里的 message 对象（没有则视整行为 message）。
func Message(o map[string]any) map[string]any {
	if m, ok := o["message"].(map[string]any); ok {
		return m
	}
	return o
}

// Role 是 message.role，没有则回落行的 type。
func Role(o map[string]any) string {
	if r, _ := Message(o)["role"].(string); r != "" {
		return r
	}
	t, _ := o["type"].(string)
	return t
}

// ContentText 把 message.content 拍成文字（数组：字符串原样、对象取 .text，换行拼接）。
func ContentText(o map[string]any) string {
	switch c := Message(o)["content"].(type) {
	case string:
		return c
	case []any:
		parts := make([]string, 0, len(c))
		for _, x := range c {
			parts = append(parts, itemText(x))
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func itemText(x any) string {
	if s, ok := x.(string); ok {
		return s
	}
	if m, ok := x.(map[string]any); ok {
		s, _ := m["text"].(string)
		return s
	}
	return ""
}

// TextTurns 是按时间序的 user / assistant 文字消息（空文字的跳过）。
func TextTurns(path string) []Turn {
	var out []Turn
	for _, o := range Lines(path) {
		role := Role(o)
		if role != "user" && role != "assistant" {
			continue
		}
		if txt := ContentText(o); strings.TrimSpace(txt) != "" {
			out = append(out, Turn{Role: role, Text: txt})
		}
	}
	return out
}
