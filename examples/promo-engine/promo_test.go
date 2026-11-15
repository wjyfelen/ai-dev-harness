package promo

import (
	"errors"
	"sync"
	"testing"
	"time"
)

var (
	t0    = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	valid = Template{StartAt: t0.Add(-time.Hour), EndAt: t0.Add(time.Hour)}
)

func tpl(f func(*Template)) Template { t := valid; f(&t); return t }

func cart(lines ...Line) Order { return Order{ID: "o1", Lines: lines} }

func line(sku, cat string, price, qty int64) Line {
	return Line{SKU: sku, Category: cat, Price: price, Qty: qty}
}

func TestTransition(t *testing.T) {
	cases := []struct {
		name  string
		from  State
		ev    Event
		now   time.Time
		want  State
		isErr bool
	}{
		{"lock an available coupon", StateAvailable, EventLock, t0, StateLocked, false},
		{"payment failed releases it", StateLocked, EventRelease, t0, StateAvailable, false},
		{"payment succeeded uses it", StateLocked, EventConfirm, t0, StateUsed, false},
		{"refund before expiry returns it", StateUsed, EventRefund, t0, StateAvailable, false},
		{"refund after expiry voids it", StateUsed, EventRefund, t0.Add(2 * time.Hour), StateVoided, false},
		{"a used coupon cannot be locked again", StateUsed, EventLock, t0, StateUsed, true},
		{"an expired coupon stays expired", StateExpired, EventRelease, t0, StateExpired, true},
	}
	for _, c := range cases {
		cp := Coupon{Template: valid, State: c.from}
		if c.from != StateAvailable {
			cp.OrderID = "o1"
		}
		err := Transition(&cp, c.ev, "o1", c.now)
		if (err != nil) != c.isErr || cp.State != c.want {
			t.Errorf("%s: state %v err %v", c.name, cp.State, err)
		}
	}
}

func TestLockIsIdempotentAndOwned(t *testing.T) {
	cp := Coupon{Template: valid}
	for attempt := 1; attempt <= 2; attempt++ { // a retried checkout locks again
		if err := Lock(&cp, "o1", t0); err != nil {
			t.Fatalf("lock attempt %d for the same order must succeed: %v", attempt, err)
		}
	}
	if err := Lock(&cp, "o2", t0); !errors.Is(err, ErrTransition) {
		t.Fatalf("another order must not take a locked coupon: %v", err)
	}
	if err := Transition(&cp, EventRelease, "o2", t0); !errors.Is(err, ErrTransition) {
		t.Fatalf("another order must not release it: %v", err)
	}
}

