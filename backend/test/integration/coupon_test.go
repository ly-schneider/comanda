package integration

import (
	"context"
	"net/http"
	"testing"
	"time"

	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"
	"backend/internal/generated/ent/couponuse"
	"backend/internal/generated/ent/inventoryledger"
	"backend/internal/generated/ent/product"
	"backend/internal/generated/ent/refund"
	"backend/internal/plugin"
	"backend/internal/repository"
	"backend/internal/service"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

// stubBookerPlugin issues coupons and records each order that uses one.
type stubBookerPlugin struct {
	calls *[]map[string]int
	err   *error
}

func (p stubBookerPlugin) Key() string       { return "issuer" }
func (p stubBookerPlugin) Name() string      { return "Issuer" }
func (p stubBookerPlugin) Module() fx.Option { return fx.Options() }
func (p stubBookerPlugin) Routes(_ *generated.ServerInterfaceWrapper, _ plugin.Middlewares) func(chi.Router) {
	return func(chi.Router) {}
}
func (p stubBookerPlugin) BookCouponOrder(_ context.Context, _ *ent.Coupon, _ *ent.Order, units map[string]int) error {
	*p.calls = append(*p.calls, units)
	return *p.err
}

type couponHarness struct {
	repos     *Repositories
	fixtures  *Fixtures
	coupons   service.CouponService
	payments  service.PaymentService
	keys      service.IntegrationKeyService
	calls     *[]map[string]int
	bookerErr *error
	burger    *ent.Product
	fries     *ent.Product
}

func newCouponHarness(t *testing.T) *couponHarness {
	t.Helper()
	tdb := NewTestDB(t)
	t.Cleanup(tdb.Close)
	tdb.Cleanup(t)

	repos := NewRepositories(tdb.Client)
	fixtures := NewFixtures(repos)
	products := NewProductSvc(repos)
	calls := &[]map[string]int{}
	var bookerErr error
	pluginSvc := plugin.NewService(
		[]plugin.Plugin{stubBookerPlugin{calls: calls, err: &bookerErr}},
		repository.NewTenantPluginRepository(tdb.Client), testQREncryptor(), zap.NewNop(),
	)
	tenantID, _ := repository.TenantIDFromContext(tenantCtx())
	enabled := true
	_, err := pluginSvc.SetForTenant(tenantCtx(), tenantID, "issuer", plugin.UpdateInput{Enabled: &enabled})
	require.NoError(t, err)

	h := &couponHarness{
		repos:     repos,
		fixtures:  fixtures,
		coupons:   service.NewCouponService(tdb.Client, pluginSvc, products, repos.Order, repos.OrderLine),
		payments:  NewPaymentSvc(TestConfig(), repos, products),
		keys:      service.NewIntegrationKeyService(tdb.Client, pluginSvc),
		calls:     calls,
		bookerErr: &bookerErr,
	}
	cat := fixtures.CreateCategory("Food", 1, true)
	h.burger = fixtures.CreateProduct("Burger", cat.ID, 1200, product.TypeSimple, nil)
	h.fries = fixtures.CreateProduct("Pommes", cat.ID, 500, product.TypeSimple, nil)
	fixtures.AddInventory(h.burger.ID, 20, inventoryledger.ReasonOpeningBalance)
	fixtures.AddInventory(h.fries.ID, 20, inventoryledger.ReasonOpeningBalance)
	return h
}

// link creates a single-use, 100% coupon the issuer's system would create.
func (h *couponHarness) link(t *testing.T, reference string, expiresAt time.Time, products ...service.CouponProductInput) *service.CouponView {
	t.Helper()
	issuer, member, one := "issuer", "member-1", 1
	v, created, err := h.coupons.Create(tenantCtx(), service.CouponInput{
		Label: "100er Club", Percent: 100, MaxUses: &one, ExpiresAt: &expiresAt,
		Issuer: &issuer, Reference: &reference, MemberID: &member, WithCode: true, Products: products,
	})
	require.NoError(t, err)
	require.True(t, created)
	return v
}

func (h *couponHarness) order(t *testing.T, items ...service.CheckoutItemInput) *service.CheckoutPreparation {
	t.Helper()
	prep, err := h.payments.PrepareAndCreateOrder(tenantCtx(), service.CreateCheckoutInput{Items: items}, nil, nil)
	require.NoError(t, err)
	return prep
}

func (h *couponHarness) total(t *testing.T, orderID string) int64 {
	t.Helper()
	o, err := h.repos.Order.GetByID(tenantCtx(), orderID)
	require.NoError(t, err)
	return o.TotalCents
}

func burgerUnits(h *couponHarness, n int) service.CouponProductInput {
	return service.CouponProductInput{ProductID: h.burger.ID, Units: n}
}

func TestCoupon_LinkDiscountsTheDearestUnitAndAsksTheIssuer(t *testing.T) {
	h := newCouponHarness(t)
	v := h.link(t, "ref-1", time.Now().Add(time.Hour), burgerUnits(h, 1))
	prep := h.order(t,
		service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 2},
		service.CheckoutItemInput{ProductID: h.fries.ID, Quantity: 1},
	)
	require.Equal(t, int64(2*1200+500), prep.TotalCents)

	applied, err := h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, prep.OrderID)
	require.NoError(t, err)
	require.Equal(t, int64(1200), applied.DiscountCents)
	require.Equal(t, int64(1200+500), applied.TotalCents)
	require.Equal(t, int64(1200+500), h.total(t, prep.OrderID))
	require.Equal(t, []map[string]int{{h.burger.ID: 1}}, *h.calls)

	lines, err := h.repos.OrderLine.GetByOrderID(tenantCtx(), prep.OrderID)
	require.NoError(t, err)
	for _, l := range lines {
		if l.ProductID == h.burger.ID {
			require.Equal(t, 2, l.Quantity, "the line keeps its units and its price")
			require.Equal(t, int64(1200), l.UnitPriceCents)
			require.Equal(t, 1, l.DiscountedUnits)
			require.Equal(t, int64(1200), l.DiscountCents)
			require.Equal(t, v.Coupon.ID, *l.CouponID)
		}
	}
}

