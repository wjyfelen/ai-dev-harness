package promo

// Line is one order line. Price is the unit price in minor units.
type Line struct {
	SKU      string
	Category string
	Price    int64
	Qty      int64
	// Source marks lines that a promotion added (gift, add-on, bundle part);
	// such lines never count towards another promotion's threshold.
	Source LineSource
}

// LineSource says where an order line came from.
type LineSource int

// Line sources.
const (
	SourceCart   LineSource = iota // put in the cart by the buyer
	SourceGift                     // added by a gift promotion at price 0
	SourceAddOn                    // added through an add-on offer
	SourceBundle                   // component of a combo bundle
)

// Amount is the line total before discounts.
func (l Line) Amount() int64 { return l.Price * l.Qty }

// Order is what promotions are evaluated against.
type Order struct {
	ID    string
	Lines []Line
}

// Subtotal sums the lines selected by keep.
func (o Order) Subtotal(keep func(Line) bool) int64 {
	var sum int64
	for _, l := range o.Lines {
		if keep(l) {
			sum += l.Amount()
		}
	}
	return sum
}

// CountsForThreshold reports whether a line may count towards a threshold:
// only lines the buyer put in the cart do. Counting promotion-added lines
// would let a promotion qualify itself (a gift raising the subtotal that
// unlocked the gift).
func CountsForThreshold(l Line) bool { return l.Source == SourceCart }
