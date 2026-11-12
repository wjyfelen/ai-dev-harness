package reviewacc

import (
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

// Verdicts 是判定的六种取值（顺序即 counts 的输出顺序）。
var Verdicts = []string{"采纳", "否掉", "范围外另开", "存疑未决", "没人处理", "无法判定"}

// Acc 是一组意见的准确率与分母。
type Acc struct {
	Accuracy *float64 `json:"accuracy"`
	N        int      `json:"n"`
}

// Consistency 是模型判定与代码改没改的一致性。
type Consistency struct {
	Agree    int `json:"agree"`
	Conflict int `json:"conflict"`
}

// Delta 是周环比。
type Delta struct {
	Accuracy *float64 `json:"accuracy"`
}

// Stats 是 review-accuracy-stats 的输出（键序固定）。
type Stats struct {
	Accuracy      *float64             `json:"accuracy"`
	Counts        *toolutil.OrderedMap `json:"counts"`
	UnhandledRate *float64             `json:"unhandledRate"`
	ByGate        *toolutil.OrderedMap `json:"byGate"`
	ByDecider     *toolutil.OrderedMap `json:"byDecider"`
	ByErrorType   *toolutil.OrderedMap `json:"byErrorType"`
	Consistency   Consistency          `json:"consistency"`
	Delta         Delta                `json:"delta"`
}

// PrevStats 是上周 stats.json 里用得到的部分。
type PrevStats struct {
	Accuracy    *float64       `json:"accuracy"`
	ByErrorType map[string]int `json:"byErrorType"`
}

func ratio(a, b int) *float64 {
	if b == 0 {
		return nil
	}
	v := float64(a) / float64(b)
	return &v
}

// IsSummary 判一行是不是「每个 review 一行」的 okCount 汇总行（item === -1）。
func IsSummary(x map[string]any) bool {
	f, ok := x["item"].(float64)
	return ok && f == -1
}

func verdictOf(x map[string]any) string { s, _ := x["verdict"].(string); return s }

func acc(xs []map[string]any) Acc {
	g, n := 0, 0
	for _, x := range xs {
		switch verdictOf(x) {
		case "采纳", "范围外另开":
			g++
			n++
		case "否掉":
			n++
		}
	}
	return Acc{Accuracy: ratio(g, n), N: n}
}

// okCountOf 认两种拼法：判据文档 §二 写 ok_count（下划线），打标签 prompt 让模型写 okCount（驼峰）。
func okCountOf(x map[string]any) float64 {
	if v, ok := x["okCount"].(float64); ok {
		return v
	}
	if v, ok := x["ok_count"].(float64); ok {
		return v
	}
	return 0
}

func group(real []map[string]any, key string) *toolutil.OrderedMap {
	buckets := toolutil.NewOrderedMap()
	for _, x := range real {
		v, ok := x[key]
		if !ok || v == nil {
			continue
		}
		k := toolutil.JSString(v)
		cur, _ := buckets.Get(k)
		xs, _ := cur.([]map[string]any)
		buckets.Set(k, append(xs, x))
	}
	out := toolutil.NewOrderedMap()
	for _, k := range buckets.Keys {
		out.Set(k, acc(buckets.Vals[k].([]map[string]any)))
	}
	return out
}

func consistency(real []map[string]any) Consistency {
	var c Consistency
	for _, x := range real {
		d, _ := x["diffStatus"].(string)
		switch v := verdictOf(x); {
		case v == "采纳" && d == "changed", v == "否掉" && d == "unchanged":
			c.Agree++
		case v == "采纳" && d == "unchanged", v == "否掉" && d == "changed":
			c.Conflict++
		}
	}
	return c
}

// byErrorType 是否掉意见的错误类型计数（键序 = 首次出现顺序）。
func byErrorType(real []map[string]any) *toolutil.OrderedMap {
	out := toolutil.NewOrderedMap()
	for _, x := range real {
		if et := x["errorType"]; verdictOf(x) == "否掉" && toolutil.Truthy(et) {
			k := toolutil.JSString(et)
			n, _ := out.Get(k)
			c, _ := n.(int)
			out.Set(k, c+1)
		}
	}
	return out
}

// ComputeStats 按固定口径算准确率：（采纳 + 范围外另开）÷（采纳 + 范围外另开 + 否掉）；
// 存疑 / 无法判定 / 已核无问题不进分子分母；没人处理不进准确率，比例单列。prev 可为 nil。
func ComputeStats(items []map[string]any, prev *PrevStats) Stats {
	var real []map[string]any
	ok := 0.0
	for _, x := range items {
		if IsSummary(x) {
			ok += okCountOf(x)
			continue
		}
		real = append(real, x)
	}
	counts := toolutil.NewOrderedMap()
	vc := map[string]int{}
	for _, x := range real {
		vc[verdictOf(x)]++
	}
	for _, v := range Verdicts {
		counts.Set(v, vc[v])
	}
	counts.Set("已核无问题", ok)
	byErr := byErrorType(real)
	a := acc(real)
	s := Stats{Accuracy: a.Accuracy, Counts: counts, UnhandledRate: ratio(vc["没人处理"], len(real)),
		ByGate: group(real, "gate"), ByDecider: group(real, "decidedBy"), ByErrorType: byErr,
		Consistency: consistency(real)}
	if a.Accuracy != nil && prev != nil && prev.Accuracy != nil {
		d := *a.Accuracy - *prev.Accuracy
		s.Delta.Accuracy = &d
	}
	return s
}
