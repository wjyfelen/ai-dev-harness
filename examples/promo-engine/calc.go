package promo

// CouponDiscount computes the discount of t on an eligible base amount.
// Rules: a percentage rounds down to the minor unit (never gives away more
// than the rate); a cap limits it; no discount ever exceeds the base, so the
// payable amount cannot go negative.
func CouponDiscount(t Template, base int64) int64 {
	var d int64
	switch t.Type {
	case CouponFixed:
		d = t.Amount
	case CouponThreshold:
		if base >= t.Threshold {
			d = t.Amount
		}
	case CouponPercent:
		d = base * t.PercentOff / 100 // integer division = round down
		if t.Cap > 0 && d > t.Cap {
			d = t.Cap
		}
	}
	return min(d, base)
}
