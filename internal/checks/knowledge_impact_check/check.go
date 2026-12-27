// Package knowledge_impact_check reports reverse dependencies of business rules.
package knowledge_impact_check

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

const Name = "knowledge-impact-check"

func init() {
	registry.RegisterCheck(registry.Check{Name: Name, Summary: "检查 knowledge_refs 并列出受影响的 Skill、场景工具、FAQ 和 Base", Status: registry.Implemented, Run: run})
}

type doc struct {
	kind, status string
	refs         []string
}

var entry = regexp.MustCompile(`^  - (.+)$`)

func header(text string) ([]string, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	if lines[0] != "---" {
		return nil, nil
	}
	for i := 1; i < len(lines); i++ {
		if lines[i] == "---" {
			return lines[1:i], nil
		}
	}
	return nil, fmt.Errorf("unclosed frontmatter")
}

func field(s string) string { return strings.Trim(strings.TrimSpace(s), "'\"") }

// Use canonical, repository-relative paths. Reject unsupported YAML forms.
func refs(lines []string) ([]string, error) {
	var out []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if !strings.HasPrefix(line, " ") {
			break
		}
		m := entry.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("expected two spaces and '- path'")
		}
		p := field(m[1])
		if !fs.ValidPath(p) || !strings.HasSuffix(p, ".md") || strings.Contains(p, "\\") {
			return nil, fmt.Errorf("invalid reference %q", p)
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("empty knowledge_refs")
	}
	return out, nil
}

func parse(text string) (doc, error) {
	var d doc
	lines, err := header(text)
	if err != nil {
		return d, err
	}
	for i, line := range lines {
		k, v, _ := strings.Cut(line, ":")
		switch strings.TrimSpace(k) {
		case "type":
			d.kind = field(v)
		case "status":
			d.status = field(v)
		case "knowledge_refs":
			if strings.TrimSpace(line) != "knowledge_refs:" || d.refs != nil {
				return d, fmt.Errorf("expected one knowledge_refs block list")
			}
			d.refs, err = refs(lines[i+1:])
			if err != nil {
				return d, err
			}
		}
	}
	return d, nil
}

func relevant(p string) bool {
	return path.Base(p) == "SKILL.md" || path.Base(p) == "SCENARIO.md" || (strings.HasPrefix(p, "knowledge/") && strings.HasSuffix(p, ".md"))
}

func load(root string) (Snapshot, error) {
	docs := Snapshot{}
	err := fs.WalkDir(os.DirFS(root), ".", func(p string, f fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if f.IsDir() {
			if f.Name() == ".git" || f.Name() == "node_modules" {
				return fs.SkipDir
			}
			return nil
		}
		if !relevant(p) || !f.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(root, p))
		if err != nil {
			return err
		}
		d, err := ReadDocument(p, "", string(data))
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		docs[p] = d
		return nil
	})
	return docs, err
}

func dependencies(docs Snapshot) (map[string][]string, []string) {
	rev := map[string][]string{}
	var issues []string
	for src, d := range docs {
		for _, target := range d.doc.refs {
			base := docs[target].doc
			if !strings.HasPrefix(target, "knowledge/") || base.kind != "base" || base.status != "OFFICIAL" || src == target {
				issues = append(issues, fmt.Sprintf("INVALID %s -> %s (expected distinct OFFICIAL Base)", src, target))
			}
			rev[target] = append(rev[target], src)
		}
	}
	return rev, issues
}

// A Base may depend on another Base. Visit each consumer once per source.
func affected(rev map[string][]string, start string) []string {
	seen := map[string]bool{start: true}
	queue := []string{start}
	for i := 0; i < len(queue); i++ {
		for _, p := range rev[queue[i]] {
			if !seen[p] {
				seen[p] = true
				queue = append(queue, p)
			}
		}
	}
	return queue[1:]
}

func scan(root string, changed map[string]bool, w io.Writer) (bool, error) {
	docs, err := load(root)
	if err != nil {
		return false, err
	}
	rev, issues := dependencies(docs)
	var lines []string
	for _, h := range Discover(docs) {
		if h.Blocking {
			issues = append(issues, h.String())
		} else {
			lines = append(lines, h.String())
		}
	}
	for p := range rev {
		if changed != nil && !changed[p] {
			continue
		}
		for _, consumer := range affected(rev, p) {
			lines = append(lines, fmt.Sprintf("REVIEW %s -> %s", p, consumer))
		}
	}
	sort.Strings(lines)
	sort.Strings(issues)
	for _, line := range append(lines, issues...) {
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, "knowledge-impact-check: %d review, %d invalid\n", len(lines), len(issues))
	return len(issues) > 0, nil
}

func run(e *registry.Env) int {
	if len(e.Args) < 1 || len(e.Args) > 2 {
		fmt.Fprintln(e.Stderr, "usage: harness check knowledge-impact-check ROOT [BASE_SHA]")
		return 2
	}
	var changed map[string]bool
	if len(e.Args) == 2 && strings.Trim(e.Args[1], "0") != "" {
		if !regexp.MustCompile(`^[0-9a-fA-F]{7,64}$`).MatchString(e.Args[1]) {
			fmt.Fprintln(e.Stderr, "invalid BASE_SHA")
			return 2
		}
		out, err := toolutil.Git(e.Ctx, e.Config, e.Args[0], time.Minute, "diff", "--name-only", "--no-renames", "-z", e.Args[1], "--", "knowledge/")
		if err != nil {
			fmt.Fprintln(e.Stderr, err)
			return 2
		}
		changed = map[string]bool{}
		for _, p := range strings.Split(out, "\x00") {
			changed[p] = true
		}
	}
	bad, err := scan(e.Args[0], changed, e.Stdout)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	if bad {
		return 1
	}
	return 0
}

// Consumers returns declared downstream users of each Base, including indirect consumers.
func Consumers(root string) (map[string][]string, error) {
	docs, err := load(root)
	if err != nil {
		return nil, err
	}
	rev, _ := dependencies(docs)
	out := map[string][]string{}
	for p := range rev {
		out[p] = affected(rev, p)
		sort.Strings(out[p])
	}
	return out, nil
}
