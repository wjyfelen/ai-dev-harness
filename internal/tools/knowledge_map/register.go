package knowledge_map

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	impact "github.com/wjyfelen/ai-dev-harness/internal/checks/knowledge_impact_check"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

const Name = "knowledge-map"

func init() {
	registry.RegisterTool(registry.Tool{Name: Name, Status: registry.Implemented, Summary: "从业务入口追踪 Go 实现、知识覆盖与变更影响", Run: run,
		Describe: map[string]any{"tool": Name, "purpose": "扫描业务代码、审核 Base 唯一性、生成回补任务及汇总匿名反馈", "usage": "harness tool knowledge-map discover DIR | check | changes BASE_SHA | propose BASE_SHA | feedback | summarize", "exit_codes": "0 success, 1 review required, 2 invalid input"}})
}

func run(e *registry.Env) int {
	v, blocked, err := execute(e)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	if len(e.Args) == 1 && e.Args[0] == "feedback" {
		return emit(e, v)
	}
	toolutil.PrintJSON(e.Stdout, v)
	if blocked {
		return 1
	}
	return 0
}

func execute(e *registry.Env) (any, bool, error) {
	args := e.Args
	if len(args) == 2 {
		return paired(e, args[0], args[1])
	}
	if len(args) == 1 && (args[0] == "feedback" || args[0] == "summarize") {
		return feedback(e, args[0])
	}
	if len(args) == 1 && args[0] == "check" {
		return analyze(e, "")
	}
	return nil, false, fmt.Errorf("usage: harness tool knowledge-map --describe")
}

func paired(e *registry.Env, op, arg string) (any, bool, error) {
	if op == "discover" {
		g, err := readGraph(arg)
		if err == nil && len(g) == 0 {
			err = fmt.Errorf("no Go functions")
		}
		return g, false, err
	}
	if !regexp.MustCompile(`^[a-f0-9]{7,64}$`).MatchString(arg) {
		return nil, false, fmt.Errorf("expected a base commit SHA")
	}
	switch op {
	case "changes":
		return analyze(e, arg)
	case "propose":
		return propose(e, arg)
	}
	return nil, false, fmt.Errorf("unknown operation")
}

func analyze(e *registry.Env, base string) (any, bool, error) {
	m, err := readManifest()
	if err != nil {
		return nil, false, err
	}
	r, err := build(m)
	if err != nil {
		return nil, false, err
	}
	blocked := len(r.Errors)+len(r.Missing) > 0
	if base == "" {
		return r, blocked, nil
	}
	files, err := toolutil.Git(e.Ctx, e.Config, ".", time.Minute, "diff", "--no-renames", "--name-only", "-z", base, "--", m.Source)
	if err != nil {
		return nil, false, err
	}
	deps, err := impact.Consumers(".")
	if err != nil {
		return nil, false, err
	}
	changed := strings.Split(strings.TrimSuffix(files, "\x00"), "\x00")
	if files == "" {
		changed = nil
	}
	return plan(r, changed, deps, targets(e, base, changed)), blocked, nil
}

type update struct {
	Files           []string
	EntryPoints     map[string][]string
	Recheck         map[string][]string
	Errors, Missing []string
	Review          map[string][]string
}

// File granularity also catches changed constants, fields and deleted functions.
func plan(r report, files []string, deps map[string][]string, touched map[string]bool) update {
	u := update{files, map[string][]string{}, map[string][]string{}, r.Errors, r.Missing, r.Review}
	for name, ids := range r.Entries {
		for _, id := range ids {
			p, _, _ := strings.Cut(id, "#")
			if touched[p] || touched[id] {
				u.EntryPoints[name] = append(u.EntryPoints[name], id)
			}
		}
	}
	for id, owners := range r.Owners {
		if r.Blocks[id] == nil || intersects(r.Blocks.reach(id), touched) {
			for _, owner := range owners {
				u.Recheck[owner] = deps[owner]
			}
		}
	}
	return u
}

func intersects(ids []string, files map[string]bool) bool {
	for _, id := range ids {
		p, _, _ := strings.Cut(id, "#")
		if files[p] || files[id] {
			return true
		}
	}
	return false
}
