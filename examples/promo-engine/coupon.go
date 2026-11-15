package promo

import (
	"errors"
	"fmt"
	"time"
)

// CouponType is how a coupon computes its discount.
type CouponType int

// Coupon types.
const (
	CouponFixed     CouponType = iota // fixed amount off, e.g. 5.00 off
	CouponThreshold                   // amount off once the eligible subtotal reaches Threshold ("spend 100, save 20")
	CouponPercent                     // percentage off, optionally capped
)

// Template is the coupon definition shared by every issued copy (sometimes
// called a coupon batch).
type Template struct {
	ID         string
	Type       CouponType
	Amount     int64    // fixed / threshold: amount off
	Threshold  int64    // threshold: minimum eligible subtotal
	PercentOff int64    // percent: 1..100
	Cap        int64    // percent: maximum discount, 0 = no cap
	Categories []string // empty = every category
	StartAt    time.Time
	EndAt      time.Time
	Group      string         // stacking group, see StackCoupons
	Status     TemplateStatus // lifecycle of the template itself, see TransitionTemplate
	CreatedBy  string
	ApprovedBy string
}

// State is the lifecycle state of one issued coupon.
type State int

// Coupon states.
const (
	StateAvailable State = iota // issued, can be used
	StateLocked                 // held by an order awaiting payment
	StateUsed                   // order paid
	StateExpired                // validity ended before use
	StateVoided                 // withdrawn by the operator or after a refund past expiry
)

func (s State) String() string {
	return [...]string{"available", "locked", "used", "expired", "voided"}[s]
}

// Event moves a coupon between states.
type Event int

// Coupon events.
const (
	EventLock    Event = iota // order placed
	EventRelease              // payment failed or timed out
	EventConfirm              // payment succeeded
	EventRefund               // order refunded
	EventExpire               // validity ended
	EventVoid                 // withdrawn
)

// ErrTransition is returned for an event the current state does not accept.
var ErrTransition = errors.New("illegal coupon state transition")

// transitions is the whole state machine; anything not listed is illegal.
var transitions = map[State]map[Event]State{
	StateAvailable: {EventLock: StateLocked, EventExpire: StateExpired, EventVoid: StateVoided},
	StateLocked:    {EventRelease: StateAvailable, EventConfirm: StateUsed},
	StateUsed:      {EventRefund: StateAvailable},
}

// Coupon is one copy held by one user.
type Coupon struct {
	ID       string
	Template Template
	State    State
	OrderID  string // set while locked or used
}

// Transition applies an event. Refunding returns the coupon only while its
// template is still valid; after EndAt a refund voids it instead, so a refund
// can never resurrect an expired coupon.
func Transition(c *Coupon, e Event, orderID string, now time.Time) error {
	next, ok := transitions[c.State][e]
	if !ok {
		return fmt.Errorf("%w: %s on %v", ErrTransition, c.State, e)
	}
	if c.State != StateAvailable && c.OrderID != orderID {
		return fmt.Errorf("%w: coupon belongs to order %q, not %q", ErrTransition, c.OrderID, orderID)
	}
	if e == EventRefund && !now.Before(c.Template.EndAt) {
		next = StateVoided
	}
	c.State = next
	c.OrderID = orderID
	if next == StateAvailable || next == StateVoided {
		c.OrderID = ""
	}
	return nil
}

// Lock holds the coupon for an order. Locking again for the same order is
// a no-op, so a retried checkout does not fail; a real store needs the same
// guarantee from a conditional update (WHERE state = 'available').
func Lock(c *Coupon, orderID string, now time.Time) error {
	if c.State == StateLocked && c.OrderID == orderID {
		return nil
	}
	return Transition(c, EventLock, orderID, now)
}
