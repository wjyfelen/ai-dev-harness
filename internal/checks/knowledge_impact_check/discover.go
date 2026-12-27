package knowledge_impact_check

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

type Hint struct {
	Base, Consumer, Signal string
	Line                   int
	Blocking               bool
}

var symbolRef = regexp.MustCompile(`[a-zA-Z0-9_./-]+\.go#[a-zA-Z_][a-zA-Z_0-9]*(?:@[a-zA-Z_][a-zA-Z_0-9]*)?`)
var basePath = regexp.MustCompile(`knowledge/[a-zA-Z0-9_./-]+\.md\b`)

// Discover reports candidate edges separately from the declared graph.
func Discover(s Snapshot) []Hint {
	anchors := map[string][]string{}
	sentences := map[[32]byte][]string{}
	bases := map[string]bool{}
	for p, d := range s {
		if !strings.HasPrefix(p, "knowledge/") || d.doc.kind != "base" || d.doc.status != "OFFICIAL" {
			continue
		}
		bases[p] = true
		for sym := range d.symbols {
			anchors[sym] = append(anchors[sym], p)
		}
		for key := range d.sentences {
			sentences[key] = append(sentences[key], p)
		}
	}
	var result []Hint
	for p, d := range s {
		if d.Kind != "skill" && d.Kind != "scenario" && d.Kind != "faq" && !(strings.HasPrefix(p, "knowledge/") && strings.Contains(p, "/faq/")) {
			continue
		}
		declared := map[string]bool{}
		for _, ref := range d.doc.refs {
			declared[ref] = true
		}
		found := map[string]Hint{}
		add := func(base, signal string, line int, blocking bool) {
			if declared[base] || !bases[base] || p == base {
				return
			}
			old, ok := found[base]
			if !ok || blocking && !old.Blocking || blocking == old.Blocking && (line < old.Line || line == old.Line && signal < old.Signal) {
				found[base] = Hint{base, p, signal, line, blocking}
			}
		}
		for ref, lines := range d.Lines {
			add(ref, "link", lines[0], true)
		}
		for ref, n := range d.paths {
			add(ref, "path", n, true)
		}
		for sym, n := range d.symbols {
			for _, base := range anchors[sym] {
				add(base, "symbol", n, false)
			}
		}
		for key, lines := range d.sentences {
			for _, base := range sentences[key] {
				add(base, "same-line", lines[0], false)
			}
		}
		for _, h := range found {
			result = append(result, h)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		a, b := result[i], result[j]
		if a.Base != b.Base {
			return a.Base < b.Base
		}
		return a.Consumer < b.Consumer
	})
	return result
}

func (h Hint) String() string {
	label := "SUSPECTED"
	if h.Blocking {
		label = "UNDECLARED"
	}
	return fmt.Sprintf("%s %s:%d -> %s (%s)", label, h.Consumer, h.Line, h.Base, h.Signal)
}

func DiscoverAt(root string) ([]Hint, error) {
	docs, err := load(root)
	if err != nil {
		return nil, err
	}
	return Discover(docs), nil
}
