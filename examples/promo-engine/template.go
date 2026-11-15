package promo

import (
	"errors"
	"fmt"
	"time"
)

// TemplateStatus is the lifecycle state of a coupon template (the definition
// operators create), as opposed to State, which belongs to one issued coupon.
type TemplateStatus int

// Template statuses.
const (
	TemplateDraft      TemplateStatus = iota // being edited; nothing can be issued
	TemplatePending                          // submitted, waiting for approval
	TemplateApproved                         // approved; coupons can be issued until EndAt
	TemplatePaused                           // issuing stopped for now; coupons already issued are unaffected
	TemplateTerminated                       // issuing stopped for good
)

func (s TemplateStatus) String() string {
	return [...]string{"draft", "pending", "approved", "paused", "terminated"}[s]
}

// TemplateEvent moves a template between statuses.
type TemplateEvent int

// Template events.
const (
	TemplateSubmit    TemplateEvent = iota // editor sends it for approval
	TemplateApprove                        // approver accepts it
	TemplateReject                         // approver sends it back for editing
	TemplatePause                          // operator stops issuing for now
	TemplateResume                         // operator starts issuing again
	TemplateTerminate                      // operator stops issuing for good
)

// Template lifecycle errors.
var (
	ErrSelfApproval = errors.New("a template cannot be approved by the member who created it")
	ErrNotIssuable  = errors.New("template is not issuing coupons")
	ErrSoldOut      = errors.New("no coupons left to issue")
)

var templateTransitions = map[TemplateStatus]map[TemplateEvent]TemplateStatus{
	TemplateDraft:    {TemplateSubmit: TemplatePending},
	TemplatePending:  {TemplateApprove: TemplateApproved, TemplateReject: TemplateDraft},
	TemplateApproved: {TemplatePause: TemplatePaused, TemplateTerminate: TemplateTerminated},
	TemplatePaused:   {TemplateResume: TemplateApproved, TemplateTerminate: TemplateTerminated},
}

// TransitionTemplate applies an event performed by actor. Approval needs a
// second person: the creator can never approve their own template, so every
// coupon that reaches buyers has been seen by two people. Terminated has no
// way out; to change an approved template's content, create a new one.
func TransitionTemplate(t *Template, e TemplateEvent, actor string) error {
	next, ok := templateTransitions[t.Status][e]
	if !ok {
		return fmt.Errorf("%w: template %s on event %d", ErrTransition, t.Status, e)
	}
	if e == TemplateApprove && actor == t.CreatedBy {
		return ErrSelfApproval
	}
	if e == TemplateApprove {
		t.ApprovedBy = actor
	}
	t.Status = next
	return nil
}

// Editable reports whether the template's content (amounts, scope, dates) may
// still change. Only a draft is editable: once submitted, what the approver
// saw is what goes out.
func Editable(t Template) bool { return t.Status == TemplateDraft }

// Issue gives user one coupon of t, taking one unit of stock. It is
// idempotent per (template, user): a retried request returns the same coupon
// without taking stock twice, which also enforces one coupon per user.
func Issue(t Template, stock *Stock, user string, now time.Time) (Coupon, error) {
	if t.Status != TemplateApproved || !now.Before(t.EndAt) {
		return Coupon{}, fmt.Errorf("%w: status %s", ErrNotIssuable, t.Status)
	}
	if !stock.Reserve(t.ID+"/"+user, 1) {
		return Coupon{}, ErrSoldOut
	}
	return Coupon{ID: t.ID + "/" + user, Template: t, State: StateAvailable}, nil
}
