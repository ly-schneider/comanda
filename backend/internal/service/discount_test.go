package service

import (
	"testing"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/coupon"
	"backend/internal/generated/ent/orderline"

	"github.com/stretchr/testify/require"
)

func orderLine(id, productID string, qty int, price int64) *ent.OrderLine {
	return &ent.OrderLine{ID: id, ProductID: productID, Quantity: qty, UnitPriceCents: price, LineType: orderline.LineTypeSimple}
}

func TestPlanDiscountTakesTheDearestUnitsOfEachProductFirst(t *testing.T) {
	lines := []*ent.OrderLine{
		orderLine("small", "burger", 2, 1000),
		orderLine("large", "burger", 1, 1400),
		orderLine("fries", "fries", 1, 500),
	}
	plan := planDiscount(lines, coupon.ScopeItems, 100, map[string]int{"burger": 2})
	require.Equal(t, []lineDiscount{
		{LineID: "large", ProductID: "burger", Units: 1, UnitCents: 1400},
		{LineID: "small", ProductID: "burger", Units: 1, UnitCents: 1000},
	}, plan)
	require.Equal(t, int64(2400), totalDiscount(plan))
	require.Equal(t, map[string]int{"burger": 2}, unitsByProduct(plan))
}

func TestPlanDiscountSkipsDepositsComponentsFreeAndAlreadyDiscountedLines(t *testing.T) {
	parent := "b1"
	coupon1 := "c1"
	lines := []*ent.OrderLine{
		{ID: "dep", ProductID: "cup", Quantity: 1, UnitPriceCents: 200, LineType: orderline.LineTypeDeposit, ParentLineID: &parent},
		{ID: "comp", ProductID: "burger", Quantity: 1, UnitPriceCents: 0, LineType: orderline.LineTypeComponent, ParentLineID: &parent},
		{ID: "done", ProductID: "burger", Quantity: 1, UnitPriceCents: 1200, LineType: orderline.LineTypeSimple, CouponID: &coupon1},
		orderLine("zero", "burger", 1, 0),
	}
	require.Empty(t, planDiscount(lines, coupon.ScopeItems, 100, map[string]int{"burger": 5, "cup": 5}))
}

func TestPlanDiscountOrderScopeTakesEveryUnitAtThePercent(t *testing.T) {
	lines := []*ent.OrderLine{orderLine("a", "burger", 2, 1250), orderLine("b", "fries", 1, 500)}
	plan := planDiscount(lines, coupon.ScopeOrder, 10, nil)
	require.Equal(t, []lineDiscount{
		{LineID: "a", ProductID: "burger", Units: 2, UnitCents: 125},
		{LineID: "b", ProductID: "fries", Units: 1, UnitCents: 50},
	}, plan)
}

func TestUnitDiscountRoundsToTheNearestRappen(t *testing.T) {
	require.Equal(t, int64(625), unitDiscount(1250, 50))
	require.Equal(t, int64(33), unitDiscount(333, 10))
	require.Equal(t, int64(34), unitDiscount(335, 10))
	require.Equal(t, int64(1200), unitDiscount(1200, 100))
}

func TestLineRefundReturnsThePaidUnitsFirst(t *testing.T) {
	// Two burgers at 12.00, one free.
	l := &ent.OrderLine{Quantity: 2, UnitPriceCents: 1200, DiscountedUnits: 1, DiscountCents: 1200}
	require.Equal(t, int64(1200), LineRefundCents(l, 0, 1), "the paid burger is refunded first")
	require.Equal(t, int64(0), LineRefundCents(l, 1, 1), "then the free one, at nothing")
	require.Equal(t, int64(1200), LineRefundCents(l, 0, 2))
	require.Equal(t, 0, DiscountedUnitsReturned(l, 1))
	require.Equal(t, 1, DiscountedUnitsReturned(l, 2))
}

func TestLineRefundOfAHalfPriceUnitPaysWhatWasPaid(t *testing.T) {
	l := &ent.OrderLine{Quantity: 1, UnitPriceCents: 1250, DiscountedUnits: 1, DiscountCents: 625}
	require.Equal(t, int64(625), LineRefundCents(l, 0, 1))
}

func TestLineRefundWithoutDiscountIsThePrice(t *testing.T) {
	l := &ent.OrderLine{Quantity: 3, UnitPriceCents: 500}
	require.Equal(t, int64(1000), LineRefundCents(l, 1, 2))
}
