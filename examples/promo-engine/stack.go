package promo

import "time"

// Stage orders how promotions apply. Item-level price changes come first,
// then order-level discounts on the resulting prices, so every discount is
// computed on what the buyer actually pays at that point.
type Stage int

// Stages, in application order.
const (
	StageBundle Stage = iota // combo bundles replace their parts' prices
	StageGift                // gifts and add-ons add lines (never counted in thresholds)
	StageCoupon              // order-level coupons, one per stacking group
)

// Applied is one coupon that made it through stacking.
type Applied struct {
	CouponID string
	Discount int64
	PerLine  []int64 // the discount allocated to each order line
}

// StackCoupons applies coupons in the given order of preference. Coupons in
// the same non-empty Group are mutually exclusive: only the first eligible one
// of each group applies. Each coupon is computed on the eligible base left
// after the coupons before it, so stacking can never discount more than the
// order is worth.
func StackCoupons(o Order, coupons []Coupon, now time.Time) []Applied {
	paid := make([]int64, len(o.Lines))
	for i, l := range o.Lines {
		paid[i] = l.Amount()
	}
	used := map[string]bool{}
	var out []Applied
	for _, c := range coupons {
		if (c.Template.Group != "" && used[c.Template.Group]) || Eligible(c, o, now) != OK {
			continue
		}
		weights := eligibleWeights(c.Template, o, paid)
		d := CouponDiscount(c.Template, sum(weights))
		if d == 0 {
			continue
		}
		per := Allocate(d, weights)
		for i := range paid {
			paid[i] -= per[i]
		}
		used[c.Template.Group] = c.Template.Group != ""
		out = append(out, Applied{CouponID: c.ID, Discount: d, PerLine: per})
	}
	return out
}

func eligibleWeights(t Template, o Order, paid []int64) []int64 {
	w := make([]int64, len(o.Lines))
	for i, l := range o.Lines {
		if CountsForThreshold(l) && inScope(t, l) {
			w[i] = paid[i]
		}
	}
	return w
}

func sum(v []int64) int64 {
	var s int64
	for _, x := range v {
		s += x
	}
	return s
}
