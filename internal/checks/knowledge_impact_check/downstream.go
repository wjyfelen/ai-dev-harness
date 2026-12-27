package knowledge_impact_check

import (
	"crypto/sha256"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Document is a versioned business asset. Keep only line numbers and fingerprints for reuse checks.
type Document struct {
	Kind, Blob     string
	Lines          map[string][]int
	doc            doc
	symbols, paths map[string]int
	sentences      map[[32]byte][]int
}

func Relevant(p string) bool { return relevant(p) && !strings.Contains("/"+p+"/", "/node_modules/") }

var link = regexp.MustCompile(`\]\(([^)#]+)(?:#[^)]*)?\)`)

func ReadDocument(p, blob, body string) (Document, error) {
	d, err := parse(body)
	if err != nil {
		return Document{}, fmt.Errorf("%s: %w", p, err)
	}
	kind := d.kind
	switch path.Base(p) {
	case "SKILL.md":
		kind = "skill"
	case "SCENARIO.md":
		kind = "scenario"
	}
	item := Document{symbols: map[string]int{}, paths: map[string]int{}, Kind: kind, Blob: blob, Lines: map[string][]int{}, doc: d, sentences: map[[32]byte][]int{}}
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	front, _ := header(body)
	for i, s := range lines {
		if !strings.HasPrefix(strings.TrimSpace(s), "- test:") {
			for _, sym := range symbolRef.FindAllString(s, -1) {
				if item.symbols[sym] == 0 {
					item.symbols[sym] = i + 1
				}
			}
		}
		if lines[0] == "---" && i < len(front)+2 {
			continue
		}
		for _, ref := range basePath.FindAllString(s, -1) {
			if item.paths[ref] == 0 {
				item.paths[ref] = i + 1
			}
		}
		// A retained verbatim line is a review clue, never proof of a contradiction.
		text := strings.TrimSpace(s)
		if len([]rune(text)) >= 8 && !strings.HasPrefix(text, "#") && strings.Trim(text, "|:- ") != "" {
			key := sha256.Sum256([]byte(text))
			item.sentences[key] = append(item.sentences[key], i+1)
		}
		for _, m := range link.FindAllStringSubmatch(s, -1) {
			target := path.Join(path.Dir(p), m[1])
			item.Lines[target] = append(item.Lines[target], i+1)
		}
	}
	return item, nil
}

type Snapshot map[string]Document
type Route struct {
	Chain []string
	Lines []int
}
type Task struct {
	Base, Consumer, Kind, State, Action string
	Before, After                       Route
	OldBlob, NewBlob, OldBase, NewBase  string
	RetainedLines                       []int
}
type Report struct {
	Tasks   []Task
	Invalid []string
	Hints   []Hint
}

func routes(s Snapshot, roots map[string]bool) (map[[2]string]Route, []string) {
	rev, issues := dependencies(s)
	sort.Strings(issues)
	for p := range rev {
		sort.Strings(rev[p])
	}
	found := map[[2]string]Route{}
	for root := range roots {
		queue := [][]string{{root}}
		for i := 0; i < len(queue); i++ {
			chain := queue[i]
			prev := chain[len(chain)-1]
			for _, p := range rev[prev] {
				key := [2]string{root, p}
				if _, seen := found[key]; seen || p == root {
					continue
				}
				next := append(append([]string{}, chain...), p)
				found[key] = Route{next, s[p].Lines[prev]}
				queue = append(queue, next)
			}
		}
	}
	return found, issues
}

func advice(kind string) string {
	switch kind {
	case "faq":
		return "核对回答条件、示例金额或边界与引用，回放关联问答评测"
	case "skill":
		return "复核操作前提、判断分支与停止条件，回放流程用例"
	case "scenario":
		return "复核取参、工具调用顺序和异常分支，回放场景用例"
	case "base":
		return "核对派生条件与引用，沿用唯一事实源，复验关联单测"
	}
	return "复核引用和路由，验证目标可达"
}

// Compare independent graphs. Combining edges first can create a route that never existed.
func Compare(old, cur Snapshot, mapped []string) Report {
	roots := map[string]bool{}
	for _, p := range mapped {
		roots[p] = true
	}
	for _, s := range []Snapshot{old, cur} {
		for p, d := range s {
			if d.doc.kind == "base" && old[p].Blob != cur[p].Blob {
				roots[p] = true
			}
		}
	}
	a, _ := routes(old, roots)
	b, invalid := routes(cur, roots)
	keys := map[[2]string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	r := Report{Tasks: []Task{}, Invalid: invalid, Hints: Discover(cur)}
	// Keep an old undeclared dependency visible if the Base disappears in this PR.
	suspect := map[[2]string]Hint{}
	for _, h := range append(Discover(old), r.Hints...) {
		key := [2]string{h.Base, h.Consumer}
		if roots[h.Base] && !keys[key] {
			suspect[key] = h
		}
	}
	for _, h := range r.Hints {
		if h.Blocking {
			r.Invalid = append(r.Invalid, h.String())
		}
	}
	for k, h := range suspect {
		d := cur[h.Consumer]
		state := "suspected"
		if d.Blob == "" {
			d = old[h.Consumer]
			state = "deleted"
		}
		r.Tasks = append(r.Tasks, Task{Base: h.Base, Consumer: h.Consumer, Kind: d.Kind, State: state,
			Action:  fmt.Sprintf("核实未声明依赖 %s L%d，确认后补 knowledge_refs，误报请说明依据", h.Signal, h.Line),
			OldBlob: old[k[1]].Blob, NewBlob: cur[k[1]].Blob, OldBase: old[k[0]].Blob, NewBase: cur[k[0]].Blob})
	}
	for k := range keys {
		root, p := k[0], k[1]
		kind := cur[p].Kind
		if kind == "" {
			kind = old[p].Kind
		}
		t := Task{Base: root, Consumer: p, Kind: kind, State: "unchanged", Action: advice(kind), Before: a[k], After: b[k],
			OldBlob: old[p].Blob, NewBlob: cur[p].Blob, OldBase: old[root].Blob, NewBase: cur[root].Blob}
		switch {
		case t.NewBlob == "":
			t.State = "deleted"
			t.Action = "核对旧步骤、替代流程及保留的回归用例"
		case len(t.After.Chain) == 0:
			t.State = "detached"
			t.Action = "核对原依赖是否迁移，确认替代来源或退役依据。" + t.Action
		case cur[root].doc.kind != "base" || cur[root].doc.status != "OFFICIAL":
			t.State = "invalid"
			t.Action = "恢复正式引用或人工迁移，禁止沿用失效规则"
		case len(t.Before.Chain) == 0:
			t.State = "attached"
		case t.OldBlob != t.NewBlob:
			t.State = "modified"
		}
		if t.OldBase != t.NewBase {
			for hash, lines := range cur[p].sentences {
				if len(old[root].sentences[hash]) > 0 && len(cur[root].sentences[hash]) == 0 {
					t.RetainedLines = append(t.RetainedLines, lines...)
				}
			}
			sort.Ints(t.RetainedLines)
			if len(t.RetainedLines) > 0 {
				t.Action += "。仍存在与旧 Base 相同的行，核实后将重复规则改为正式引用"
			}
		}
		r.Tasks = append(r.Tasks, t)
	}
	sort.Slice(r.Tasks, func(i, j int) bool {
		a, b := r.Tasks[i], r.Tasks[j]
		if a.Base != b.Base {
			return a.Base < b.Base
		}
		return a.Consumer < b.Consumer
	})
	return r
}
