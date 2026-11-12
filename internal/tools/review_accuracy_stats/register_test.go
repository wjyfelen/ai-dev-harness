package review_accuracy_stats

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

func runTool(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	c := config.Load(config.Options{Env: map[string]string{}, Home: t.TempDir()})
	code := run(&registry.Env{Ctx: context.Background(), Config: c, Args: args, Stdout: &out, Stderr: &errb})
	return code, out.String(), errb.String()
}

// 统计口径本身的用例在 internal/reviewacc（ComputeStats）；这里验命令行入口。
func TestRun(t *testing.T) {
	d := t.TempDir()
	lab := filepath.Join(d, "labels.jsonl")
	prev := filepath.Join(d, "prev.json")
	bad := filepath.Join(d, "bad.jsonl")
	_ = os.WriteFile(lab, []byte(`{"verdict":"采纳","gate":"②","item":0}`+"\n\n"+`{"verdict":"否掉","item":0}`+"\n"+`{"item":-1,"okCount":3}`+"\n"), 0o600)
	_ = os.WriteFile(prev, []byte(`{"accuracy":0.25}`), 0o600)
	_ = os.WriteFile(bad, []byte("{not json\n"), 0o600)
	code, out, _ := runTool(t, "--labels", lab, "--prev", prev)
	codeNoPrev, outNoPrev, _ := runTool(t, "--labels", lab, "--prev", filepath.Join(d, "missing.json"))
	codeMissing, _, errMissing := runTool(t)
	codeBad, _, _ := runTool(t, "--labels", bad)
	cases := []struct {
		name string
		ok   bool
	}{
		// @positive-control: 1 采纳 + 1 否掉 必然算出 0.5，环比 0.25 —— 不是就只可能是入口或口径坏了
		{"准确率与环比", all(code == 0, strings.Contains(out, `"accuracy": 0.5`), strings.Contains(out, `"accuracy": 0.25`))},
		{"已核无问题计入", strings.Contains(out, `"已核无问题": 3`)},
		{"上周读不到 → 环比 null", all(codeNoPrev == 0, strings.Contains(outNoPrev, `"delta": {`+"\n"+`    "accuracy": null`))},
		{"缺 --labels → 2", all(codeMissing == 2, strings.Contains(errMissing, "缺 --labels"))},
		{"坏 jsonl → 2", codeBad == 2},
	}
	for _, tc := range cases {
		if !tc.ok {
			t.Errorf("FAIL %s\n%s", tc.name, out)
		}
	}
}
