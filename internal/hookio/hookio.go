// Package hookio 是 Claude Code 钩子的载荷结构、输出协议与会话状态工具。
//
// 输出协议（由 internal/hookrun 落到 stdout / stderr / 退出码）：
//
//	Pass          零输出 exit 0（放行 / 不适用 / 能力关闭 / 出错 fail-open）
//	Deny          PreToolUse：stdout 写 hookSpecificOutput.permissionDecision=deny 的 JSON，exit 0
//	Block         stderr 写正文，exit 2（Stop 拦收尾 / PostToolUse 提醒：动作已执行，把判据推进上下文）
//	Note          stderr 写正文，exit 0（记录档：只在详细输出里可见，不进模型上下文）
//	SystemMessage stdout 写 {"systemMessage": …}，exit 0
package hookio

import (
	"encoding/json"
)

// Payload 是钩子从 stdin 收到的载荷。未知字段保存在 Raw 里。
type Payload struct {
	SessionID      string          `json:"session_id"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	HookEventName  string          `json:"hook_event_name"`
	ToolName       string          `json:"tool_name"`
	ToolInput      map[string]any  `json:"tool_input"`
	ToolResponse   json.RawMessage `json:"tool_response"`
	StopHookActive bool            `json:"stop_hook_active"`
	Source         string          `json:"source"`
	Prompt         string          `json:"prompt"`
	Raw            map[string]any  `json:"-"`
}

// Parse 解析载荷。解析失败返回 error，调用方一律 fail-open（放行）。
func Parse(b []byte) (*Payload, error) {
	var p Payload
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	_ = json.Unmarshal(b, &p.Raw)
	return &p, nil
}

// Input 取 tool_input 里的字符串字段；不存在或不是字符串 → ""。
func (p *Payload) Input(key string) string {
	if p == nil || p.ToolInput == nil {
		return ""
	}
	s, _ := p.ToolInput[key].(string)
	return s
}

// Command 是 Bash 工具的 tool_input.command。
func (p *Payload) Command() string { return p.Input("command") }

// FilePath 是 Edit / Write / Read 的 tool_input.file_path。
func (p *Payload) FilePath() string { return p.Input("file_path") }

// Kind 是钩子输出的档位。
type Kind int

// 输出档位，见包注释。
const (
	KindPass Kind = iota
	KindDeny
	KindBlock
	KindNote
	KindSystemMessage
)

// Result 是钩子的判定结果；由 hookrun 统一落成协议输出。
type Result struct {
	Kind    Kind
	Message string
}

// Pass 放行：零输出 exit 0。
func Pass() Result { return Result{} }

// Deny 拦下 PreToolUse 的这次工具调用。在非 PreToolUse 事件上 hookrun 会按 Block 落地。
func Deny(reason string) Result { return Result{Kind: KindDeny, Message: reason} }

// Block 是 stderr + exit 2。
func Block(msg string) Result { return Result{Kind: KindBlock, Message: msg} }

// Note 是 stderr + exit 0。
func Note(msg string) Result { return Result{Kind: KindNote, Message: msg} }

// SystemMessage 是 stdout {"systemMessage": msg} + exit 0。
func SystemMessage(msg string) Result { return Result{Kind: KindSystemMessage, Message: msg} }

// IsPass 表示零输出。
func (r Result) IsPass() bool { return r.Kind == KindPass }

// DenyJSON 是 PreToolUse deny 的 stdout 内容。
func DenyJSON(event, reason string) []byte {
	if event == "" {
		event = "PreToolUse"
	}
	b, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            event,
			"permissionDecision":       "deny",
			"permissionDecisionReason": reason,
		},
	})
	return b
}

// SystemMessageJSON 是 systemMessage 的 stdout 内容。
func SystemMessageJSON(msg string) []byte {
	b, _ := json.Marshal(map[string]any{"systemMessage": msg})
	return b
}
