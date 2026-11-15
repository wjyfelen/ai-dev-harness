package review_accuracy_weekly

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var (
	fixedNow  = time.Date(2020, 9, 28, 2, 0, 0, 0, time.UTC)
	week40    = "auto/review-accuracy-2020-W40"
	outFileRe = regexp.MustCompile(`写成 jsonl 到 (\S+?)，`)
)

func jsonl(rows ...map[string]any) string {
	var b strings.Builder
	for _, r := range rows {
		x, _ := json.Marshal(r)
		b.Write(append(x, '\n'))
	}
	return b.String()
}

func labelsOut(prompt string, rows ...map[string]any) AgentResult {
	f := outFileRe.FindStringSubmatch(prompt)[1]
	_ = os.WriteFile(f, []byte(strings.TrimSuffix(jsonl(rows...), "\n")), 0o600)
	return AgentResult{}
}

func defaultLabels() []map[string]any {
	return []map[string]any{
		{"reviewId": "t1", "gate": "②", "item": 0, "verdict": "否掉", "decidedBy": "user", "errorType": "E1", "evidence": "本来就这样", "file": nil},
		{"reviewId": "t1", "item": -1, "okCount": 1},
	}
}

const (
	draftOK  = "```json\n{\"mr\":{\"iid\":9,\"url\":\"u9\",\"branch\":\"auto/review-accuracy-2020-W40\"},\"reason\":\"\"}\n```"
	reviewOK = "```json\n{\"kept\":1,\"removed\":0,\"empty\":false}\n```"
)

func baseClaude(prompt string, _ time.Duration) AgentResult {
	switch {
	case strings.Contains(prompt, "打标签腿"):
		return labelsOut(prompt, defaultLabels()...)
	case strings.Contains(prompt, "起草腿"):
		return AgentResult{Stdout: draftOK}
	case strings.Contains(prompt, "复核腿"):
		return AgentResult{Stdout: reviewOK}
	}
	return AgentResult{Status: 1}
}

func gitlabFor(mr func() map[string]any) func(string, string, any) (any, error) {
	return func(m, p string, _ any) (any, error) {
		switch {
		case strings.Contains(p, "merge_requests?"):
			return []any{}, nil
		case strings.HasSuffix(p, "merge_requests/9"):
			return mr(), nil
		}
		return map[string]any{}, nil
	}
}

func okMR() map[string]any {
	return map[string]any{"state": "opened", "source_branch": week40, "head_pipeline": map[string]any{"status": "success"}}
}

// withPost：编排器自己开 MR，假 gitlab 对 POST 一律回 iid 9。
func withPost(g func(string, string, any) (any, error)) func(string, string, any) (any, error) {
	return func(m, p string, b any) (any, error) {
		if m == "POST" {
			return map[string]any{"iid": 9.0, "web_url": "u9"}, nil
		}
		return g(m, p, b)
	}
}

type harness struct {
	t    *testing.T
	sent []string
	tmp  string
	opts Opts
}

func newHarness(t *testing.T) *harness {
	h := &harness{t: t, tmp: t.TempDir()}
	h.opts = Opts{StateRoot: h.tmp, Days: 7, Project: "team/rules", RepoDir: "/r", MemoryFiles: []string{"rules/review-memory.md"}}
	return h
}

func (h *harness) raw() Deps {
	return Deps{
		Extract: func(out string, _ int) error {
			return os.WriteFile(out, []byte(jsonl(map[string]any{"id": "t1", "description": "Review x", "report": "r", "window": []any{}, "shas": []any{}, "anchors": map[string]any{"repo": nil}})), 0o600)
		},
		Claude: baseClaude,
		Diff: DiffDeps{
			Resolve: func(string, string, []string, string) (string, string, string) { return "ref_unresolved", "", "" },
			DiffAt:  func(string, string, float64, string, string, string) string { return "ref_unresolved" },
		},
		GitLab:       gitlabFor(okMR),
		Notify:       func(s string) { h.sent = append(h.sent, s) },
		ReadRepoFile: func(string) (string, bool) { return "", false },
		Now:          func() time.Time { return fixedNow },
		Sleep:        func(time.Duration) {},
	}
}

func (h *harness) base(over func(*Deps)) Deps {
	d := h.raw()
	if over != nil {
		over(&d)
	}
	d.GitLab = withPost(d.GitLab)
	return d
}

