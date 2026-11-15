package agent_eval

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Case 是一道黄金题：提问 + 期望行为（自然语言真源）+ 由它编译出的断言。
type Case struct {
	ID               string      `json:"id"`
	AgentID          string      `json:"agent_id"`
	Question         string      `json:"question"`
	ExpectedBehavior string      `json:"expected_behavior"`
	Assertions       []Assertion `json:"assertions"`
	JudgedBy         string      `json:"judged_by"`
}

// Suite 是一个 agent 的全部黄金题。
type Suite struct {
	ID      string
	AgentID string
	Cases   []Case
}

func jsonFiles(root string) ([]string, error) {
	fi, err := os.Stat(root)
	if err != nil {
		return nil, toolErr("路径不存在：%s", root)
	}
	if !fi.IsDir() {
		return []string{root}, nil
	}
	var out []string
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".json") {
			out = append(out, p)
		}
		return err
	})
	sort.Strings(out)
	return out, err
}

func readJSON(file string, v any) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return toolErr("读不了 %s：%v", file, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return toolErr("不是合法 JSON：%s（%v）", file, err)
	}
	return nil
}

// validateCase 拦两类题：缺了就跑不对的（必填字段），以及跑了也不会失败的（没有断言、空转断言）。
func validateCase(c Case, file string) error {
	fields := map[string]string{"id": c.ID, "agent_id": c.AgentID, "question": c.Question, "expected_behavior": c.ExpectedBehavior}
	for name, v := range fields {
		if strings.TrimSpace(v) == "" {
			return toolErr("%s 缺少字段 %s", file, name)
		}
	}
	if len(c.Assertions) == 0 {
		return toolErr("%s 的 assertions 为空——没有断言的黄金题等于没有评测", file)
	}
	if c.JudgedBy != "" && c.JudgedBy != "deterministic" {
		return toolErr("%s：只支持 judged_by=deterministic，收到 %s", file, c.JudgedBy)
	}
	seen := map[string]bool{}
	for _, a := range c.Assertions {
		if a.ID == "" || seen[a.ID] {
			return toolErr("%s：断言 id 缺失或重复（%q）", file, a.ID)
		}
		seen[a.ID] = true
		if err := ValidateParams(a, file+" 断言 "+a.ID); err != nil {
			return err
		}
	}
	return nil
}

// LoadSuite 读一个目录（或单个文件）里的全部黄金题。空套件是工具坏了：黄金集还没有题，不许当通过。
func LoadSuite(path string) (Suite, error) {
	files, err := jsonFiles(path)
	if err != nil {
		return Suite{}, err
	}
	if len(files) == 0 {
		return Suite{}, toolErr("suite 为空：%s 下没有用例——黄金集还没有题，不许当通过", path)
	}
	s := Suite{ID: filepath.ToSlash(path)}
	ids := map[string]bool{}
	for _, f := range files {
		var c Case
		if err := readJSON(f, &c); err != nil {
			return Suite{}, err
		}
		if err := validateCase(c, f); err != nil {
			return Suite{}, err
		}
		if ids[c.ID] || (s.AgentID != "" && c.AgentID != s.AgentID) {
			return Suite{}, toolErr("%s：case id 重复，或一个 suite 混了多个 agent_id", f)
		}
		ids[c.ID], s.AgentID = true, c.AgentID
		s.Cases = append(s.Cases, c)
	}
	return s, nil
}

// LoadSnapshots 读回答快照。answer（字符串）与 tool_calls（数组，没调用写空数组）缺一即工具坏了：
// 缺 answer 时「禁答内容」「禁调工具」这类断言会静默判过，采集侧格式漂移必须当场暴露。
func LoadSnapshots(path string) (map[string]Snapshot, error) {
	files, err := jsonFiles(path)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, toolErr("快照目录为空：%s——没有输入就没有判定，不许当通过", path)
	}
	out := map[string]Snapshot{}
	for _, f := range files {
		var s Snapshot
		if err := readJSON(f, &s); err != nil {
			return nil, err
		}
		switch {
		case s.CaseID == "":
			return nil, toolErr("快照缺少 case_id：%s", f)
		case s.Answer == nil:
			return nil, toolErr("快照缺少 answer（字符串）：%s", f)
		case s.ToolCalls == nil:
			return nil, toolErr("快照缺少 tool_calls（数组，没调用写空数组）：%s", f)
		}
		if prev, dup := out[s.CaseID]; dup {
			return nil, toolErr("同一道题有两条快照：%s（%s 与 %s）", s.CaseID, prev.file, f)
		}
		s.file = f
		out[s.CaseID] = s
	}
	return out, nil
}
