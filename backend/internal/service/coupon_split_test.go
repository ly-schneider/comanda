package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSplitFreeUnitsMakesTheDearestUnitsFree(t *testing.T) {
	small, big := "v-small", "v-big"
	items := []CheckoutItemInput{
		{ProductID: "burger", Quantity: 2, VariantID: &small},
		{ProductID: "fries", Quantity: 1},
		{ProductID: "burger", Quantity: 1, VariantID: &big},
	}
	price := func(it CheckoutItemInput) int64 {
		if it.VariantID != nil && *it.VariantID == big {
			return 1500
		}
		return 1000
	}

	out, free := splitFreeUnits(items, map[string]int{"burger": 2}, price)

	require.Len(t, out, 4)
	// The big burger and one small burger are free, the other small one is paid.
	require.Equal(t, []bool{true, false, false, true}, free)
	require.Equal(t, 1, out[0].Quantity)
	require.Equal(t, small, *out[0].VariantID)
	require.Equal(t, 1, out[1].Quantity)
	require.Equal(t, "fries", out[2].ProductID)
	require.Equal(t, big, *out[3].VariantID)
}

func TestSplitFreeUnitsWithoutCouponLeavesTheItems(t *testing.T) {
	items := []CheckoutItemInput{{ProductID: "burger", Quantity: 2}}
	out, free := splitFreeUnits(items, nil, func(CheckoutItemInput) int64 { return 0 })
	require.Equal(t, items, out)
	require.Equal(t, []bool{false}, free)
}

func TestCouponNotifyBackoffStopsAtSixHours(t *testing.T) {
	require.Equal(t, 2*couponNotifyBackoff(0), couponNotifyBackoff(1))
	require.Equal(t, couponNotifyBackoff(40), couponNotifyBackoff(50))
}