func (h *harness) run(d Deps, o Opts) *Result {
	h.t.Helper()
	h.sent = nil
	r, err := RunWeek(d, o)
	if err != nil {
		h.t.Fatalf("RunWeek 异常：%v", err)
	}
	return r
}

func (h *harness) sentHas(s string) bool {
	for _, x := range h.sent {
		if strings.Contains(x, s) {
			return true
		}
	}
	return false
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

type check struct {
	name string
	ok   bool
}

func report(t *testing.T, cases []check) {
	t.Helper()
	for _, c := range cases {
		if !c.ok {
			t.Errorf("FAIL %s", c.name)
		}
	}
}

// 用例表（全假依赖）。
func TestRunWeekMain(t *testing.T) {
	h := newHarness(t)
	var cs []check
	// @positive-control: 全链路假依赖跑不出 mr-opened = 编排坏了
	r := h.run(h.base(nil), h.opts)
	cs = append(cs, check{"正常一周 → mr-opened 且通知带链接", all(r.Outcome == "mr-opened", r.MR.IID == 9.0, h.sentHas("u9"))})
	_ = os.WriteFile(filepath.Join(r.Dir, "calibration.md"), []byte("HUMAN"), 0o600)
	r = h.run(h.base(nil), h.opts)
	cs = append(cs, check{"同周重跑保留人工 calibration.md", readFile(filepath.Join(r.Dir, "calibration.md")) == "HUMAN"})

	w41 := "auto/review-accuracy-2020-W41"
	r = h.run(h.base(func(d *Deps) {
		d.Claude = func(p string, to time.Duration) AgentResult {
			if strings.Contains(p, "起草腿") {
				return AgentResult{Stdout: strings.ReplaceAll(draftOK, week40, w41)}
			}
			return baseClaude(p, to)
		}
		d.GitLab = gitlabFor(func() map[string]any { m := okMR(); m["source_branch"] = w41; return m })
	}), h.opts)
	cs = append(cs, check{"起草腿声称的 MR 分支与实际不符 → failed", r.Outcome == "failed"})

	// 🔴 核心用例：起草腿自称与 GitLab 实际「自洽」（都是 W39），但都不是本周该开的 W40——必须比本周计算出的分支
	w39 := "auto/review-accuracy-2020-W39"
	r = h.run(h.base(func(d *Deps) {
		d.Claude = func(p string, to time.Duration) AgentResult {
			if strings.Contains(p, "起草腿") {
				return AgentResult{Stdout: strings.ReplaceAll(draftOK, week40, w39)}
			}
			return baseClaude(p, to)
		}
		d.GitLab = gitlabFor(func() map[string]any { m := okMR(); m["source_branch"] = w39; return m })
	}), h.opts)
	cs = append(cs, check{"起草腿自称与 GitLab 自洽但都不是本周分支 → failed", all(r.Outcome == "failed", strings.Contains(strings.Join(r.Reasons, ""), "本周应为="+week40))})

	r = h.run(h.base(func(d *Deps) {
		d.Claude = func(p string, to time.Duration) AgentResult {
			if strings.Contains(p, "打标签腿") {
				long := ("PRIVATE-TOKEN: glpat-abcDEF1234567890xyz " + strings.Repeat("x", 300))[:200]
				return labelsOut(p, map[string]any{"reviewId": "t1", "gate": "②", "item": 0, "verdict": "否掉", "decidedBy": "user", "errorType": "E1", "evidence": long, "file": nil},
					map[string]any{"reviewId": "t1", "item": -1, "okCount": 1})
			}
			return baseClaude(p, to)
		}
	}), h.opts)
	var item0 map[string]any
	for _, l := range strings.Split(readFile(filepath.Join(r.Dir, "labels.jsonl")), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["item"] == 0.0 {
			item0 = m
		}
	}
	ev, _ := item0["evidence"].(string)
	cs = append(cs, check{"file:null 的证据同样脱敏截断", all(item0 != nil, len([]rune(ev)) <= 81, !strings.Contains(ev, "abcDEF"))})
	report(t, cs)
}

func TestRunWeekEdges(t *testing.T) {
	h := newHarness(t)
	var cs []check
	emptyExtract := func(d *Deps) { d.Extract = func(out string, _ int) error { return os.WriteFile(out, nil, 0o600) } }
	r := h.run(h.base(emptyExtract), h.opts)
	cs = append(cs, check{"没有 Agent 调用 → no-data，通知文案不同于失败", all(r.Outcome == "no-data", len(h.sent) == 1, strings.Contains(h.sent[0], "本周无 review 数据"))})
	cal := h.opts
	cal.Calibrate = true
	r = h.run(h.base(emptyExtract), cal)
	cs = append(cs, check{"F6 calibrate + no-data → 不发通知", all(r.Outcome == "no-data", len(h.sent) == 0)})
	r = h.run(h.base(func(d *Deps) { d.Extract = func(string, int) error { return nil } }), h.opts)
	cs = append(cs, check{"提取没写文件 → failed 且通知提取失败", all(r.Outcome == "failed", h.sentHas("提取失败"))})

	var calls []string
	notify := func(m string) { calls = append(calls, m) }
	ReportMainError(errString("boom"), Opts{DryRun: true}, notify)
	cs = append(cs, check{"F6：reportMainError 在 dry-run 下不 notify", len(calls) == 0})
	ReportMainError(errString("boom"), Opts{Calibrate: true}, notify)
	cs = append(cs, check{"F6：reportMainError 在 calibrate 下不 notify", len(calls) == 0})
	msg := ReportMainError(errString("boom"), Opts{}, notify)
	cs = append(cs, check{"F6：reportMainError 在正常模式下 notify 恰好一次", all(len(calls) == 1, calls[0] == msg, msg == "boom")})

	r = h.run(h.base(func(d *Deps) { d.Claude = func(string, time.Duration) AgentResult { return AgentResult{} } }), h.opts)
	cs = append(cs, check{"打标签腿退出 0 但没写 labels → failed（不许当无改进）", all(r.Outcome == "failed", strings.Contains(strings.Join(r.Reasons, ","), "labels"))})
	draftWith := func(out string) func(*Deps) {
		return func(d *Deps) {
			d.Claude = func(p string, to time.Duration) AgentResult {
				if strings.Contains(p, "起草腿") {
					return AgentResult{Stdout: out}
				}
				return baseClaude(p, to)
			}
		}
	}
	r = h.run(h.base(draftWith("```json\n{\"mr\":null,\"reason\":\"无可起草\"}\n```")), h.opts)
	cs = append(cs, check{"起草腿说无改进 → no-improvement，通知附报告路径", all(r.Outcome == "no-improvement", h.sentHas(r.Dir), h.sentHas("无可起草"))})
	r = h.run(h.base(draftWith("一些解释但没有 JSON")), h.opts)
	cs = append(cs, check{"起草腿输出不是 JSON → failed", r.Outcome == "failed"})
	dry := h.opts
	dry.DryRun = true
	r = h.run(h.base(nil), dry)
	cs = append(cs, check{"dry-run 不起草、不开 MR、不发消息", all(r.Outcome == "no-improvement", len(h.sent) == 0, r.Stats != nil)})
	report(t, cs)
}

type errString string

func (e errString) Error() string { return string(e) }

func TestCalibrate(t *testing.T) {
	h := newHarness(t)
	cal := h.opts
	cal.Calibrate = true
	var cs []check
	r := h.run(h.base(nil), cal)
	txt := readFile(filepath.Join(r.Dir, "calibration.md"))
	cs = append(cs, check{"calibrate 写出抽样表且不起草", all(strings.Contains(txt, "意见原文"), strings.Contains(txt, "人工结论"), len(h.sent) == 0)})
	_ = os.WriteFile(filepath.Join(r.Dir, "calibration.md"), []byte("HUMAN"), 0o600)
	r = h.run(h.base(nil), cal)
	ts := regexp.MustCompile(`calibration-\d{6}\.md$`).MatchString(r.Calibration)
	cs = append(cs, check{"calibrate 不覆盖已存在的 calibration.md，另写带时间戳文件",
		readFile(filepath.Join(r.Dir, "calibration.md")) == "HUMAN" && ts && strings.Contains(readFile(r.Calibration), "意见原文")})
	r = h.run(h.base(func(d *Deps) {
		d.Claude = func(p string, to time.Duration) AgentResult {
			if strings.Contains(p, "打标签腿") {
				return labelsOut(p, map[string]any{"reviewId": "t1", "gate": "②", "item": 0, "verdict": "否掉", "decidedBy": "user", "errorType": "E1", "evidence": "本来就这样", "file": nil, "text": "a|b\nc"},
					map[string]any{"reviewId": "t1", "item": -1, "okCount": 1})
			}
			return baseClaude(p, to)
		}
	}), cal)
	rows := strings.Split(strings.TrimSpace(readFile(r.Calibration)), "\n")
	cs = append(cs, check{"calibrate 表格单元格转义 | 与换行", all(len(rows) == 3, strings.Contains(rows[2], `a\|b c`))})
	// 抽样上限 20 条
	var many []map[string]any
	for i := 0; i < 30; i++ {
		many = append(many, map[string]any{"reviewId": "t1", "item": float64(i), "verdict": "采纳", "file": nil})
	}
	_ = os.Remove(filepath.Join(r.Dir, "calibration.md"))
	r = h.run(h.base(func(d *Deps) {
		d.Claude = func(p string, to time.Duration) AgentResult {
			if strings.Contains(p, "打标签腿") {
				return labelsOut(p, many...)
			}
			return baseClaude(p, to)
		}
	}), cal)
	cs = append(cs, check{"抽样最多 20 条", len(strings.Split(strings.TrimSpace(readFile(r.Calibration)), "\n")) == 22})
	report(t, cs)
}

func sequenced(fn func(call int) map[string]any) func(string, string, any) (any, error) {
	call := 0
	return gitlabFor(func() map[string]any { call++; return fn(call) })
}

func pipe(sha, st string) map[string]any { return map[string]any{"sha": sha, "status": st} }

func mr(sha string, hp map[string]any) map[string]any {
	m := map[string]any{"state": "opened", "source_branch": week40, "sha": sha}
	if hp != nil {
		m["head_pipeline"] = hp
	}
	return m
}

func TestPolling(t *testing.T) {
	h := newHarness(t)
	var cs []check
	r := h.run(h.base(func(d *Deps) {
		d.GitLab = sequenced(func(c int) map[string]any {
			switch c {
			case 1:
				return mr("shaOld", pipe("shaOld", "success"))
			case 2:
				return mr("shaNew", pipe("shaOld", "success"))
			case 3:
				return mr("shaNew", pipe("shaNew", "running"))
			}
			return mr("shaNew", pipe("shaNew", "success"))
		})
	}), h.opts)
	cs = append(cs, check{"F1 轮询不复用复核腿之前的 MR 快照，报告新 sha 那次流水线", all(r.Outcome == "mr-opened", r.Pipeline == "success", r.PipelineSha == "shaNew")})
	r = h.run(h.base(func(d *Deps) {
		d.GitLab = sequenced(func(c int) map[string]any {
			switch c {
			case 1:
				return mr("shaOld", nil)
			case 2:
				return mr("shaNew", pipe("shaOld", "failed"))
			}
			return mr("shaNew", pipe("shaNew", "success"))
		})
	}), h.opts)
	cs = append(cs, check{"F1 ①：旧 sha 的 failed 不能提前劫持结果，追上新 sha 才报 success", all(r.Pipeline == "success", r.PipelineSha == "shaNew")})
	r = h.run(h.base(func(d *Deps) {
		d.GitLab = sequenced(func(c int) map[string]any {
			if c == 1 {
				return mr("shaOld", nil)
			}
			return mr("shaNew", pipe("shaOld", "success"))
		})
	}), h.opts)
	cs = append(cs, check{"F1 ②：流水线 40 轮都追不上当前提交 → 不许报 success，reasons 要提未对上",
		all(r.Pipeline != "success", strings.Contains(strings.Join(r.Reasons, ""), "未对上"), h.sentHas("不是绿的"))})
	h.run(h.base(func(d *Deps) {
		d.GitLab = sequenced(func(c int) map[string]any {
			m := mr("s", pipe("s", "success"))
			if c > 1 {
				m["state"] = "merged"
			}
			return m
		})
	}), h.opts)
	cs = append(cs, check{"F5 轮询结束发现 MR 已 merged → 通知含状态异常", h.sentHas("状态异常")})
	sleeps := 0
	r = h.run(h.base(func(d *Deps) {
		d.GitLab = gitlabFor(func() map[string]any { return mr("s", nil) })
		d.Sleep = func(time.Duration) { sleeps++ }
	}), h.opts)
	cs = append(cs, check{"没有流水线 → 最多等 4 次 none 就报 none", all(r.Pipeline == "none", sleeps == 3)})
	report(t, cs)
}

func TestCallSitesAndRecords(t *testing.T) {
	h := newHarness(t)
	var cs []check
	var captured float64 = -1
	var resolvedShas []string
	r := h.run(h.base(func(d *Deps) {
		d.Extract = func(out string, _ int) error {
			return os.WriteFile(out, []byte(jsonl(map[string]any{"id": "t1", "ts": "2020-09-27T00:00:00Z", "shas": []any{"abc1234"}, "anchors": map[string]any{"repo": "R", "branch": "feat"}})), 0o600)
		}
		d.Claude = func(p string, to time.Duration) AgentResult {
			if strings.Contains(p, "打标签腿") {
				return labelsOut(p, map[string]any{"reviewId": "t1", "gate": "②", "item": 0, "verdict": "否掉", "decidedBy": "user", "errorType": "E1", "evidence": "x", "file": "a.go", "line": "12"},
					map[string]any{"reviewId": "t1", "item": -1, "okCount": 1})
			}
			return baseClaude(p, to)
		}
		d.Diff = DiffDeps{
			Resolve: func(repo, ts string, shas []string, branch string) (string, string, string) {
				resolvedShas = shas
				return "ok", "a", "b"
			},
			DiffAt: func(_, _ string, line float64, _, _, _ string) string { captured = line; return "unchanged" },
		}
	}), h.opts)
	cs = append(cs, check{"F3 call site：weekly 传给 diffAt 的 line 转成数字", all(captured == 12, len(resolvedShas) == 1, r.Outcome == "mr-opened")})
	seen := ""
	h.run(h.base(func(d *Deps) {
		d.ReviewClaude = func(p string, _ time.Duration) AgentResult { seen = p; return AgentResult{Stdout: reviewOK} }
	}), h.opts)
	cs = append(cs, check{"F8 复核腿 prompt 带上 extract.jsonl 路径", strings.Contains(seen, "extract.jsonl")})
	var posted map[string]any
	r = h.run(h.raw2(func(m, p string, b any) (any, error) {
		if m == "POST" {
			posted, _ = b.(map[string]any)
			return map[string]any{"iid": 9.0, "web_url": "u9"}, nil
		}
		return gitlabFor(okMR)(m, p, b)
	}), h.opts)
	cs = append(cs, check{"编排器开 MR，source_branch = 本周分支，标题带周前缀", r.Outcome == "mr-opened" && posted["source_branch"] == week40 &&
		strings.HasPrefix(posted["title"].(string), "review-accuracy 2020-W40:")})
	var puts []any
	h.run(h.base(func(d *Deps) {
		d.ReviewClaude = func(string, time.Duration) AgentResult {
			return AgentResult{Stdout: "```json\n{\"kept\":0,\"removed\":1,\"empty\":true,\"note\":\"删掉 Bearer abc.def\"}\n```"}
		}
		d.GitLab = func(m, p string, b any) (any, error) {
			if m == "PUT" {
				puts = append(puts, b)
			}
			return gitlabFor(okMR)(m, p, b)
		}
	}), h.opts)
	note, _ := json.Marshal(puts)
	cs = append(cs, check{"复核删空 → 追加脱敏说明并关闭 MR", len(puts) == 2 && strings.Contains(string(note), "## Review Agent 复核") &&
		!strings.Contains(string(note), "abc.def") && strings.Contains(string(note), `"state_event":"close"`) && h.sentHas("已关闭 !9")})
	// 12 周保留：造一个 13 周前的目录，跑完应被删
	old := filepath.Join(h.tmp, "2020-W26")
	_ = os.MkdirAll(old, 0o700)
	keep := filepath.Join(h.tmp, "2020-W28")
	_ = os.MkdirAll(keep, 0o700)
	h.run(h.base(nil), h.opts)
	_, errOld := os.Stat(old)
	_, errKeep := os.Stat(keep)
	cs = append(cs, check{"超过 12 周的目录被删，12 周内的保留", all(os.IsNotExist(errOld), errKeep == nil)})
	report(t, cs)
}

// raw2 是不包 withPost 的依赖（POST 由调用方自己处理）。
func (h *harness) raw2(g func(string, string, any) (any, error)) Deps {
	d := h.raw()
	d.GitLab = g
	return d
}

func TestRunWeekGitLabError(t *testing.T) {
	h := newHarness(t)
	d := h.base(nil)
	d.GitLab = func(string, string, any) (any, error) { return nil, errString("未配置 gitlab.url / GITLAB_TOKEN") }
	if _, err := RunWeek(d, h.opts); err == nil {
		t.Error("GitLab 不可用 → 运行异常，不许当无改进")
	}
}
