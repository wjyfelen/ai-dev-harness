package promo

import (
	"slices"
	"time"
)

// Reason explains why a coupon cannot be used. Showing the buyer the reason,
// not just "unavailable", removes most support questions.
type Reason string

// Reasons, checked in this order: the first failing check is reported.
const (
	OK              Reason = ""
	NotAvailable    Reason = "coupon is locked, used, expired or voided"
	NotStarted      Reason = "validity period has not started"
	Ended           Reason = "validity period has ended"
	OutOfScope      Reason = "no item in the order is in the coupon's categories"
	NothingToReduce Reason = "eligible subtotal is zero"
	BelowThreshold  Reason = "eligible subtotal is below the threshold"
)

// Eligible decides whether c can be applied to o at now, and why not.
// Only buyer-added lines in scope count (see CountsForThreshold).
func Eligible(c Coupon, o Order, now time.Time) Reason {
	t := c.Template
	switch {
	case c.State != StateAvailable:
		return NotAvailable
	case now.Before(t.StartAt):
		return NotStarted
	case !now.Before(t.EndAt):
		return Ended
	}
	base := o.Subtotal(func(l Line) bool { return CountsForThreshold(l) && inScope(t, l) })
	switch {
	case base == 0 && !anyInScope(t, o):
		return OutOfScope
	case base == 0:
		return NothingToReduce
	case t.Type == CouponThreshold && base < t.Threshold:
		return BelowThreshold
	}
	return OK
}

func inScope(t Template, l Line) bool {
	return len(t.Categories) == 0 || slices.Contains(t.Categories, l.Category)
}

func anyInScope(t Template, o Order) bool {
	return slices.ContainsFunc(o.Lines, func(l Line) bool { return inScope(t, l) })
}
