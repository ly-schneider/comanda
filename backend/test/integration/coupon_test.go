package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"
	entCoupon "backend/internal/generated/ent/coupon"
	"backend/internal/generated/ent/inventoryledger"
	entOrder "backend/internal/generated/ent/order"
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

// stubCouponPlugin issues coupons and records what it is told.
type stubCouponPlugin struct {
	seen *[]ent.Coupon
	err  error
}

func (p stubCouponPlugin) Key() string       { return "issuer" }
func (p stubCouponPlugin) Name() string      { return "Issuer" }
func (p stubCouponPlugin) Module() fx.Option { return fx.Options() }
func (p stubCouponPlugin) Routes(_ *generated.ServerInterfaceWrapper, _ plugin.Middlewares) func(chi.Router) {
	return func(chi.Router) {}
}
func (p stubCouponPlugin) IssuesCoupons() {}
func (p stubCouponPlugin) OnCouponChanged(_ context.Context, c *ent.Coupon) error {
	*p.seen = append(*p.seen, *c)
	return p.err
}

type couponHarness struct {
	repos    *Repositories
	fixtures *Fixtures
	plugins  plugin.Service
	coupons  service.CouponService
	payments service.PaymentService
	seen     *[]ent.Coupon
	burger   *ent.Product
	fries    *ent.Product
}

func newCouponHarness(t *testing.T) *couponHarness {
	t.Helper()
	tdb := NewTestDB(t)
	t.Cleanup(tdb.Close)
	tdb.Cleanup(t)

	repos := NewRepositories(tdb.Client)
	fixtures := NewFixtures(repos)
	products := NewProductSvc(repos)
	seen := &[]ent.Coupon{}
	pluginSvc := plugin.NewService(
		[]plugin.Plugin{stubCouponPlugin{seen: seen}},
		repository.NewTenantPluginRepository(tdb.Client), testQREncryptor(), zap.NewNop(),
	)
	h := &couponHarness{
		repos:    repos,
		fixtures: fixtures,
		plugins:  pluginSvc,
		coupons:  service.NewCouponService(tdb.Client, pluginSvc, products, repos.Order, repos.OrderLine, repos.Refund, zap.NewNop()),
		payments: NewPaymentSvc(TestConfig(), repos, products),
		seen:     seen,
	}
	cat := fixtures.CreateCategory("Food", 1, true)
	h.burger = fixtures.CreateProduct("Burger", cat.ID, 1200, product.TypeSimple, nil)
	h.fries = fixtures.CreateProduct("Pommes", cat.ID, 500, product.TypeSimple, nil)
	fixtures.AddInventory(h.burger.ID, 20, inventoryledger.ReasonOpeningBalance)
	fixtures.AddInventory(h.fries.ID, 20, inventoryledger.ReasonOpeningBalance)
	return h
}

func (h *couponHarness) create(t *testing.T, reference string, items ...service.CouponItemInput) *ent.Coupon {
	t.Helper()
	c, created, err := h.coupons.Create(tenantCtx(), service.CouponCreateInput{
		Source: "issuer", Reference: reference, Label: "100er Club", Items: items,
	})
	require.NoError(t, err)
	require.True(t, created)
	return c
}

// checkout places a shop order with the coupon, the way CreateOrder does.
func (h *couponHarness) checkout(t *testing.T, code string, items ...service.CheckoutItemInput) *service.CheckoutPreparation {
	t.Helper()
	ctx := tenantCtx()
	c, free, err := h.coupons.Claim(ctx, code)
	require.NoError(t, err)
	prep, err := h.payments.PrepareAndCreateOrder(ctx, service.CreateCheckoutInput{Items: items, FreeUnits: free}, nil, nil)
	require.NoError(t, err)
	require.NoError(t, h.coupons.Attach(ctx, c.ID, prep.OrderID))
	return prep
}

func (h *couponHarness) reload(t *testing.T, id string) *ent.Coupon {
	t.Helper()
	c, err := h.repos.Client.Coupon.Get(tenantCtx(), id)
	require.NoError(t, err)
	return c
}

func TestCoupon_KeyNamesTheIssuingPlugin(t *testing.T) {
	h := newCouponHarness(t)
	ctx := tenantCtx()
	sum := sha256.Sum256([]byte("coupon-key"))
	enabled := true
	_, err := h.plugins.SetForTenant(ctx, DefaultTestTenantID, "issuer", plugin.UpdateInput{
		Enabled: &enabled,
		Secrets: map[string]string{"couponKeyHash": hex.EncodeToString(sum[:])},
	})
	require.NoError(t, err)

	source, err := h.plugins.CouponSource(ctx, "coupon-key")
	require.NoError(t, err)
	require.Equal(t, "issuer", source)
	source, err = h.plugins.CouponSource(ctx, "wrong")
	require.NoError(t, err)
	require.Empty(t, source)
}

