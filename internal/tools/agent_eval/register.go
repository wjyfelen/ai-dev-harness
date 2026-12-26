// Package agent_eval：黄金集离线判定引擎——读回答快照，跑确定性断言，与基线比较，有退化即判红。
//
// 设计口径（建立思路见 eval/README.md）：
//   - 判定输入是已采集的回答快照，默认离线，--live 从外部适配器采集，所以本机与 CI 行为一致
//   - expected_behavior 是自然语言真源，assertions 是它编译出的产物；断言语义一改就升 MeasurementVersion
//   - 不许假绿：空套件、空断言、空转断言、快照缺字段、基线不可比，一律退出码 2，绝不当通过
//   - 判定记录只存逐断言结论，不存回答正文与工具返回
//
// 退出码：0 判定通过（或 --fail-on never）/ 1 --fail-on 命中 / 2 工具自己坏了。
package agent_eval

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/wjyfelen/ai-dev-harness/internal/registry"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Name 是工具名。
const Name = "agent-eval"

func init() {
	types := make([]string, 0, len(checks))
	for t := range checks {
		types = append(types, t)
	}
	sort.Strings(types)
	registry.RegisterTool(registry.Tool{
		Name: Name, Summary: "黄金集离线判定：跑确定性断言、与基线比较，有退化即判红", Status: registry.Implemented,
		Describe: map[string]any{
			"tool": Name, "purpose": "读回答快照，跑确定性断言，产出判定记录并与基线比较",
			"read_only": true, "network": "offline by default; --live invokes the configured adapter",
			"usage":               "harness tool agent-eval --suite <题目目录> (--input <快照目录> | --live) [--baseline <基线>] [--baseline-out <写基线>] [--fail-on never|failure|regression]",
			"assertion_types":     types,
			"measurement_version": MeasurementVersion,
			"exit_codes":          map[string]string{"0": "判定通过", "1": "--fail-on 命中", "2": "工具自己坏了：参数错、用例坏、快照坏、基线不可比"},
		},
		Run: run,
	})
}

func loadBaseline(path string) (*Baseline, error) {
	if path == "" {
		return nil, nil
	}
	var b Baseline
	if err := readJSON(path, &b); err != nil {
		return nil, err
	}
	return &b, nil
}

func writeBaseline(path string, b Baseline) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(b, "", "  ")
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// failCode 把判定结果映射成退出码。regression 模式下基线不可比返回 2：查不到不等于没退化。
// 拿错了基线（外来基线、零重叠）任何模式都返回 2：给了基线却比不了，是工具用错了。
func failCode(mode string, agg Aggregate, c Comparison) int {
	if c.Kind == KindForeignBaseline || c.Kind == KindNoOverlap {
		return 2
	}
	switch mode {
	case "failure":
		if agg.Failed+agg.MissingSnapshots > 0 {
			return 1
		}
	case "regression":
		if c.Regressed == nil {
			return 2
		}
		if *c.Regressed {
			return 1
		}
	}
	return 0
}

type outcome struct {
	suite   Suite
	results []CaseResult
	agg     Aggregate
	cmp     Comparison
}

func evaluate(e *registry.Env) (outcome, error) {
	args := e.Args
	suitePath, input := toolutil.Val(args, "--suite", ""), toolutil.Val(args, "--input", "")
	if suitePath == "" || (input == "") != toolutil.Has(args, "--live") {
		return outcome{}, toolErr("--suite 必填，--input 与 --live 二选一（--describe 看用法）")
	}
	s, err := LoadSuite(suitePath)
	if err != nil {
		return outcome{}, err
	}
	var snaps map[string]Snapshot
	if input == "" {
		snaps, err = live(e, s)
	} else {
		snaps, err = LoadSnapshots(input)
	}
	if err != nil {
		return outcome{}, err
	}
	rs, err := Judge(s, snaps)
	if err != nil {
		return outcome{}, err
	}
	b, err := loadBaseline(toolutil.Val(args, "--baseline", ""))
	if err != nil {
		return outcome{}, err
	}
	return outcome{s, rs, Count(rs), Compare(s, rs, b)}, nil
}

func run(e *registry.Env) int {
	fallback := "never"
	if toolutil.Has(e.Args, "--live") {
		fallback = "failure"
	}
	mode := toolutil.Val(e.Args, "--fail-on", fallback)
	if mode != "never" && mode != "failure" && mode != "regression" {
		fmt.Fprintf(e.Stderr, "🔴 agent-eval：--fail-on 只支持 never | failure | regression，收到 %s\n", mode)
		return 2
	}
	o, err := evaluate(e)
	if err != nil {
		fmt.Fprintf(e.Stderr, "🔴 agent-eval：%v\n", err)
		return 2
	}
	if out := toolutil.Val(e.Args, "--baseline-out", ""); out != "" {
		if err := writeBaseline(out, ToBaseline(o.suite, o.results)); err != nil {
			fmt.Fprintf(e.Stderr, "🔴 agent-eval：写基线失败：%v\n", err)
			return 2
		}
	}
	toolutil.PrintJSON(e.Stdout, map[string]any{
		"live": toolutil.Has(e.Args, "--live"), "schema_version": "1", "tool": Name, "measurement_version": MeasurementVersion,
		"summary":   fmt.Sprintf("评估 %d 道黄金题：通过 %d、失败 %d、缺快照 %d", o.agg.Cases, o.agg.Passed, o.agg.Failed, o.agg.MissingSnapshots),
		"suite":     map[string]any{"id": o.suite.ID, "agent_id": o.suite.AgentID, "cases": len(o.suite.Cases)},
		"aggregate": o.agg, "comparison": o.cmp, "cases": o.results,
		"privacy": map[string]bool{"answers_retained": false, "payloads_retained": false},
	})
	code := failCode(mode, o.agg, o.cmp)
	if code == 2 {
		fmt.Fprintf(e.Stderr, "🔴 agent-eval：基线不可比（%s：%s）——查不到不等于没退化\n", o.cmp.Kind, o.cmp.Reason)
	}
	return code
}
