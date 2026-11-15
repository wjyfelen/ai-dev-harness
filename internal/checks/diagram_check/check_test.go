package diagram_check

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wjyfelen/ai-dev-harness/internal/config"
	"github.com/wjyfelen/ai-dev-harness/internal/registry"
)

func runIn(env map[string]string, args ...string) (int, string) {
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: env})
	rc := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
	return rc, out.String() + errb.String()
}

func fixture(t *testing.T, dir string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"x/product/flow-good.md":    "a\n```mermaid\nflowchart LR\n```\n",
		"x/product/flow-bad.md":     "a\n纯文字\n",
		"x/product/state-bad.md":    "a\n纯文字\n",
		"x/product/model.md":        "a\n纯文字\n",
		"candidate/y/flow-draft.md": "a\n纯文字\n",
		"personal/flow-note.md":     "a\n纯文字\n",
		"drafts/state-wip.md":       "a\n纯文字\n",
	}
	for n, s := range files {
		p := filepath.Join(root, dir, n)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// 夹具表，并补 drafts 区与 HARNESS_DIAGRAM_DIR。
func TestSelfTestFixture(t *testing.T) {
	root := fixture(t, "docs")
	rc, out := runIn(map[string]string{}, root)
	// @positive-control: flow-bad / state-bad 两篇纯文字链路文档必然命中，抓不到就只可能是本门坏了。
	if rc != 1 || strings.Count(out, "🔴") != 2 || !strings.Contains(out, "docs/x/product/flow-bad.md 没有 mermaid 图") ||
		!strings.Contains(out, "state-bad") {
		t.Fatalf("应恰好命中 flow-bad / state-bad，rc=%d：\n%s", rc, out)
	}
	for _, x := range []string{"flow-good", "flow-draft", "flow-note", "model.md", "state-wip"} {
		if strings.Contains(out, x) {
			t.Errorf("%s 不该命中：\n%s", x, out)
		}
	}
	if !strings.Contains(out, "查了 3 篇 docs/") {
		t.Errorf("计数不符：\n%s", out)
	}
}

func TestDiagramDirAndEmpty(t *testing.T) {
	root := fixture(t, "knowledge")
	if rc, out := runIn(map[string]string{"HARNESS_DIAGRAM_DIR": "knowledge"}, root); rc != 1 || !strings.Contains(out, "knowledge/x/product/flow-bad.md") {
		t.Fatalf("HARNESS_DIAGRAM_DIR 应生效，rc=%d：\n%s", rc, out)
	}
	if rc, out := runIn(map[string]string{}, root); rc != 0 || !strings.Contains(out, "查了 0 篇") {
		t.Fatalf("docs 不存在应绿、查 0 篇，rc=%d：\n%s", rc, out)
	}
}
