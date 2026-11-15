package agent_eval

import (
	"fmt"
	"path"
	"strings"
)

// CaseResult 是一道题的判定：passed / failed / missing_snapshot。缺快照判不了，按失败记，不当通过。
type CaseResult struct {
	ID         string    `json:"id"`
	Status     string    `json:"status"`
	Assertions []Verdict `json:"assertions"`
}

// Aggregate 是一次判定的计数。
type Aggregate struct {
	Cases            int `json:"cases"`
	Passed           int `json:"passed"`
	Failed           int `json:"failed"`
	MissingSnapshots int `json:"missing_snapshots"`
}

// Judge 逐题逐断言判定。快照的 agent_id 与题目不一致是工具坏了（拿错了快照）。
func Judge(s Suite, snaps map[string]Snapshot) ([]CaseResult, error) {
	out := make([]CaseResult, 0, len(s.Cases))
	for _, c := range s.Cases {
		snap, ok := snaps[c.ID]
		if !ok {
			out = append(out, CaseResult{ID: c.ID, Status: "missing_snapshot", Assertions: []Verdict{}})
			continue
		}
		if snap.AgentID != "" && snap.AgentID != c.AgentID {
			return nil, toolErr("快照 %s 的 agent_id（%s）与题目（%s）不一致", snap.file, snap.AgentID, c.AgentID)
		}
		r := CaseResult{ID: c.ID, Status: "passed"}
		for _, a := range c.Assertions {
			v := Evaluate(a, snap)
			if !v.Pass {
				r.Status = "failed"
			}
			r.Assertions = append(r.Assertions, v)
		}
		out = append(out, r)
	}
	return out, nil
}

// Count 汇总判定结果。
func Count(rs []CaseResult) Aggregate {
	a := Aggregate{Cases: len(rs)}
	for _, r := range rs {
		switch r.Status {
		case "passed":
			a.Passed++
		case "failed":
			a.Failed++
		default:
			a.MissingSnapshots++
		}
	}
	return a
}

// Baseline 是一次已知良好的判定，冻结成逐题逐断言的结论矩阵。只存结论，不存回答正文。
type Baseline struct {
	SchemaVersion      string                  `json:"schema_version"`
	Suite              string                  `json:"suite"`
	AgentID            string                  `json:"agent_id"`
	MeasurementVersion int                     `json:"measurement_version"`
	Cases              map[string]BaselineCase `json:"cases"`
}

// BaselineCase 是一道题在基线里的结论。
type BaselineCase struct {
	Status     string          `json:"status"`
	Assertions map[string]bool `json:"assertions"`
}

// ToBaseline 把本次判定写成基线。
func ToBaseline(s Suite, rs []CaseResult) Baseline {
	b := Baseline{SchemaVersion: "1", Suite: s.ID, AgentID: s.AgentID, MeasurementVersion: MeasurementVersion, Cases: map[string]BaselineCase{}}
	for _, r := range rs {
		m := map[string]bool{}
		for _, v := range r.Assertions {
			m[v.ID] = v.Pass
		}
		b.Cases[r.ID] = BaselineCase{Status: r.Status, Assertions: m}
	}
	return b
}

// Comparison 是与基线的比较。Regressed 为 nil 表示不可比：没有基线、基线为空、尺子版本不一致、
// 基线属于别的套件或 agent、或与本次题目零重叠。Reason 写明不可比的原因。
// 「查不到」与「没退化」必须能分开，否则一次口径变更会被静默放行。
type Comparison struct {
	Kind                string              `json:"comparison_kind"`
	Reason              string              `json:"reason,omitempty"`
	Regressed           *bool               `json:"regressed"`
	RegressedCases      []string            `json:"regressed_cases"`
	RegressedAssertions []map[string]string `json:"regressed_assertions"`
}

// 不可比的种类中，属于「拿错了基线」的两种：无论 --fail-on 取什么都按工具坏了处理（退出码 2）。
const (
	KindForeignBaseline = "foreign_baseline" // 基线的 suite / agent_id 与本次套件不一致
	KindNoOverlap       = "no_overlap"       // 本次题目与基线题号零重叠，一道都比不了
)

// Compare 与基线比较：基线里通过、这次没通过，就是退化；基线里没有的新题不算退化。
// 基线属于别的套件或 agent、或与本次题目零重叠时判不可比（Regressed 为 nil），绝不报「没退化」。
func Compare(s Suite, rs []CaseResult, b *Baseline) Comparison {
	c := Comparison{RegressedCases: []string{}, RegressedAssertions: []map[string]string{}}
	if kind, reason := incomparable(s, rs, b); kind != "" {
		c.Kind, c.Reason = kind, reason
		return c
	}
	c.Kind = "regression_check"
	for _, r := range rs {
		if base, ok := b.Cases[r.ID]; ok {
			c.addRegressions(r, base)
		}
	}
	reg := len(c.RegressedCases) > 0 || len(c.RegressedAssertions) > 0
	c.Regressed = &reg
	return c
}

// suiteName 取套件目录名作比较口径：同一套件可能以相对、带 ./ 或绝对路径传入，整串比会误判外来。
func suiteName(id string) string {
	return path.Base(path.Clean(strings.ReplaceAll(id, "\\", "/")))
}

// incomparable 判基线能不能和本次判定比；能比返回空 kind。
func incomparable(s Suite, rs []CaseResult, b *Baseline) (kind, reason string) {
	switch {
	case b == nil:
		return "no_baseline", "没有提供基线"
	case len(b.Cases) == 0:
		return "empty_baseline", "基线里一道题都没有"
	case b.MeasurementVersion != MeasurementVersion:
		return "measurement_changed", fmt.Sprintf("基线尺子版本 %d，当前 %d", b.MeasurementVersion, MeasurementVersion)
	case suiteName(b.Suite) != suiteName(s.ID) || b.AgentID != s.AgentID:
		return KindForeignBaseline, fmt.Sprintf("基线属于 suite=%q agent_id=%q，本次是 suite=%q agent_id=%q", b.Suite, b.AgentID, s.ID, s.AgentID)
	}
	for _, r := range rs {
		if _, ok := b.Cases[r.ID]; ok {
			return "", ""
		}
	}
	return KindNoOverlap, fmt.Sprintf("本次 %d 道题与基线 %d 道题题号零重叠", len(rs), len(b.Cases))
}

// addRegressions 记下一道题相对基线的退化：整题从通过变不通过，或某条断言从通过变失败。
func (c *Comparison) addRegressions(r CaseResult, base BaselineCase) {
	if base.Status == "passed" && r.Status != "passed" {
		c.RegressedCases = append(c.RegressedCases, r.ID)
	}
	for _, v := range r.Assertions {
		if base.Assertions[v.ID] && !v.Pass {
			c.RegressedAssertions = append(c.RegressedAssertions, map[string]string{"case": r.ID, "assertion": v.ID})
		}
	}
}
