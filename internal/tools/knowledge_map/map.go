package knowledge_map

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
)

type manifest struct {
	Source  string
	Entries map[string]string
	Rules   map[string]string
	Reviews map[string]string
}
type report struct {
	Unmapped        []string
	Blocks          graph
	Entries         map[string][]string
	Owners          map[string][]string
	Covered, Total  int
	Missing, Errors []string
	Review          map[string][]string
}

var codeRE = regexp.MustCompile("(?m)^ +-[ ]+code:[ ]*[\"']?([^ \"'\\n]+)")
var baseRE = regexp.MustCompile(`(?m)^type: *["']?base["']? *$`)
var officialRE = regexp.MustCompile(`(?m)^status: *["']?OFFICIAL["']? *$`)

func (r *report) problem(format string, args ...any) {
	r.Errors = append(r.Errors, fmt.Sprintf(format, args...))
}

func (r *report) document(p string, data []byte) {
	s := strings.ReplaceAll(string(data), "\r\n", "\n")
	head, _, ok := strings.Cut(strings.TrimPrefix(s, "---\n"), "\n---")
	if strings.Contains(p, "/base/") && (!ok || !baseRE.MatchString(head) || !strings.HasPrefix(s, "---\n")) {
		r.problem("%s: expected Base frontmatter", p)
		return
	}
	if !ok || !strings.HasPrefix(s, "---\n") || !officialRE.MatchString(head) {
		return
	}
	if !baseRE.MatchString(head) {
		return
	}
	r.bind(p, head)
}

func (r *report) bind(p, head string) {
	seen := map[string]bool{}
	for _, m := range codeRE.FindAllStringSubmatch(head, -1) {
		id := m[1]
		if seen[id] {
			continue
		}
		if r.Blocks[id] == nil {
			r.Owners[id] = append(r.Owners[id], p)
			r.problem("%s: unresolved implementation %s", p, id)
			continue
		}
		seen[id] = true
		r.Owners[id] = append(r.Owners[id], p)
	}
	if len(seen) == 0 {
		r.problem("%s: no executable Go code anchor", p)
	}
}
func (r *report) scan() error {
	return fs.WalkDir(os.DirFS("."), "knowledge", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !d.Type().IsRegular() || !strings.HasSuffix(p, ".md") {
			return nil
		}
		data, err := os.ReadFile(p)
		if err == nil {
			r.document(p, data)
		}
		return err
	})
}

func (r *report) coverage(m manifest) {
	reached := map[string]bool{}
	for name, id := range m.Entries {
		if r.Blocks[id] == nil {
			r.problem("entry %s unresolved: %s", name, id)
			continue
		}
		r.Entries[name] = r.Blocks.reach(id)
		// Interface candidates widen impact only. They cannot certify coverage.
		for _, k := range r.Blocks.walk(id, false) {
			reached[k] = true
		}
	}
	r.Total = len(m.Rules)
	if r.Total == 0 {
		r.problem("no reviewed rules")
	}
	for name, id := range m.Rules {
		if !reached[id] || len(r.Owners[id]) == 0 {
			r.Missing = append(r.Missing, name+" -> "+id)
			continue
		}
		r.Covered++
	}
	sort.Strings(r.Missing)
	for id := range reached {
		if len(r.Owners[id]) == 0 {
			r.Unmapped = append(r.Unmapped, id)
		}
	}
	sort.Strings(r.Unmapped)
}

func (r *report) overlaps(m manifest) error {
	for id, paths := range r.Owners {
		if len(paths) < 2 || r.Blocks[id] == nil {
			continue
		}
		signature := id + ":" + r.Blocks[id].Digest
		for _, p := range paths {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			signature += ":" + p + ":" + digest(b)
		}
		key := digest([]byte(signature))
		r.Review[key] = append([]string{id}, paths...)
		if !strings.HasPrefix(m.Reviews[key], "independent: ") || strings.TrimSpace(strings.TrimPrefix(m.Reviews[key], "independent: ")) == "" {
			r.problem("LLM_REVIEW_REQUIRED %s %s", key, id)
		}
	}
	sort.Strings(r.Errors)
	return nil
}

func build(m manifest) (report, error) {
	g, err := readGraph(m.Source)
	r := report{Blocks: g, Owners: map[string][]string{}, Entries: map[string][]string{}, Review: map[string][]string{}}
	if err != nil {
		return r, err
	}
	if len(g) == 0 {
		return r, fmt.Errorf("no Go implementations in %s", m.Source)
	}
	if err = r.scan(); err != nil {
		return r, err
	}
	r.coverage(m)
	err = r.overlaps(m)
	return r, err
}

func readManifest() (manifest, error) {
	var m manifest
	b, err := os.ReadFile("knowledge/entries.json")
	if err != nil {
		return m, err
	}
	err = json.Unmarshal(b, &m)
	return m, err
}

// Snapshot reuses the checked map and entry roots for evidence generation.
func Snapshot() (report, map[string]string, error) {
	m, err := readManifest()
	if err != nil {
		return report{}, nil, err
	}
	r, err := build(m)
	return r, m.Entries, err
}

// Path returns a shortest candidate call chain, not a runtime trace.
func (r report) Path(root, target string) []string {
	queue := []string{root}
	prev := map[string]string{root: ""}
	for i := 0; i < len(queue); i++ {
		id := queue[i]
		if id == target {
			var chain []string
			for v := id; v != ""; v = prev[v] {
				chain = append(chain, v)
			}
			for a, b := 0, len(chain)-1; a < b; a, b = a+1, b-1 {
				chain[a], chain[b] = chain[b], chain[a]
			}
			return chain
		}
		if r.Blocks[id] == nil {
			continue
		}
		for _, next := range r.Blocks[id].Calls {
			if _, seen := prev[next]; !seen {
				prev[next] = id
				queue = append(queue, next)
			}
		}
	}
	return nil
}