func TestCoupon_SameReferenceIsOneCoupon(t *testing.T) {
	h := newCouponHarness(t)
	in := service.CouponCreateInput{Source: "issuer", Reference: "ref-1", Label: "100er Club",
		Items: []service.CouponItemInput{{ProductID: h.burger.ID, Quantity: 1}}}

	first, created, err := h.coupons.Create(tenantCtx(), in)
	require.NoError(t, err)
	require.True(t, created)
	again, created, err := h.coupons.Create(tenantCtx(), in)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first.ID, again.ID)

	in.Items[0].Quantity = 2
	_, _, err = h.coupons.Create(tenantCtx(), in)
	require.ErrorIs(t, err, service.ErrCouponReferenceConflict)
}

func TestCoupon_RefusesMoreThanTenUnitsAndUnsellableProducts(t *testing.T) {
	h := newCouponHarness(t)
	_, _, err := h.coupons.Create(tenantCtx(), service.CouponCreateInput{Source: "issuer", Reference: "r", Label: "x",
		Items: []service.CouponItemInput{{ProductID: h.burger.ID, Quantity: 11}}})
	require.ErrorIs(t, err, service.ErrCouponInvalid)

	cat := h.fixtures.CreateCategory("Hidden", 2, true)
	hidden := h.fixtures.CreateInactiveProduct("Alt", cat.ID, 100)
	_, _, err = h.coupons.Create(tenantCtx(), service.CouponCreateInput{Source: "issuer", Reference: "r2", Label: "x",
		Items: []service.CouponItemInput{{ProductID: hidden.ID, Quantity: 1}}})
	var unavailable *service.CouponProductUnavailableError
	require.ErrorAs(t, err, &unavailable)
}

func TestCoupon_CheckoutPricesTheCouponUnitsAtZero(t *testing.T) {
	h := newCouponHarness(t)
	c := h.create(t, "ref-1", service.CouponItemInput{ProductID: h.burger.ID, Quantity: 1})

	// Two burgers and fries: one burger is free, the rest is paid.
	prep := h.checkout(t, c.Code,
		service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 2},
		service.CheckoutItemInput{ProductID: h.fries.ID, Quantity: 1},
	)
	require.Equal(t, int64(1200+500), prep.TotalCents)

	lines, err := h.repos.OrderLine.GetByOrderID(tenantCtx(), prep.OrderID)
	require.NoError(t, err)
	free := 0
	for _, l := range lines {
		if l.ProductID == h.burger.ID && l.UnitPriceCents == 0 {
			free += l.Quantity
		}
	}
	require.Equal(t, 1, free)

	// The coupon is held while the order is being paid.
	_, _, err = h.coupons.Claim(tenantCtx(), c.Code)
	require.ErrorIs(t, err, service.ErrCouponInUse)
}

func TestCoupon_FreeOrderIsPaidAndRedeemed(t *testing.T) {
	h := newCouponHarness(t)
	c := h.create(t, "ref-1", service.CouponItemInput{ProductID: h.burger.ID, Quantity: 1})
	prep := h.checkout(t, c.Code, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	require.Zero(t, prep.TotalCents)

	require.NoError(t, h.payments.MarkOrderPaidFree(tenantCtx(), prep.OrderID))
	o, err := h.repos.Order.GetByID(tenantCtx(), prep.OrderID)
	require.NoError(t, err)
	require.Equal(t, entOrder.StatusPaid, o.Status)

	now := time.Now()
	require.NoError(t, h.coupons.Reconcile(tenantCtx(), c.ID, now))
	got := h.reload(t, c.ID)
	require.Equal(t, entCoupon.StatusRedeemed, got.Status)
	require.Equal(t, 2, got.Version)
	require.True(t, got.NotifyPending)

	require.NoError(t, h.coupons.Notify(tenantCtx(), c.ID, now))
	require.Len(t, *h.seen, 1)
	require.Equal(t, entCoupon.StatusRedeemed, (*h.seen)[0].Status)
	require.Equal(t, prep.OrderID, *(*h.seen)[0].OrderID)
	require.False(t, h.reload(t, c.ID).NotifyPending)

	// Used up: a second checkout with the same link fails.
	_, _, err = h.coupons.Claim(tenantCtx(), c.Code)
	require.ErrorIs(t, err, service.ErrCouponNotOpen)
}

func TestCoupon_RefundOfTheFreeUnitCountsBack(t *testing.T) {
	h := newCouponHarness(t)
	c := h.create(t, "ref-1", service.CouponItemInput{ProductID: h.burger.ID, Quantity: 1})
	prep := h.checkout(t, c.Code, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})
	require.NoError(t, h.payments.MarkOrderPaidFree(tenantCtx(), prep.OrderID))
	require.NoError(t, h.coupons.Reconcile(tenantCtx(), c.ID, time.Now()))

	lines, err := h.repos.OrderLine.GetByOrderID(tenantCtx(), prep.OrderID)
	require.NoError(t, err)
	r, err := h.repos.Refund.CreateRefund(tenantCtx(), repository.CreateRefundParams{
		OrderID: prep.OrderID, Kind: refund.KindLine, Method: refund.MethodCash,
		ActorType: refund.ActorTypeAdmin, ActorID: "admin", Status: refund.StatusSucceeded,
	})
	require.NoError(t, err)
	_, err = h.repos.Refund.CreateRefundLines(tenantCtx(), []repository.CreateRefundLineParams{
		{RefundID: r.ID, OrderLineID: lines[0].ID, Quantity: 1},
	})
	require.NoError(t, err)

	require.NoError(t, h.coupons.Reconcile(tenantCtx(), c.ID, time.Now()))
	got := h.reload(t, c.ID)
	require.Equal(t, 1, got.Items[0].RefundedQuantity)
	require.Equal(t, 3, got.Version)
	require.Equal(t, entCoupon.StatusRedeemed, got.Status, "a refund keeps the coupon redeemed")
}

