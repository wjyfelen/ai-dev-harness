package testkit

import (
	"encoding/json"
	"sort"
)

// MRCreateGitHub / MRCreateGitLab 是「提 MR」命令的两种目标主机形态。
const (
	MRCreateGitHub = `curl -X POST --data-urlencode "source_branch=feat/x" --data-urlencode "description=x Review-Found: 1" https://github.com/api/v4/projects/a%2Fb/merge_requests`
	MRCreateGitLab = `curl -X POST --data-urlencode "source_branch=feat/x" --data-urlencode "description=x Review-Found: 1" https://gitlab.example.com/api/v4/projects/a%2Fb/merge_requests`
)

// Payloads 是标准载荷集（名字 → stdin 原文）：覆盖每个注册形态的 事件:matcher 至少一条
// （PreToolUse:Bash|Edit|Write、PostToolUse:Bash|Edit|Write|Read|Grep|mcp__*、SessionStart、
// Stop 含 stop_hook_active:true），外加阳性对照用的两条（裸 git push、发往 GitLab 主机的提 MR）。
// 新增事件形态时在这里补一条。
func (fx *Fixture) Payloads() map[string][]byte {
	base := map[string]any{"session_id": "s1", "transcript_path": fx.Transcript, "cwd": fx.Repo}
	pre := func(tool string, in map[string]any) map[string]any {
		return merge(base, map[string]any{"hook_event_name": "PreToolUse", "tool_name": tool, "tool_input": in})
	}
	post := func(tool string, in map[string]any) map[string]any {
		return merge(base, map[string]any{"hook_event_name": "PostToolUse", "tool_name": tool, "tool_input": in,
			"tool_response": map[string]any{}})
	}
	bash := func(c string) map[string]any { return map[string]any{"command": c} }
	edit := map[string]any{"file_path": fx.GoFile, "old_string": "return 0", "new_string": "log.Printf(\"%s\", email)\n\treturn 0"}
	write := map[string]any{"file_path": fx.GoFile, "content": "package x\n\nfunc G(email string) { log.Printf(\"%s\", email) }\n"}
	m := map[string]map[string]any{
		"pre-bash-commit":           pre("Bash", bash("git commit -m x")),
		"pre-bash-push-main":        pre("Bash", bash("git push origin main")),
		"pre-bash-mr-create":        pre("Bash", bash(MRCreateGitHub)),
		"pre-bash-mr-create-gitlab": pre("Bash", bash(MRCreateGitLab)),
		"pre-bash-ls":               pre("Bash", bash("ls -la")),
		"pre-edit-go":               pre("Edit", edit),
		"pre-write-go":              pre("Write", write),
		"post-edit-go":              post("Edit", map[string]any{"file_path": fx.GoFile}),
		"post-write-go":             post("Write", map[string]any{"file_path": fx.GoFile, "content": "x"}),
		"post-bash-push-main":       post("Bash", bash("git push origin main")),
		"post-bash-push-bare":       post("Bash", bash("git push")),
		"post-bash-ls":              post("Bash", bash("ls")),
		"post-read-go":              post("Read", map[string]any{"file_path": fx.GoFile}),
		"post-grep":                 post("Grep", map[string]any{"pattern": "switch", "path": fx.Repo}),
		"post-mcp-logs":             post("mcp__example__query_logs", map[string]any{"q": "x"}),
		"session-start":             merge(base, map[string]any{"hook_event_name": "SessionStart", "source": "startup"}),
		"stop":                      merge(base, map[string]any{"hook_event_name": "Stop", "stop_hook_active": false}),
		"stop-active":               merge(base, map[string]any{"hook_event_name": "Stop", "stop_hook_active": true}),
	}
	out := make(map[string][]byte, len(m))
	for k, v := range m {
		b, _ := json.Marshal(v)
		out[k] = b
	}
	return out
}

// PayloadNames 是标准载荷名（排序，便于稳定遍历）。
func (fx *Fixture) PayloadNames() []string {
	p := fx.Payloads()
	names := make([]string, 0, len(p))
	for k := range p {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

func merge(a, b map[string]any) map[string]any {
	out := make(map[string]any, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}
