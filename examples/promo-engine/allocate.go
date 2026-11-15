package promo

// Allocate splits an order-level discount across lines in proportion to each
// line's weight (normally its amount). Rounding leftovers go to the line with
// the largest weight, so the parts always add up to the discount exactly.
// The per-line figures are what a partial refund pays back against.
func Allocate(discount int64, weights []int64) []int64 {
	out := make([]int64, len(weights))
	var total, given int64
	largest := -1
	for i, w := range weights {
		total += w
		if largest < 0 || w > weights[largest] {
			largest = i
		}
	}
	if total == 0 || discount == 0 {
		return out
	}
	for i, w := range weights {
		out[i] = discount * w / total
		given += out[i]
	}
	out[largest] += discount - given
	return out
}

// RefundAmount is what a refund of qty units of line i returns: the line's
// paid price for those units, i.e. its amount minus its share of every
// order-level discount, prorated by quantity and rounded down.
func RefundAmount(l Line, allocated, qty int64) int64 {
	if qty <= 0 || l.Qty == 0 {
		return 0
	}
	paid := l.Amount() - allocated
	return paid * qty / l.Qty
}