func TestCoupon_IssuerRefusalLeavesTheOrderUntouched(t *testing.T) {
	h := newCouponHarness(t)
	*h.bookerErr = &plugin.RefusalError{Status: http.StatusConflict, Code: "not_redeemable"}
	v := h.link(t, "ref-1", time.Now().Add(time.Hour), burgerUnits(h, 1))
	prep := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})

	_, err := h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, prep.OrderID)
	var refusal *plugin.RefusalError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "not_redeemable", refusal.Code)
	require.Equal(t, int64(1200), h.total(t, prep.OrderID))
	n, err := h.repos.Client.CouponUse.Query().Where(couponuse.OrderIDEQ(prep.OrderID)).Count(tenantCtx())
	require.NoError(t, err)
	require.Zero(t, n)
}

func TestCoupon_SingleUseIsHeldWhilePayingAndUsedOncePaid(t *testing.T) {
	h := newCouponHarness(t)
	v := h.link(t, "ref-1", time.Now().Add(time.Hour), burgerUnits(h, 1))
	first := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err := h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, first.OrderID)
	require.NoError(t, err)

	second := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err = h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, second.OrderID)
	require.ErrorIs(t, err, service.ErrCouponInUse)

	require.NoError(t, h.payments.MarkOrderPaidFree(tenantCtx(), first.OrderID))
	got, err := h.coupons.GetByCode(tenantCtx(), *v.Coupon.Code)
	require.NoError(t, err)
	require.Equal(t, service.CouponStatusRedeemed, got.Status)
	_, err = h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, second.OrderID)
	require.ErrorIs(t, err, service.ErrCouponNotOpen)
}

func TestCoupon_DeletedUnpaidOrderFreesTheCoupon(t *testing.T) {
	h := newCouponHarness(t)
	v := h.link(t, "ref-1", time.Now().Add(time.Hour), burgerUnits(h, 1))
	first := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err := h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, first.OrderID)
	require.NoError(t, err)

	deleted, err := h.repos.Order.DeleteIfPending(tenantCtx(), first.OrderID)
	require.NoError(t, err)
	require.True(t, deleted)

	second := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err = h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, second.OrderID)
	require.NoError(t, err)
}

func TestCoupon_ExpiredOrUnrelatedCouponIsRefused(t *testing.T) {
	h := newCouponHarness(t)
	expired := h.link(t, "ref-1", time.Now().Add(-time.Minute), burgerUnits(h, 1))
	prep := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err := h.coupons.UseCode(tenantCtx(), *expired.Coupon.Code, prep.OrderID)
	require.ErrorIs(t, err, service.ErrCouponNotOpen)

	friesOnly := h.link(t, "ref-2", time.Now().Add(time.Hour), service.CouponProductInput{ProductID: h.fries.ID, Units: 1})
	_, err = h.coupons.UseCode(tenantCtx(), *friesOnly.Coupon.Code, prep.OrderID)
	require.ErrorIs(t, err, service.ErrCouponNotApplicable)
}