func TestCoupon_GivenUpOrderOpensItAgainAndItExpires(t *testing.T) {
	h := newCouponHarness(t)
	c := h.create(t, "ref-1", service.CouponItemInput{ProductID: h.burger.ID, Quantity: 1})
	prep := h.checkout(t, c.Code, service.CheckoutItemInput{ProductID: h.burger.ID, Quantity: 1})

	// The guest left the payment page; the sweep deleted the pending order.
	require.NoError(t, h.payments.CleanupPendingOrderByID(tenantCtx(), prep.OrderID))
	require.NoError(t, h.coupons.Reconcile(tenantCtx(), c.ID, time.Now()))
	got := h.reload(t, c.ID)
	require.Equal(t, entCoupon.StatusOpen, got.Status)
	require.Nil(t, got.OrderID)
	require.Equal(t, 1, got.Version, "opening again is not news for the issuer")

	require.NoError(t, h.coupons.Reconcile(tenantCtx(), c.ID, got.ExpiresAt.Add(time.Second)))
	got = h.reload(t, c.ID)
	require.Equal(t, entCoupon.StatusExpired, got.Status)
	require.True(t, got.NotifyPending)
}

func TestCoupon_CancelTellsTheIssuer(t *testing.T) {
	h := newCouponHarness(t)
	c := h.create(t, "ref-1", service.CouponItemInput{ProductID: h.burger.ID, Quantity: 1})

	got, err := h.coupons.Cancel(tenantCtx(), c.ID)
	require.NoError(t, err)
	require.Equal(t, entCoupon.StatusCancelled, got.Status)

	_, err = h.coupons.Cancel(tenantCtx(), c.ID)
	require.ErrorIs(t, err, service.ErrCouponNotOpen)
}

func TestCoupon_FailedNotificationIsRetriedLater(t *testing.T) {
	h := newCouponHarness(t)
	c := h.create(t, "ref-1", service.CouponItemInput{ProductID: h.burger.ID, Quantity: 1})
	_, err := h.coupons.Cancel(tenantCtx(), c.ID)
	require.NoError(t, err)

	pluginSvc := plugin.NewService(
		[]plugin.Plugin{stubCouponPlugin{seen: h.seen, err: context.DeadlineExceeded}},
		repository.NewTenantPluginRepository(h.repos.Client), testQREncryptor(), zap.NewNop(),
	)
	failing := service.NewCouponService(h.repos.Client, pluginSvc, NewProductSvc(h.repos), h.repos.Order, h.repos.OrderLine, h.repos.Refund, zap.NewNop())
	now := time.Now()
	require.NoError(t, failing.Notify(tenantCtx(), c.ID, now), "the pause must be committed")
	got := h.reload(t, c.ID)
	require.True(t, got.NotifyPending)
	require.Equal(t, 1, got.NotifyAttempts)
	require.WithinDuration(t, now.Add(time.Minute), *got.NotifyNextAt, time.Second)

	raw, _ := json.Marshal(got.Items)
	require.Contains(t, string(raw), h.burger.ID)
}
