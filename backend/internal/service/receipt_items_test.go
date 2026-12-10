package service

import (
	"testing"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/orderline"
)

// Deposit lines carry a ParentLineID like config children but must nest as a
// priced "Depot" sub-line, not collapse to a title-only child.
func TestBuildReceiptItemsNestsPricedDeposit(t *testing.T) {
	product := &ent.OrderLine{ID: "line_beer", Title: "Bier", Quantity: 2, UnitPriceCents: 500, LineType: orderline.LineTypeSimple}
	deposit := &ent.OrderLine{ID: "line_dep", Title: "Depot — Bier", Quantity: 2, UnitPriceCents: 200, LineType: orderline.LineTypeDeposit, ParentLineID: strptr("line_beer")}

	items := buildReceiptItems([]*ent.OrderLine{product, deposit})

	if len(items) != 1 {
		t.Fatalf("deposit must nest, not add a top-level line; got %d lines", len(items))
	}
	if len(items[0].Children) != 1 {
		t.Fatalf("want 1 nested deposit child, got %+v", items[0].Children)
	}
	dep := items[0].Children[0]
	if dep.Title != "Depot" || dep.Cents != 200 || dep.Quantity != 2 {
		t.Fatalf("deposit child should be a priced 'Depot' line: %+v", dep)
	}
}

// Bundle components stay nested as title-only sub-lines, labelled "<slot>: <choice>".
func TestBuildReceiptItemsKeepsConfigChildren(t *testing.T) {
	product := &ent.OrderLine{ID: "line_fries", Title: "Menu", Quantity: 1, UnitPriceCents: 500, LineType: orderline.LineTypeBundle}
	extra := &ent.OrderLine{ID: "line_sauce", Title: "Extra Sauce", Quantity: 1, LineType: orderline.LineTypeComponent, ParentLineID: strptr("line_fries"), BundleSlotName: strptr("Beilage")}

	items := buildReceiptItems([]*ent.OrderLine{product, extra})

	if len(items) != 1 {
		t.Fatalf("config child must not become a top-level line; got %d lines", len(items))
	}
	if len(items[0].Children) != 1 || items[0].Children[0].Title != "Beilage: Extra Sauce" {
		t.Fatalf("config child should be labelled '<slot>: <choice>': %+v", items[0])
	}
	if items[0].Children[0].Cents != 0 {
		t.Fatalf("config child must stay title-only (no price), got %+v", items[0].Children[0])
	}
}

func TestReceiptShowsACouponDiscountUnderItsLine(t *testing.T) {
	coupon := "c1"
	burger := &ent.OrderLine{ID: "l1", Title: "Burger", Quantity: 2, UnitPriceCents: 1200, LineType: orderline.LineTypeSimple,
		DiscountedUnits: 1, DiscountCents: 1200, CouponID: &coupon}
	items := buildReceiptItems([]*ent.OrderLine{burger})
	if len(items) != 1 || len(items[0].Children) != 1 {
		t.Fatalf("expected one line with a discount child, got %+v", items)
	}
	d := items[0].Children[0]
	if d.Title != "Rabatt" || d.Quantity != 1 || d.Cents != -1200 {
		t.Fatalf("unexpected discount line %+v", d)
	}
	if got := formatCHF(-50); got != "CHF -0.50" {
		t.Fatalf("formatCHF(-50) = %q", got)
	}
}
