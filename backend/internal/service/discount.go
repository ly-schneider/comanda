package service

import (
	"sort"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/coupon"
	"backend/internal/generated/ent/orderline"
)

// lineDiscount is what a coupon takes off one order line: Units units at
// UnitCents each.
type lineDiscount struct {
	LineID    string
	ProductID string
	Units     int
	UnitCents int64
}

func (d lineDiscount) cents() int64 { return int64(d.Units) * d.UnitCents }

// unitDiscount rounds to the nearest rappen.
func unitDiscount(priceCents int64, percent int) int64 {
	return (priceCents*int64(percent) + 50) / 100
}

// discountableLine says whether a coupon may discount the line: a product the
// guest picked (no deposit, no bundle component), with a price, and no
// discount yet.
func discountableLine(l *ent.OrderLine) bool {
	if l.ParentLineID != nil || l.CouponID != nil || l.Quantity <= 0 || l.UnitPriceCents <= 0 {
		return false
	}
	return l.LineType == orderline.LineTypeSimple || l.LineType == orderline.LineTypeBundle
}

// planDiscount spreads a coupon over the order's lines. An items coupon takes
// up to units[product] units of each product, the dearest units first; an
// order coupon takes every unit.
func planDiscount(lines []*ent.OrderLine, scope coupon.Scope, percent int, units map[string]int) []lineDiscount {
	eligible := make([]*ent.OrderLine, 0, len(lines))
	for _, l := range lines {
		if discountableLine(l) {
			eligible = append(eligible, l)
		}
	}
	sort.SliceStable(eligible, func(a, b int) bool {
		return eligible[a].UnitPriceCents > eligible[b].UnitPriceCents
	})

	left := make(map[string]int, len(units))
	for id, n := range units {
		left[id] = n
	}
	var out []lineDiscount
	for _, l := range eligible {
		n := l.Quantity
		if scope == coupon.ScopeItems {
			n = min(n, left[l.ProductID])
			left[l.ProductID] -= n
		}
		per := unitDiscount(l.UnitPriceCents, percent)
		if n <= 0 || per <= 0 {
			continue
		}
		out = append(out, lineDiscount{LineID: l.ID, ProductID: l.ProductID, Units: n, UnitCents: per})
	}
	return out
}

func totalDiscount(plan []lineDiscount) int64 {
	var sum int64
	for _, d := range plan {
		sum += d.cents()
	}
	return sum
}

// unitsByProduct counts the planned units per product.
func unitsByProduct(plan []lineDiscount) map[string]int {
	out := make(map[string]int, len(plan))
	for _, d := range plan {
		out[d.ProductID] += d.Units
	}
	return out
}

// LineRefundCents is what refunding qty more units of a line pays back when
// already units were refunded before: the paid units go first, then the
// discounted ones at their price after the discount.
func LineRefundCents(l *ent.OrderLine, already, qty int) int64 {
	return lineValueCents(l, already+qty) - lineValueCents(l, already)
}

// lineValueCents is what the first n refunded units of a line are worth.
func lineValueCents(l *ent.OrderLine, n int) int64 {
	paid := l.Quantity - l.DiscountedUnits
	if n <= paid {
		return int64(n) * l.UnitPriceCents
	}
	var per int64
	if l.DiscountedUnits > 0 {
		per = l.DiscountCents / int64(l.DiscountedUnits)
	}
	free := min(n-paid, l.DiscountedUnits)
	return int64(paid)*l.UnitPriceCents + int64(free)*(l.UnitPriceCents-per)
}

// DiscountedUnitsReturned is how many of a line's discounted units came back
// once returned units were refunded in total: paid units come back first.
func DiscountedUnitsReturned(l *ent.OrderLine, returned int) int {
	paid := l.Quantity - l.DiscountedUnits
	return max(0, min(returned-paid, l.DiscountedUnits))
}
