package promo

// GiftOffer gives Gift for free once the qualifying subtotal reaches Threshold
// (or once any line of TriggerSKU is in the cart, when set).
type GiftOffer struct {
	ID         string
	Threshold  int64
	TriggerSKU string
	Gift       Line // Price is the gift's list price, kept for allocation and reporting
	Stock      *Stock
}

// ApplyGift adds the gift line at price 0 when the order qualifies and gift
// stock can be taken for this order. The gift is added once per order, no
// matter how far the subtotal exceeds the threshold. The returned bool says
// whether the gift was added.
func ApplyGift(f GiftOffer, o Order) (Order, bool) {
	if !giftQualifies(f, o) {
		return o, false
	}
	if f.Stock != nil && !f.Stock.Reserve(o.ID+"/"+f.ID, 1) {
		return o, false // out of gifts: the order still goes through, without the gift
	}
	gift := f.Gift
	gift.Price, gift.Qty, gift.Source = 0, 1, SourceGift
	o.Lines = append(append([]Line(nil), o.Lines...), gift)
	return o, true
}

func giftQualifies(f GiftOffer, o Order) bool {
	if f.TriggerSKU != "" {
		for _, l := range o.Lines {
			if l.SKU == f.TriggerSKU && CountsForThreshold(l) {
				return true
			}
		}
		return false
	}
	return o.Subtotal(CountsForThreshold) >= f.Threshold
}
