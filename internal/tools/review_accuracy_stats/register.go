// Package review_accuracy_stats：工具③：纯计算，不调模型、不联网。
//
// 准确率 =（采纳 + 范围外另开）÷（采纳 + 范围外另开 + 否掉）；存疑 / 无法判定 / 已核无问题不进分子分母；
// 没人处理不进准确率，比例单列。口径实现在 internal/reviewacc.ComputeStats（周编排共用）。
// 退出码：0 正常 / 2 = 参数错、输入读不了或解析不了（工具自己没做成）。
package review_accuracy_stats

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/reviewacc"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "review-accuracy-stats"

func init() {
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "review 准确率 ③：按固定口径算准确率与分维度统计", Status: registry.Implemented,
		Describe: map[string]any{
			"tool": Name, "purpose": "按固定口径计算 review 准确率与分维度统计",
			"usage":    "harness tool review-accuracy-stats --labels <labels.jsonl> [--prev <上周 stats.json>]",
			"response": map[string]any{"format": "Stats JSON（见文件头）"},
		},
		Run: run,
	})
}

// ReadLabels 读 labels.jsonl（每行一个 JSON 对象；空行跳过，坏行报错）。
func ReadLabels(path string) ([]map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out []map[string]any
	for _, l := range strings.Split(string(b), "\n") {
		if l == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}

// ReadPrev 读上周 stats.json；读不到 / 解析不了 → nil。
func ReadPrev(path string) *reviewacc.PrevStats {
	if path == "" {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var p reviewacc.PrevStats
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	return &p
}

func run(e *registry.Env) int {
	labels := toolutil.Val(e.Args, "--labels", "")
	if labels == "" {
		fmt.Fprintln(e.Stderr, "缺 --labels。用法见 --describe")
		return 2
	}
	items, err := ReadLabels(labels)
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 读不了 %s：%v\n", labels, err)
		return 2
	}
	toolutil.PrintJSON(e.Stdout, reviewacc.ComputeStats(items, ReadPrev(toolutil.Val(e.Args, "--prev", ""))))
	return 0
}
