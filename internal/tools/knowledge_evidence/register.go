// Package knowledge_evidence issues reproducible citations from a clean Git checkout.
package knowledge_evidence

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	impact "github.com/wjyfelen/ai-dev-harness/internal/checks/knowledge_impact_check"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	km "github.com/wjyfelen/ai-dev-harness/internal/tools/knowledge_map"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

const Name = "knowledge-evidence"

func init() {
	registry.RegisterTool(registry.Tool{Name: Name, Status: registry.Implemented, Summary: "按 Git 快照生成知识证据与缺口", Run: run,
		Describe: map[string]any{"tool": Name, "usage": "harness tool knowledge-evidence [BASE_SHA] [--test] [--audit]", "exit_codes": "0 complete, 1 gaps, 2 invalid or unstable snapshot", "purpose": "Generate versioned code and test citations; --test executes repository tests"}})
}

type bundle struct {
	Audit         *auditResult `json:",omitempty"`
	Before, After string
	Documents     map[string]*document
	Facts         map[string]fact
	Gaps          []string
}
type document struct {
	Digest         string
	Consumers, IDs []string
}
type fact struct {
	Revision, Document, Symbol, Kind, Text string
	Line                                   int
	Chains                                 map[string][]string `json:",omitempty"`
}

func hash(v any) string { data, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(data)) }
func (b *bundle) add(f fact) {
	d := b.Documents[f.Document]
	id := "E-" + hash([]any{b.Before, b.After, d.Digest, f})
	if _, ok := b.Facts[id]; ok {
		return
	}
	b.Facts[id] = f
	d.IDs = append(d.IDs, id)
}
func git(e *registry.Env, args ...string) (string, error) {
	return toolutil.Git(e.Ctx, e.Config, ".", time.Minute, args...)
}
func clean(e *registry.Env) (string, error) {
	status, err := git(e, "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return "", err
	}
	if status != "" {
		return "", fmt.Errorf("evidence requires a clean checkout including untracked files")
	}
	head, err := git(e, "rev-parse", "HEAD")
	return strings.TrimSpace(head), err
}
func run(e *registry.Env) int {
	args := e.Args
	audit := len(args) > 0 && args[len(args)-1] == "--audit"
	if audit {
		args = args[:len(args)-1]
	}
	tests := len(args) > 0 && args[len(args)-1] == "--test"
	if tests {
		args = args[:len(args)-1]
	}
	if len(args) > 1 || (len(args) == 1 && !regexp.MustCompile("^[a-f0-9]{7,64}$").MatchString(args[0])) {
		fmt.Fprintln(e.Stderr, "expected [BASE_SHA] [--test] [--audit]")
		return 2
	}
	if audit && !tests {
		fmt.Fprintln(e.Stderr, "--audit requires --test")
		return 2
	}
	b, err := collect(e, args, tests, audit)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	toolutil.PrintJSON(e.Stdout, b)
	if len(b.Gaps) > 0 {
		return 1
	}
	return 0
}
func collect(e *registry.Env, args []string, tests bool, audit bool) (bundle, error) {
	b := bundle{Documents: map[string]*document{}, Facts: map[string]fact{}, Gaps: []string{}}
	head, err := clean(e)
	if err != nil {
		return b, err
	}
	b.After = head
	if len(args) > 0 {
		rev, err := git(e, "rev-parse", "--verify", args[0]+"^{commit}")
		if err != nil {
			return b, err
		}
		b.Before = strings.TrimSpace(rev)
	}
	r, roots, err := km.Snapshot()
	if err != nil {
		return b, err
	}
	deps, err := impact.Consumers(".")
	if err != nil {
		return b, err
	}
	b.Gaps = append(b.Gaps, r.Missing...)
	b.Gaps = append(b.Gaps, r.Errors...)
	b.Gaps = append(b.Gaps, r.DispatchGaps()...)
	cache := map[string]map[string][]snippet{}
	suites := map[string]map[string]string{}
	for sym, owners := range r.Owners {
		file, _, _ := strings.Cut(sym, "#")
		chains := map[string][]string{}
		for entry, root := range roots {
			if chain := r.Path(root, sym); chain != nil {
				chains[entry] = chain
			}
		}
		if len(chains) == 0 {
			b.Gaps = append(b.Gaps, "NO_ENTRY "+sym)
		}
		for _, doc := range owners {
			if b.Documents[doc] == nil {
				data, err := os.ReadFile(doc)
				if err != nil {
					return b, err
				}
				b.Documents[doc] = &document{Digest: fmt.Sprintf("%x", sha256.Sum256(data)), Consumers: deps[doc]}
				b.testFacts(e, doc, string(data), tests, suites)
			}
			for _, rev := range []string{b.Before, b.After} {
				if rev == "" {
					continue
				}
				key := rev + ":" + file
				if _, ok := cache[key]; !ok {
					src, err := git(e, "show", key)
					if err != nil {
						if rev == head {
							return b, err
						}
						listed, lsErr := git(e, "ls-tree", rev, "--", file)
						if lsErr != nil || listed != "" {
							return b, err
						}
						cache[key] = map[string][]snippet{}
					} else {
						parsed, err := extract(file, src)
						if err != nil {
							return b, err
						}
						cache[key] = parsed
					}
				}
				parts := cache[key][sym]
				if len(parts) == 0 {
					b.Gaps = append(b.Gaps, "NO_IMPLEMENTATION "+rev+" "+sym)
					continue
				}
				for _, part := range parts {
					f := fact{Revision: rev, Document: doc, Symbol: sym, Kind: part.kind, Text: part.text, Line: part.line}
					if rev == head && part.kind == "function" {
						f.Chains = chains
					}
					b.add(f)
				}
			}
		}
	}
	for _, d := range b.Documents {
		sort.Strings(d.IDs)
	}
	if audit {
		raw, err := os.ReadFile("eval/knowledge-baseline.json")
		if err != nil {
			return b, err
		}
		manifest, err := os.ReadFile("knowledge/entries.json")
		if err != nil {
			return b, err
		}
		var m struct{ Rules map[string]string }
		if err = json.Unmarshal(manifest, &m); err != nil {
			return b, err
		}
		var symbols []string
		for s := range r.Blocks {
			symbols = append(symbols, s)
		}
		if err = b.audit(raw, m.Rules, roots, r.Owners, symbols); err != nil {
			return b, err
		}
		hints, err := impact.DiscoverAt(".")
		if err != nil {
			return b, err
		}
		for _, h := range hints {
			b.Audit.Dependencies = append(b.Audit.Dependencies, h.String())
			if h.Blocking {
				b.Gaps = append(b.Gaps, h.String())
			}
		}
	}
	sort.Strings(b.Gaps)
	end, err := clean(e)
	if err != nil || end != head {
		return b, fmt.Errorf("checkout changed during evidence collection")
	}
	return b, nil
}