func TestEligible(t *testing.T) {
	food := tpl(func(t *Template) {
		t.Type, t.Threshold, t.Amount, t.Categories = CouponThreshold, 100, 20, []string{"food"}
	})
	cases := []struct {
		name string
		c    Coupon
		o    Order
		want Reason
	}{
		{"ok", Coupon{Template: food}, cart(line("a", "food", 60, 2)), OK},
		{"locked", Coupon{Template: food, State: StateLocked}, cart(line("a", "food", 60, 2)), NotAvailable},
		{"not started", Coupon{Template: tpl(func(t *Template) { t.StartAt = t0.Add(time.Minute) })}, cart(line("a", "x", 1, 1)), NotStarted},
		{"ended", Coupon{Template: tpl(func(t *Template) { t.EndAt = t0 })}, cart(line("a", "x", 1, 1)), Ended},
		{"no item in scope", Coupon{Template: food}, cart(line("a", "toy", 500, 1)), OutOfScope},
		{"below threshold", Coupon{Template: food}, cart(line("a", "food", 99, 1)), BelowThreshold},
		{"gift does not count", Coupon{Template: food}, cart(line("a", "food", 60, 1), Line{SKU: "g", Category: "food", Price: 60, Qty: 1, Source: SourceGift}), BelowThreshold},
		{"only promo-added lines in scope", Coupon{Template: food}, cart(Line{SKU: "g", Category: "food", Price: 0, Qty: 1, Source: SourceGift}), NothingToReduce},
	}
	for _, c := range cases {
		if got := Eligible(c.c, c.o, t0); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}

func TestCouponDiscount(t *testing.T) {
	cases := []struct {
		name string
		t    Template
		base int64
		want int64
	}{
		{"fixed", Template{Type: CouponFixed, Amount: 500}, 2000, 500},
		{"fixed never exceeds the base", Template{Type: CouponFixed, Amount: 500}, 300, 300},
		{"threshold met", Template{Type: CouponThreshold, Threshold: 1000, Amount: 200}, 1000, 200},
		{"threshold not met", Template{Type: CouponThreshold, Threshold: 1000, Amount: 200}, 999, 0},
		{"percent rounds down", Template{Type: CouponPercent, PercentOff: 15}, 999, 149},
		{"percent capped", Template{Type: CouponPercent, PercentOff: 50, Cap: 300}, 2000, 300},
	}
	for _, c := range cases {
		if got := CouponDiscount(c.t, c.base); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestAllocateAddsUpExactly(t *testing.T) {
	cases := [][]int64{{100, 100, 100}, {1, 2, 3, 4}, {999, 1}, {0, 0}, {7}}
	for _, w := range cases {
		parts := Allocate(100, w)
		if want := map[bool]int64{true: 0, false: 100}[sum(w) == 0]; sum(parts) != want {
			t.Errorf("weights %v: parts %v sum %d", w, parts, sum(parts))
		}
	}
	if got := Allocate(10, []int64{1, 1, 1}); got[0] != 4 && got[1] != 4 && got[2] != 4 {
		t.Errorf("leftover must go to one line: %v", got)
	}
}

func TestRefundAmount(t *testing.T) {
	l := line("a", "food", 300, 3) // 900, of which 90 was discount
	cases := []struct{ qty, want int64 }{{1, 270}, {3, 810}, {0, 0}}
	for _, c := range cases {
		if got := RefundAmount(l, 90, c.qty); got != c.want {
			t.Errorf("refund %d units: got %d want %d", c.qty, got, c.want)
		}
	}
}

func TestStackCoupons(t *testing.T) {
	o := cart(line("a", "food", 1000, 1), line("b", "toy", 1000, 1))
	coupons := []Coupon{
		{ID: "c1", Template: tpl(func(t *Template) { t.Type, t.Amount, t.Group = CouponFixed, 300, "platform" })},
		{ID: "c2", Template: tpl(func(t *Template) { t.Type, t.Amount, t.Group = CouponFixed, 900, "platform" })},
		{ID: "c3", Template: tpl(func(t *Template) { t.Type, t.PercentOff, t.Categories = CouponPercent, 10, []string{"food"} })},
	}
	got := StackCoupons(o, coupons, t0)
	if len(got) != 2 || got[0].CouponID != "c1" || got[1].CouponID != "c3" {
		t.Fatalf("same group is exclusive, other coupons stack: %+v", got)
	}
	// c3 is computed on what food costs after c1's share (1000-150), not on 1000.
	if got[1].Discount != 85 || got[1].PerLine[1] != 0 {
		t.Fatalf("second coupon must use the remaining eligible base: %+v", got[1])
	}
}

func TestStackNeverExceedsOrder(t *testing.T) {
	o := cart(line("a", "x", 100, 1))
	big := func(id string) Coupon {
		return Coupon{ID: id, Template: tpl(func(t *Template) { t.Type, t.Amount = CouponFixed, 80 })}
	}
	var total int64
	for _, a := range StackCoupons(o, []Coupon{big("a"), big("b")}, t0) {
		total += a.Discount
	}
	if total != 100 {
		t.Fatalf("stacked discount %d must stop at the order amount 100", total)
	}
}

func TestGift(t *testing.T) {
	f := GiftOffer{ID: "f", Threshold: 500, Gift: line("gift", "x", 99, 1), Stock: NewStock(1)}
	o, added := ApplyGift(f, cart(line("a", "x", 500, 1)))
	if !added || len(o.Lines) != 2 || o.Lines[1].Price != 0 || o.Lines[1].Source != SourceGift {
		t.Fatalf("gift line at price 0 expected: %+v", o.Lines)
	}
	if _, again := ApplyGift(f, Order{ID: "o1", Lines: o.Lines[:1]}); !again || f.Stock.Left() != 0 {
		t.Fatal("re-applying for the same order must not take a second gift")
	}
	if _, other := ApplyGift(f, Order{ID: "o2", Lines: o.Lines[:1]}); other {
		t.Fatal("no gift left for another order")
	}
	if _, low := ApplyGift(GiftOffer{Threshold: 500}, cart(line("a", "x", 499, 1))); low {
		t.Fatal("below threshold gets no gift")
	}
	trig := GiftOffer{TriggerSKU: "a", Gift: line("g", "x", 1, 1)}
	if _, ok := ApplyGift(trig, cart(line("a", "x", 1, 1))); !ok {
		t.Fatal("buying the trigger SKU earns the gift")
	}
}

func TestAddOn(t *testing.T) {
	a := AddOn{Threshold: 1000, Item: line("cup", "x", 500, 1), OfferPrice: 100, Limit: 1}
	o, err := ApplyAddOn(a, cart(line("a", "x", 1000, 1)), 1)
	if err != nil || o.Lines[1].Price != 100 || o.Lines[1].Source != SourceAddOn {
		t.Fatalf("add-on at the offer price expected: %v %+v", err, o.Lines)
	}
	if _, err := ApplyAddOn(a, cart(line("a", "x", 999, 1)), 1); !errors.Is(err, ErrAddOnThreshold) {
		t.Fatalf("below threshold: %v", err)
	}
	if _, err := ApplyAddOn(a, cart(line("a", "x", 1000, 1)), 2); !errors.Is(err, ErrAddOnLimit) {
		t.Fatalf("over the limit: %v", err)
	}
	if o.Subtotal(CountsForThreshold) != 1000 {
		t.Fatal("the add-on line must not count towards thresholds")
	}
}

func TestExpandCombo(t *testing.T) {
	c := Combo{Parts: []Line{line("burger", "food", 500, 1), line("fries", "food", 200, 2)}, Price: 777}
	lines, err := ExpandCombo(c)
	var total int64
	for _, l := range lines {
		total += l.Amount()
	}
	if err != nil || total != 777 || lines[0].Source != SourceBundle {
		t.Fatalf("parts must add up to the bundle price: %v %+v", err, lines)
	}
	if len(lines) != len(c.Parts) || lines[1].SKU != "fries" || lines[1].Qty != 1 {
		t.Fatalf("one line per part, Qty 1 even for a part bought twice: %+v", lines)
	}
	if _, err := ExpandCombo(Combo{Parts: []Line{line("a", "x", 1, 1)}, Price: 2}); !errors.Is(err, ErrComboPrice) {
		t.Fatalf("bundle above its parts: %v", err)
	}
}

func TestStockNeverOversells(t *testing.T) {
	s := NewStock(10)
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if s.Reserve(string(rune('a'+i%26))+string(rune('0'+i/26)), 1) {
				mu.Lock()
				won++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if won != 10 || s.Left() != 0 {
		t.Fatalf("100 buyers, 10 units: %d won, %d left", won, s.Left())
	}
	s.Release("a0")
	s.Release("a0")
	if s.Left() > 1 {
		t.Fatalf("release twice must give back once: %d left", s.Left())
	}
}

func TestCouponsSkipPromotionLines(t *testing.T) {
	o := cart(line("a", "food", 1000, 1),
		Line{SKU: "b", Category: "food", Price: 500, Qty: 1, Source: SourceBundle},
		Line{SKU: "c", Category: "food", Price: 100, Qty: 1, Source: SourceAddOn})
	pct := Coupon{ID: "p", Template: tpl(func(t *Template) { t.Type, t.PercentOff = CouponPercent, 10 })}
	got := StackCoupons(o, []Coupon{pct}, t0)
	if len(got) != 1 || got[0].Discount != 100 || got[0].PerLine[1] != 0 || got[0].PerLine[2] != 0 {
		t.Fatalf("bundle and add-on lines must take no coupon discount: %+v", got)
	}
}