func TestCoupon_RemoveFromOrderRestoresTheTotal(t *testing.T) {
	h := newCouponHarness(t)
	issuer, ref := "issuer", "pos-1"
	v, _, err := h.coupons.Create(tenantCtx(), service.CouponInput{
		Label: "100er Club", Percent: 100, Issuer: &issuer, Reference: &ref, Products: []service.CouponProductInput{burgerUnits(h, 1)},
	})
	require.NoError(t, err)
	prep := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err = h.coupons.Use(tenantCtx(), v.Coupon.ID, prep.OrderID)
	require.NoError(t, err)
	require.Zero(t, h.total(t, prep.OrderID))
	require.Empty(t, *h.calls, "Use doesn't ask the issuer; the issuer is applying it")

	o, err := h.coupons.RemoveFromOrder(tenantCtx(), v.Coupon.ID, prep.OrderID)
	require.NoError(t, err)
	require.Equal(t, int64(1200), o.TotalCents)
}

func TestCoupon_SameReferenceIsOneCoupon(t *testing.T) {
	h := newCouponHarness(t)
	expires := time.Now().Add(time.Hour)
	first := h.link(t, "ref-1", expires, burgerUnits(h, 1))
	issuer, member, ref, one := "issuer", "member-1", "ref-1", 1
	again, created, err := h.coupons.Create(tenantCtx(), service.CouponInput{
		Label: "100er Club", Percent: 100, MaxUses: &one, ExpiresAt: &expires,
		Issuer: &issuer, Reference: &ref, MemberID: &member, WithCode: true, Products: []service.CouponProductInput{burgerUnits(h, 1)},
	})
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first.Coupon.ID, again.Coupon.ID)

	_, _, err = h.coupons.Create(tenantCtx(), service.CouponInput{
		Label: "100er Club", Percent: 100, MaxUses: &one, ExpiresAt: &expires,
		Issuer: &issuer, Reference: &ref, MemberID: &member, WithCode: true, Products: []service.CouponProductInput{burgerUnits(h, 2)},
	})
	require.ErrorIs(t, err, service.ErrCouponReferenceConflict)
}

func TestCoupon_RefundOfAPartlyFreeLinePaysOnlyWhatWasPaid(t *testing.T) {
	h := newCouponHarness(t)
	v := h.link(t, "ref-1", time.Now().Add(time.Hour), burgerUnits(h, 1))
	prep := h.order(t, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 2})
	_, err := h.coupons.UseCode(tenantCtx(), *v.Coupon.Code, prep.OrderID)
	require.NoError(t, err)
	require.Equal(t, int64(1200), h.total(t, prep.OrderID))
	require.NoError(t, h.repos.Order.SetPosPaymentCash(tenantCtx(), prep.OrderID, nil, 1200, nil))

	lines, err := h.repos.OrderLine.GetByOrderID(tenantCtx(), prep.OrderID)
	require.NoError(t, err)
	var burgerLine string
	for _, l := range lines {
		if l.ProductID == h.burger.ID {
			burgerLine = l.ID
		}
	}
	r, err := newRefundSvc(h.repos, &stubRefundProvider{}).RefundLines(tenantCtx(), service.RefundLinesInput{
		OrderID: prep.OrderID,
		Lines:   []service.RefundLineQty{{OrderLineID: burgerLine, Quantity: 2}},
		Actor:   service.RefundActor{Type: refund.ActorTypeAdmin, ID: "admin"},
	})
	require.NoError(t, err)
	require.Equal(t, int64(1200), r.AmountCents, "the free burger refunds nothing")
}

func TestIntegrationKey_OnlyALiveKeyWithTheScopeIsAccepted(t *testing.T) {
	h := newCouponHarness(t)
	tenantID, _ := repository.TenantIDFromContext(tenantCtx())
	pluginKey := "issuer"
	key, row, err := h.keys.Create(tenantCtx(), tenantID, "100er Club Test", service.IntegrationScopeCouponsCreate, &pluginKey)
	require.NoError(t, err)
	require.Equal(t, key[:12], row.Prefix)
	require.NotContains(t, row.KeyHash, key)

	got, err := h.keys.Check(tenantCtx(), key, service.IntegrationScopeCouponsCreate)
	require.NoError(t, err)
	require.Equal(t, "issuer", *got.Plugin)

	_, err = h.keys.Check(tenantCtx(), key+"x", service.IntegrationScopeCouponsCreate)
	require.ErrorIs(t, err, service.ErrIntegrationKeyInvalid)

	_, err = h.keys.Revoke(tenantCtx(), tenantID, row.ID)
	require.NoError(t, err)
	_, err = h.keys.Check(tenantCtx(), key, service.IntegrationScopeCouponsCreate)
	require.ErrorIs(t, err, service.ErrIntegrationKeyInvalid)

	_, _, err = h.keys.Create(tenantCtx(), tenantID, "x", "coupons:delete", nil)
	require.ErrorIs(t, err, service.ErrIntegrationKeyRequest)
}
