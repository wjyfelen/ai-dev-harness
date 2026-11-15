package promo

import "errors"

// AddOn lets a buyer whose qualifying subtotal reaches Threshold buy Item at
// OfferPrice, at most Limit units per order ("add 1.00 to get X").
type AddOn struct {
	ID         string
	Threshold  int64
	Item       Line // Price is the regular price
	OfferPrice int64
	Limit      int64
}

// Add-on errors.
var (
	ErrAddOnThreshold = errors.New("add-on offer needs a higher qualifying subtotal")
	ErrAddOnLimit     = errors.New("add-on quantity exceeds the per-order limit")
)

// ApplyAddOn adds qty units at the offer price. The add-on line is marked
// SourceAddOn so it neither counts towards this threshold nor any other
// promotion's (otherwise buying the add-on could unlock itself or a coupon).
func ApplyAddOn(a AddOn, o Order, qty int64) (Order, error) {
	if o.Subtotal(CountsForThreshold) < a.Threshold {
		return o, ErrAddOnThreshold
	}
	if qty < 1 || qty > a.Limit {
		return o, ErrAddOnLimit
	}
	item := a.Item
	item.Price, item.Qty, item.Source = a.OfferPrice, qty, SourceAddOn
	o.Lines = append(append([]Line(nil), o.Lines...), item)
	return o, nil
}
