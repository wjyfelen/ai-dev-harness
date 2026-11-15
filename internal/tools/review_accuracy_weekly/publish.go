package review_accuracy_weekly

import (
	"fmt"
	"strings"
	"time"

	"github.com/wjyfelen/ai-dev-harness/internal/reviewacc"
	"github.com/wjyfelen/ai-dev-harness/internal/toolutil"
)

func (w *week) mrPath(iid any) string {
	return "projects/" + w.proj + "/merge_requests/" + toolutil.TmplString(iid)
}

// openMrs 是上周及更早未合的本工具 MR。
func (w *week) openMrs() ([]reviewacc.OpenMR, error) {
	v, err := w.d.GitLab("GET", "projects/"+w.proj+"/merge_requests?state=opened&search=review-accuracy", nil)
	if err != nil {
		return nil, err
	}
	arr, err := asArray(v)
	if err != nil {
		return nil, err
	}
	out := []reviewacc.OpenMR{}
	for _, m := range arr {
		out = append(out, reviewacc.OpenMR{IID: m["iid"], Branch: m["source_branch"], Title: m["title"]})
	}
	return out, nil
}

// rmTexts：评审记忆的新条目编号要跨「主线 + 未合的本工具 MR」取最大值，否则两周的 MR 会撞号。
func (w *week) rmTexts(mrs []reviewacc.OpenMR) []string {
	prefix := ""
	if w.o.Remote != "" {
		prefix = w.o.Remote + "/"
	}
	var out []string
	read := func(ref string) {
		for _, mf := range w.o.MemoryFiles {
			if t, ok := w.d.ReadRepoFile(prefix + ref + ":" + mf); ok && t != "" {
				out = append(out, t)
			}
		}
	}
	for _, m := range mrs {
		read(toolutil.TmplString(m.Branch))
	}
	read(or(w.o.BaseBranch, "main"))
	return out
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func (w *week) history4w() map[string]int {
	h := map[string]int{}
	for k := 1; k <= 4; k++ {
		if s := w.statsOf(k); s != nil {
			for e, n := range s.ByErrorType {
				h[e] += n
			}
		}
	}
	return h
}

// publish 是 5~8 步：起草 → 开 MR → 复核 → 轮询流水线 → 通知。
func (w *week) publish() (*Result, error) {
	mrs, err := w.openMrs()
	if err != nil {
		return nil, err
	}
	dr := w.d.Claude(reviewacc.DraftPrompt(reviewacc.DraftOpts{LabelsFile: w.lab, StatsFile: w.sf, RmStart: reviewacc.NextRmNumber(w.rmTexts(mrs)),
		OpenMrs: mrs, History4w: w.history4w(), Doc: reviewacc.DOC, Branch: w.branch, RepoDir: w.o.RepoDir, Project: w.o.Project,
		Remote: w.o.Remote, BaseBranch: w.o.BaseBranch}), 90*time.Minute)
	dj := reviewacc.ParseModelJSON(dr.Stdout)
	if dj == nil {
		return w.fail(fmt.Sprintf("起草腿输出不是 JSON（退出码 %d）", dr.Status), fmt.Sprintf("🔴 review 准确率 %s：起草腿没有给出可解析的结果，见 %s", w.res.Week, w.res.Dir)), nil
	}
	djm := asObject(dj)
	if !toolutil.Truthy(djm["mr"]) {
		w.res.Outcome = "no-improvement"
		w.say(fmt.Sprintf("review 准确率 %s：本周无改进项（%s）。报告：%s", w.res.Week, reviewacc.Quote(toolutil.JSString(djm["reason"])), w.res.Dir))
		return w.res, nil
	}
	mr, ok, err := w.openMR(asObject(djm["mr"]))
	if err != nil || !ok {
		return w.res, err
	}
	if done, err := w.review(mr); done || err != nil {
		return w.res, err
	}
	return w.res, w.poll(mr)
}

// openMR（5.5）：起草腿只建分支并 push，MR 由编排器自己开（agent 拿不到 token）。
// 🔴 source_branch 用本周计算出的 branch，不用模型自报的——再回查 GitLab 核实是不是真开着、分支对不对。
func (w *week) openMR(draft map[string]any) (*MR, bool, error) {
	title := toolutil.JSString(draft["title"])
	prefix := "review-accuracy " + w.res.Week + ":"
	if !strings.HasPrefix(title, prefix) {
		title = prefix + " " + or(title, "评审改进")
	}
	cv, err := w.d.GitLab("POST", "projects/"+w.proj+"/merge_requests", map[string]any{
		"source_branch": w.branch, "target_branch": or(w.o.BaseBranch, "main"), "title": title,
		"description": reviewacc.Redact(toolutil.JSString(draft["description"])),
	})
	if err != nil {
		return nil, false, err
	}
	created := asObject(cv)
	iid := created["iid"]
	if !toolutil.Truthy(iid) { // 同周重跑：分支上已有开着的 MR → 复用
		if iid, err = w.existingMR(); err != nil {
			return nil, false, err
		}
	}
	if !toolutil.Truthy(iid) {
		why := "无回包"
		if toolutil.Truthy(created["message"]) {
			why = toolutil.JSString(created["message"])
		} else if toolutil.Truthy(created["error"]) {
			why = toolutil.JSString(created["error"])
		}
		w.fail(fmt.Sprintf("起草腿声称已 push %s，但开 MR 失败（%s）", w.branch, reviewacc.Quote(why)), fmt.Sprintf("🔴 review 准确率 %s：开 MR 失败，见 %s", w.res.Week, w.res.Dir))
		return nil, false, nil
	}
	return w.verifyMR(iid, created)
}

func (w *week) existingMR() (any, error) {
	v, err := w.d.GitLab("GET", "projects/"+w.proj+"/merge_requests?state=opened&source_branch="+toolutil.EncodeURIComponent(w.branch), nil)
	if err != nil {
		return nil, err
	}
	arr, err := asArray(v)
	if err != nil || len(arr) == 0 || arr[0] == nil {
		return nil, err
	}
	return arr[0]["iid"], nil
}

func (w *week) verifyMR(iid any, created map[string]any) (*MR, bool, error) {
	v, err := w.d.GitLab("GET", w.mrPath(iid), nil)
	if err != nil {
		return nil, false, err
	}
	chk := asObject(v)
	if strOf(chk, "state") != "opened" || strOf(chk, "source_branch") != w.branch {
		w.fail(fmt.Sprintf("!%s 核实不通过（state=%s，source_branch=%s，本周应为=%s）", toolutil.TmplString(iid),
			toolutil.TmplString(chk["state"]), toolutil.TmplString(chk["source_branch"]), w.branch),
			fmt.Sprintf("🔴 review 准确率 %s：MR 核实不通过，不可信，见 %s", w.res.Week, w.res.Dir))
		return nil, false, nil
	}
	url := chk["web_url"]
	if !toolutil.Truthy(url) {
		url = created["web_url"]
	}
	if !toolutil.Truthy(url) {
		url = "!" + toolutil.TmplString(iid)
	}
	return &MR{IID: iid, URL: url, Branch: w.branch}, true, nil
}

// review（6）：复核腿是独立调用点；保留 / 删除说明由编排器追加到 MR 描述（agent 拿不到 token）。
func (w *week) review(mr *MR) (bool, error) {
	rr := w.d.ReviewClaude(reviewacc.ReviewPrompt(reviewacc.ReviewOpts{Branch: w.branch, LabelsFile: w.lab, ExtractFile: w.ex, Doc: reviewacc.DOC}), 30*time.Minute)
	rv := reviewacc.ParseModelJSON(rr.Stdout)
	if rv == nil {
		w.res.Reasons = append(w.res.Reasons, fmt.Sprintf("复核腿输出不是 JSON（退出码 %d）——这周的 MR 没人核过", rr.Status))
		return false, nil
	}
	rj := asObject(rv)
	if toolutil.Truthy(rj["note"]) {
		cur, err := w.d.GitLab("GET", w.mrPath(mr.IID), nil)
		if err != nil {
			return false, err
		}
		desc := toolutil.JSString(asObject(cur)["description"]) + "\n\n## Review Agent 复核\n\n" + reviewacc.Redact(toolutil.JSString(rj["note"]))
		if _, err := w.d.GitLab("PUT", w.mrPath(mr.IID), map[string]any{"description": desc}); err != nil {
			return false, err
		}
	}
	if !toolutil.Truthy(rj["empty"]) {
		return false, nil
	}
	if _, err := w.d.GitLab("PUT", w.mrPath(mr.IID), map[string]any{"state_event": "close"}); err != nil {
		return false, err
	}
	w.res.Outcome = "no-improvement"
	w.say(fmt.Sprintf("review 准确率 %s：起草的改进全部被复核删除，已关闭 !%s。报告：%s", w.res.Week, toolutil.TmplString(mr.IID), w.res.Dir))
	return true, nil
}

var runningStatuses = map[string]bool{"running": true, "pending": true, "created": true, "preparing": true, "waiting_for_resource": true}

type mrSnap struct {
	state, status string
	sha, pipeSha  any
}

func (w *week) snap(mr *MR) (mrSnap, error) {
	v, err := w.d.GitLab("GET", w.mrPath(mr.IID), nil)
	if err != nil {
		return mrSnap{}, err
	}
	m := asObject(v)
	hp := asObject(m["head_pipeline"])
	st := strOf(hp, "status")
	if st == "" {
		st = "none"
	}
	return mrSnap{state: strOf(m, "state"), status: st, sha: m["sha"], pipeSha: hp["sha"]}, nil
}

// stale：流水线的 sha 必须等于 MR 当前 sha 才算数（复核腿可能已 push 新 commit）。
func (s mrSnap) stale() bool { return s.sha != nil && s.pipeSha != nil && s.pipeSha != s.sha }

// poll（7~8）：重新取 MR（不复用复核前的快照），轮询到终态；追不上当前提交不许报绿。
func (w *week) poll(mr *MR) error {
	w.res.MR, w.res.Outcome = mr, "mr-opened"
	s, err := w.snap(mr)
	if err != nil {
		return err
	}
	noneTries := 0
	for i := 0; i < 40; i++ {
		if !s.stale() {
			if s.status == "none" {
				if noneTries++; noneTries >= 4 {
					break
				}
			} else if !runningStatuses[s.status] {
				break
			}
		}
		w.d.Sleep(30 * time.Second)
		if s, err = w.snap(mr); err != nil {
			return err
		}
	}
	w.finish(mr, s)
	return nil
}

// finish 收尾：追不上当前提交不报绿；MR 状态异常单独报；发通知。
func (w *week) finish(mr *MR, s mrSnap) {
	w.res.Pipeline, w.res.PipelineSha = s.status, s.pipeSha
	if s.stale() {
		w.res.Reasons = append(w.res.Reasons, fmt.Sprintf("流水线未对上当前提交（MR sha %s，流水线 sha %s），轮询超时", toolutil.TmplString(s.sha), toolutil.TmplString(s.pipeSha)))
		w.res.Pipeline = "stale"
	}
	// 轮询结束时 MR 若已不是 opened——本工具从不合并，必然是人工或别的自动化动的手，单独报出来。
	if s.state != "" && s.state != "opened" {
		w.res.Reasons = append(w.res.Reasons, "MR 状态异常："+s.state+"（本工具从不合并）")
		w.say(fmt.Sprintf("🔴 review 准确率 %s：改进 MR 状态异常 %s，本工具从不合并", w.res.Week, s.state))
	}
	lines := []string{fmt.Sprintf("review 准确率 %s：改进 MR %s", w.res.Week, toolutil.TmplString(mr.URL))}
	pl := "流水线：" + w.res.Pipeline
	if w.res.Pipeline != "success" {
		pl += " —— 🔴 不是绿的，先别合"
	}
	lines = append(lines, pl)
	if len(w.res.Reasons) > 0 {
		lines = append(lines, "注意："+strings.Join(w.res.Reasons, "；"))
	}
	w.say(strings.Join(append(lines, "报告："+w.res.Dir), "\n"))
}
