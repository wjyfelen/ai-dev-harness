package promo

import "errors"

// Combo sells Parts together at Price.
type Combo struct {
	ID    string
	Parts []Line // Price of each part is its regular unit price, Qty its count in the bundle
	Price int64
}

// ErrComboPrice is returned when the bundle costs more than its parts.
var ErrComboPrice = errors.New("combo price must not exceed the sum of its parts")

// ExpandCombo turns one bundle into exactly one line per part (component). The bundle discount
// (regular total minus bundle price) is spread over the parts in proportion
// to their regular amounts, so the part lines add up to the bundle price
// exactly. Each part becomes a single line with Qty 1 and Price = that part's
// whole share, even when the part has Qty > 1 (two fries stay one line), so no
// cent is lost to per-unit rounding. A partial refund pays back a whole part
// line. Bundle lines are marked SourceBundle: the bundle
// price is already a discount, so they neither count towards thresholds nor
// take coupon discounts (see StackCoupons).
func ExpandCombo(c Combo) ([]Line, error) {
	weights := make([]int64, len(c.Parts))
	var regular int64
	for i, p := range c.Parts {
		weights[i] = p.Amount()
		regular += weights[i]
	}
	if c.Price > regular {
		return nil, ErrComboPrice
	}
	shares := Allocate(regular-c.Price, weights)
	out := make([]Line, len(c.Parts))
	for i, p := range c.Parts {
		p.Price, p.Qty, p.Source = p.Amount()-shares[i], 1, SourceBundle
		out[i] = p
	}
	return out, nil
}
