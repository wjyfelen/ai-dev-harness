package promo

import (
	"errors"
	"testing"
	"time"
)

func TestTemplateLifecycle(t *testing.T) {
	steps := []struct {
		name  string
		ev    TemplateEvent
		actor string
		want  TemplateStatus
		err   error
	}{
		{"submit a draft", TemplateSubmit, "alice", TemplatePending, nil},
		{"reject sends it back to draft", TemplateReject, "bob", TemplateDraft, nil},
		{"submit again", TemplateSubmit, "alice", TemplatePending, nil},
		// @positive-control: the creator approving their own template must be refused.
		{"creator cannot approve", TemplateApprove, "alice", TemplatePending, ErrSelfApproval},
		{"another member approves", TemplateApprove, "bob", TemplateApproved, nil},
		{"pause", TemplatePause, "ops", TemplatePaused, nil},
		{"resume", TemplateResume, "ops", TemplateApproved, nil},
		{"terminate", TemplateTerminate, "ops", TemplateTerminated, nil},
		{"terminated has no way out", TemplateResume, "ops", TemplateTerminated, ErrTransition},
	}
	tp := Template{ID: "t1", CreatedBy: "alice"}
	for _, s := range steps {
		err := TransitionTemplate(&tp, s.ev, s.actor)
		if tp.Status != s.want || !errors.Is(err, s.err) {
			t.Fatalf("%s: status %s err %v", s.name, tp.Status, err)
		}
	}
	if tp.ApprovedBy != "bob" {
		t.Fatalf("approver recorded: %q", tp.ApprovedBy)
	}
}

func TestEditableOnlyAsDraft(t *testing.T) {
	for st := TemplateDraft; st <= TemplateTerminated; st++ {
		if got := Editable(Template{Status: st}); got != (st == TemplateDraft) {
			t.Errorf("%s editable = %v", st, got)
		}
	}
}

func TestIssue(t *testing.T) {
	live := tpl(func(t *Template) { t.ID, t.Status = "t1", TemplateApproved })
	s := NewStock(1)
	c, err := Issue(live, s, "u1", t0)
	if err != nil || c.State != StateAvailable || c.ID != "t1/u1" {
		t.Fatalf("issue to u1: %+v %v", c, err)
	}
	if again, err := Issue(live, s, "u1", t0); err != nil || again.ID != c.ID || s.Left() != 0 {
		t.Fatalf("a retry returns the same coupon without taking stock: %v left %d", err, s.Left())
	}
	if _, err := Issue(live, s, "u2", t0); !errors.Is(err, ErrSoldOut) {
		t.Fatalf("no stock left for u2: %v", err)
	}
	cases := []struct {
		name string
		tp   Template
		now  time.Time
	}{
		{"draft does not issue", tpl(func(t *Template) { t.Status = TemplateDraft }), t0},
		{"paused does not issue", tpl(func(t *Template) { t.Status = TemplatePaused }), t0},
		{"terminated does not issue", tpl(func(t *Template) { t.Status = TemplateTerminated }), t0},
		{"past its end does not issue", live, t0.Add(2 * time.Hour)},
	}
	for _, c := range cases {
		if _, err := Issue(c.tp, NewStock(5), "u9", c.now); !errors.Is(err, ErrNotIssuable) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}
