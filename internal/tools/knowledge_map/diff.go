package knowledge_map

import (
	"os"
	"sort"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Only narrow a diff when the same declarations remain and all edits are
// inside function bodies. A rename or an edit to shared data needs wider review.
func narrow(file string, before, after []byte) []string {
	old, now := graph{}, graph{}
	if old.add(file, before) != nil || now.add(file, after) != nil || len(old) != len(now) {
		return nil
	}
	if outside(before, old) != outside(after, now) {
		return nil
	}
	var ids []string
	for id, x := range old {
		if now[id] == nil {
			return nil
		}
		if now[id].Digest != x.Digest {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func outside(data []byte, g graph) string {
	var blocks []*block
	for _, b := range g {
		blocks = append(blocks, b)
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].lo < blocks[j].lo })
	prev := 0
	var buf strings.Builder
	for _, b := range blocks {
		buf.Write(data[prev:b.lo])
		prev = b.hi
	}
	buf.Write(data[prev:])
	return buf.String()
}

func targets(e *registry.Env, base string, files []string) map[string]bool {
	out := map[string]bool{}
	for _, p := range files {
		ids := changedSymbols(e, base, p)
		if len(ids) == 0 {
			out[p] = true
		}
		for _, id := range ids {
			out[id] = true
		}
	}
	return out
}

func changedSymbols(e *registry.Env, base, p string) []string {
	if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
		return nil
	}
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	old, err := toolutil.Git(e.Ctx, e.Config, ".", time.Minute, "show", base+":"+p)
	if err != nil {
		return nil
	}
	return narrow(p, []byte(old), data)
}
