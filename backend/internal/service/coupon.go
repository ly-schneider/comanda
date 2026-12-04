package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"time"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/coupon"
	"backend/internal/generated/ent/order"
	"backend/internal/generated/ent/orderline"
	"backend/internal/generated/ent/predicate"
	"backend/internal/generated/ent/product"
	"backend/internal/plugin"
	"backend/internal/repository"
	"backend/internal/schema"

	"entgo.io/ent/dialect/sql"
	"go.uber.org/zap"
)

// A coupon makes a set of products free in one shop order. A plugin's system
// creates it (POST /v1/coupons) and sends the guest to its link; the shop puts
// the products in the basket and the checkout prices them at 0. The plugin
// hears about every change through its CouponHook, until it confirms.

var (
	ErrCouponInvalid           = errors.New("coupon: invalid request")
	ErrCouponReferenceConflict = errors.New("coupon: reference was used for a different coupon")
	ErrCouponNotFound          = errors.New("coupon: not found")
	ErrCouponNotOpen           = errors.New("coupon: not open")
	ErrCouponInUse             = errors.New("coupon: held by an order being paid")
)

// CouponProductUnavailableError names the first product that can't be sold now.
type CouponProductUnavailableError struct {
	ProductID string
}

func (e *CouponProductUnavailableError) Error() string {
	return "coupon: product not available: " + e.ProductID
}

const (
	CouponMaxUnits        = 10
	CouponDefaultLifetime = 30 * time.Minute
	CouponMinLifetime     = 5 * time.Minute
	CouponMaxLifetime     = 24 * time.Hour
	// Refunds of a redeemed coupon's order are watched this long.
	couponRefundWindow = 14 * 24 * time.Hour
	couponCodeLength   = 24
)

type CouponItemInput struct {
	ProductID string
	Quantity  int
}

type CouponCreateInput struct {
	Source    string
	Reference string
	Label     string
	Items     []CouponItemInput
	Lifetime  time.Duration
}

type CouponService interface {
	// Create returns the existing coupon for a repeated reference with the same
	// body, created = false.
	Create(ctx context.Context, in CouponCreateInput) (c *ent.Coupon, created bool, err error)
	GetByCode(ctx context.Context, code string) (*ent.Coupon, error)
	List(ctx context.Context, limit int) ([]*ent.Coupon, error)
	Cancel(ctx context.Context, id string) (*ent.Coupon, error)

	// Claim locks an open coupon for a checkout and returns its free units per
	// product. Attach then ties it to the new order.
	Claim(ctx context.Context, code string) (*ent.Coupon, map[string]int, error)
	Attach(ctx context.Context, couponID, orderID string) error

	// Reconcile follows the coupon's order: paid means redeemed (and refunds
	// are watched), gone means open again, past its time means expired.
	Reconcile(ctx context.Context, id string, now time.Time) error
	// Notify tells the coupon's source about its current version.
	Notify(ctx context.Context, id string, now time.Time) error
	// ListActive and ListDueNotifications enumerate across tenants for the
	// background job, on the privileged client.
	ListActive(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRef, error)
	ListDueNotifications(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRef, error)
}

type predicateCoupon = predicate.Coupon

type TenantRef struct {
	ID       string
	TenantID string
}

type couponService struct {
	client   *ent.Client
	plugins  plugin.Service
	products ProductService
	orders   repository.OrderRepository
	lines    repository.OrderLineRepository
	refunds  repository.RefundRepository
	logger   *zap.Logger
}

func NewCouponService(
	client *ent.Client,
	plugins plugin.Service,
	products ProductService,
	orders repository.OrderRepository,
	lines repository.OrderLineRepository,
	refunds repository.RefundRepository,
	logger *zap.Logger,
) CouponService {
	return &couponService{client: client, plugins: plugins, products: products, orders: orders, lines: lines, refunds: refunds, logger: logger}
}

func (s *couponService) ec(ctx context.Context) *ent.Client {
	return repository.ClientFromContext(ctx, s.client)
}

func (s *couponService) Create(ctx context.Context, in CouponCreateInput) (*ent.Coupon, bool, error) {
	items, err := normalizeCouponItems(in.Items)
	if err != nil {
		return nil, false, err
	}
	if in.Lifetime == 0 {
		in.Lifetime = CouponDefaultLifetime
	}
	if in.Lifetime < CouponMinLifetime || in.Lifetime > CouponMaxLifetime {
		return nil, false, fmt.Errorf("%w: lifetime must be between 5 minutes and 24 hours", ErrCouponInvalid)
	}
	if in.Source == "" || in.Reference == "" || len(in.Reference) > 100 || in.Label == "" || len([]rune(in.Label)) > 60 {
		return nil, false, fmt.Errorf("%w: reference (1–100) and label (1–60) are required", ErrCouponInvalid)
	}

	existing, err := s.ec(ctx).Coupon.Query().
		Where(coupon.SourceEQ(in.Source), coupon.ReferenceEQ(in.Reference)).
		Only(ctx)
	if err == nil {
		if existing.Label != in.Label || !sameCouponItems(existing.Items, items) {
			return nil, false, ErrCouponReferenceConflict
		}
		return existing, false, nil
	}
	if !ent.IsNotFound(err) {
		return nil, false, repository.TranslateError(err)
	}

	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.ProductID
	}
	buyable, err := s.products.FilterBuyable(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("check products: %w", err)
	}
	products, err := s.products.GetByIDs(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("load products: %w", err)
	}
	simple := make(map[string]bool, len(products))
	for _, p := range products {
		simple[p.ID] = p.Type == product.TypeSimple
	}
	// Same rule as the checkout: a simple product needs stock on hand.
	stock, err := s.products.GetStockBatch(ctx, ids)
	if err != nil {
		return nil, false, fmt.Errorf("check stock: %w", err)
	}
	for _, it := range items {
		if _, ok := buyable[it.ProductID]; !ok {
			return nil, false, &CouponProductUnavailableError{ProductID: it.ProductID}
		}
		if simple[it.ProductID] && stock[it.ProductID] < it.Quantity {
			return nil, false, &CouponProductUnavailableError{ProductID: it.ProductID}
		}
	}

	code, err := couponCode()
	if err != nil {
		return nil, false, err
	}
	c, err := s.ec(ctx).Coupon.Create().
		SetSource(in.Source).
		SetReference(in.Reference).
		SetLabel(in.Label).
		SetCode(code).
		SetItems(items).
		SetExpiresAt(time.Now().Add(in.Lifetime)).
		Save(ctx)
	if err != nil {
		return nil, false, repository.TranslateError(err)
	}
	return c, true, nil
}

func (s *couponService) GetByCode(ctx context.Context, code string) (*ent.Coupon, error) {
	if code == "" || len(code) > 40 {
		return nil, ErrCouponNotFound
	}
	c, err := s.ec(ctx).Coupon.Query().Where(coupon.CodeEQ(code)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrCouponNotFound
	}
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return c, nil
}

func (s *couponService) List(ctx context.Context, limit int) ([]*ent.Coupon, error) {
	rows, err := s.ec(ctx).Coupon.Query().Order(ent.Desc(coupon.FieldCreatedAt)).Limit(limit).All(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return rows, nil
}

// Cancel withdraws an open coupon no order is paying with right now.
func (s *couponService) Cancel(ctx context.Context, id string) (*ent.Coupon, error) {
	c, err := s.lock(ctx, coupon.IDEQ(id))
	if err != nil {
		return nil, err
	}
	if c.Status != coupon.StatusOpen {
		return nil, ErrCouponNotOpen
	}
	if held, err := s.heldByPendingOrder(ctx, c); err != nil || held {
		if err == nil {
			err = ErrCouponInUse
		}
		return nil, err
	}
	return s.change(ctx, c, time.Now(), func(u *ent.CouponUpdateOne) {
		u.SetStatus(coupon.StatusCancelled).ClearOrderID()
	})
}

func (s *couponService) Claim(ctx context.Context, code string) (*ent.Coupon, map[string]int, error) {
	if code == "" || len(code) > 40 {
		return nil, nil, ErrCouponNotFound
	}
	c, err := s.lock(ctx, coupon.CodeEQ(code))
	if err != nil {
		return nil, nil, err
	}
	if c.Status != coupon.StatusOpen || !time.Now().Before(c.ExpiresAt) {
		return nil, nil, ErrCouponNotOpen
	}
	if c.OrderID != nil {
		o, err := s.orders.GetByID(ctx, *c.OrderID)
		switch {
		case errors.Is(err, repository.ErrNotFound):
		case err != nil:
			return nil, nil, err
		case o.Status == order.StatusPending:
			return nil, nil, ErrCouponInUse
		case o.Status != order.StatusCancelled:
			// Paid: the reconcile job marks it redeemed.
			return nil, nil, ErrCouponNotOpen
		}
	}
	free := make(map[string]int, len(c.Items))
	for _, it := range c.Items {
		free[it.ProductID] += it.Quantity
	}
	return c, free, nil
}

func (s *couponService) Attach(ctx context.Context, couponID, orderID string) error {
	return repository.TranslateError(s.ec(ctx).Coupon.UpdateOneID(couponID).SetOrderID(orderID).Exec(ctx))
}

func (s *couponService) Reconcile(ctx context.Context, id string, now time.Time) error {
	c, err := s.lock(ctx, coupon.IDEQ(id))
	if errors.Is(err, ErrCouponNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	switch c.Status {
	case coupon.StatusOpen:
		return s.reconcileOpen(ctx, c, now)
	case coupon.StatusRedeemed:
		return s.reconcileRefunds(ctx, c, now)
	default:
		return nil
	}
}

func (s *couponService) reconcileOpen(ctx context.Context, c *ent.Coupon, now time.Time) error {
	if c.OrderID != nil {
		o, err := s.orders.GetByID(ctx, *c.OrderID)
		switch {
		case errors.Is(err, repository.ErrNotFound) || (err == nil && o.Status == order.StatusCancelled):
			// The guest left the payment page: the coupon is open again.
			if err := s.ec(ctx).Coupon.UpdateOneID(c.ID).ClearOrderID().Exec(ctx); err != nil {
				return repository.TranslateError(err)
			}
			c.OrderID = nil
		case err != nil:
			return err
		case o.Status == order.StatusPending:
			// A payment may still land; the coupon waits for it even past its time.
			return nil
		default:
			items, err := s.refundedItems(ctx, c, o.ID)
			if err != nil {
				return err
			}
			_, err = s.change(ctx, c, now, func(u *ent.CouponUpdateOne) {
				u.SetStatus(coupon.StatusRedeemed).SetItems(items)
			})
			return err
		}
	}
	if !now.Before(c.ExpiresAt) {
		_, err := s.change(ctx, c, now, func(u *ent.CouponUpdateOne) {
			u.SetStatus(coupon.StatusExpired)
		})
		return err
	}
	return nil
}

func (s *couponService) reconcileRefunds(ctx context.Context, c *ent.Coupon, now time.Time) error {
	if c.OrderID == nil {
		return nil
	}
	items, err := s.refundedItems(ctx, c, *c.OrderID)
	if err != nil {
		return err
	}
	if sameRefunds(c.Items, items) {
		return nil
	}
	_, err = s.change(ctx, c, now, func(u *ent.CouponUpdateOne) {
		u.SetItems(items)
	})
	return err
}

// refundedItems counts, per coupon product, the free units of the order that
// came back: refunded units on the order's free lines, the ones the checkout
// priced at 0. Totals only grow.
func (s *couponService) refundedItems(ctx context.Context, c *ent.Coupon, orderID string) ([]schema.CouponItem, error) {
	lines, err := s.lines.GetByOrderID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("get order lines: %w", err)
	}
	refunded, err := s.refunds.SumSucceededLineQtyByOrder(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("get refunds: %w", err)
	}
	back := map[string]int{}
	for _, l := range lines {
		if l.UnitPriceCents != 0 || l.LineType == orderline.LineTypeDeposit || l.ParentLineID != nil {
			continue
		}
		back[l.ProductID] += refunded[l.ID]
	}
	out := make([]schema.CouponItem, len(c.Items))
	for i, it := range c.Items {
		n := back[it.ProductID]
		if n > it.Quantity {
			n = it.Quantity
		}
		if n < it.RefundedQuantity {
			n = it.RefundedQuantity
		}
		out[i] = schema.CouponItem{ProductID: it.ProductID, Quantity: it.Quantity, RefundedQuantity: n}
	}
	return out, nil
}

func (s *couponService) Notify(ctx context.Context, id string, now time.Time) error {
	c, err := s.lock(ctx, coupon.IDEQ(id))
	if errors.Is(err, ErrCouponNotFound) {
		return nil
	}
	if err != nil || !c.NotifyPending {
		return err
	}
	done := func() error {
		return repository.TranslateError(s.ec(ctx).Coupon.UpdateOneID(c.ID).
			SetNotifyPending(false).SetNotifyAttempts(0).ClearNotifyNextAt().Exec(ctx))
	}
	hook, err := s.plugins.CouponHook(ctx, c.Source)
	if errors.Is(err, plugin.ErrNoCouponHook) || errors.Is(err, plugin.ErrUnknownPlugin) {
		return done()
	}
	if err != nil {
		return err
	}
	herr := hook.OnCouponChanged(ctx, c)
	switch {
	case herr == nil:
		return done()
	case errors.Is(herr, plugin.ErrStopRetry):
		s.logger.Error("coupon notification refused, not retried",
			zap.String("couponId", c.ID), zap.String("source", c.Source), zap.Error(herr))
		return done()
	default:
		// Recorded, not returned: an error would roll the pause back with the
		// tenant tx, and the next pass would try again right away.
		next := now.Add(couponNotifyBackoff(c.NotifyAttempts))
		s.logger.Warn("coupon notification failed, retrying later",
			zap.String("couponId", c.ID), zap.String("source", c.Source), zap.Time("next", next), zap.Error(herr))
		return repository.TranslateError(s.ec(ctx).Coupon.UpdateOneID(c.ID).AddNotifyAttempts(1).SetNotifyNextAt(next).Exec(ctx))
	}
}

func (s *couponService) ListActive(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRef, error) {
	return scanTenantRefs(ctx, privileged.Coupon.Query().
		Where(coupon.Or(
			coupon.StatusEQ(coupon.StatusOpen),
			coupon.And(coupon.StatusEQ(coupon.StatusRedeemed), coupon.CreatedAtGT(now.Add(-couponRefundWindow))),
		)).
		Limit(limit))
}

func (s *couponService) ListDueNotifications(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRef, error) {
	return scanTenantRefs(ctx, privileged.Coupon.Query().
		Where(
			coupon.NotifyPendingEQ(true),
			coupon.Or(coupon.NotifyNextAtIsNil(), coupon.NotifyNextAtLTE(now)),
		).
		Limit(limit))
}

// change applies a visible change: a new version the source must hear about.
func (s *couponService) change(ctx context.Context, c *ent.Coupon, now time.Time, apply func(*ent.CouponUpdateOne)) (*ent.Coupon, error) {
	u := s.ec(ctx).Coupon.UpdateOneID(c.ID).
		AddVersion(1).
		SetChangedAt(now).
		SetNotifyPending(true).
		SetNotifyAttempts(0).
		ClearNotifyNextAt()
	apply(u)
	out, err := u.Save(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return out, nil
}

func (s *couponService) heldByPendingOrder(ctx context.Context, c *ent.Coupon) (bool, error) {
	if c.OrderID == nil {
		return false, nil
	}
	o, err := s.orders.GetByID(ctx, *c.OrderID)
	if errors.Is(err, repository.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return o.Status == order.StatusPending, nil
}

// lock takes the row lock in the request tx and loads the coupon.
func (s *couponService) lock(ctx context.Context, where ...predicateCoupon) (*ent.Coupon, error) {
	var rows []struct {
		ID string `json:"id"`
	}
	err := s.ec(ctx).Coupon.Query().
		Where(where...).
		Modify(func(sel *sql.Selector) {
			sel.Select(sel.C(coupon.FieldID)).ForUpdate()
		}).
		Scan(ctx, &rows)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	if len(rows) == 0 {
		return nil, ErrCouponNotFound
	}
	c, err := s.ec(ctx).Coupon.Get(ctx, rows[0].ID)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return c, nil
}

func normalizeCouponItems(in []CouponItemInput) ([]schema.CouponItem, error) {
	out := make([]schema.CouponItem, 0, len(in))
	seen := map[string]int{}
	units := 0
	for _, it := range in {
		if it.ProductID == "" || len(it.ProductID) > 32 || it.Quantity < 1 {
			return nil, fmt.Errorf("%w: each item needs a productId and a quantity of at least 1", ErrCouponInvalid)
		}
		units += it.Quantity
		if i, ok := seen[it.ProductID]; ok {
			out[i].Quantity += it.Quantity
			continue
		}
		seen[it.ProductID] = len(out)
		out = append(out, schema.CouponItem{ProductID: it.ProductID, Quantity: it.Quantity})
	}
	if units < 1 || units > CouponMaxUnits {
		return nil, fmt.Errorf("%w: a coupon holds 1 to %d units", ErrCouponInvalid, CouponMaxUnits)
	}
	return out, nil
}

// sameCouponItems compares what a coupon gives away, not what came back.
func sameCouponItems(a, b []schema.CouponItem) bool {
	if len(a) != len(b) {
		return false
	}
	qty := map[string]int{}
	for _, it := range a {
		qty[it.ProductID] = it.Quantity
	}
	for _, it := range b {
		if q, ok := qty[it.ProductID]; !ok || q != it.Quantity {
			return false
		}
	}
	return true
}

func sameRefunds(a, b []schema.CouponItem) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// couponNotifyBackoff grows from one minute to at most six hours.
func couponNotifyBackoff(attempts int) time.Duration {
	d := time.Minute
	for i := 0; i < attempts && d < 6*time.Hour; i++ {
		d *= 2
	}
	if d > 6*time.Hour {
		d = 6 * time.Hour
	}
	return d
}

const couponAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func couponCode() (string, error) {
	b := make([]byte, couponCodeLength)
	max := big.NewInt(int64(len(couponAlphabet)))
	for i := range b {
		n, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("coupon code: %w", err)
		}
		b[i] = couponAlphabet[n.Int64()]
	}
	return string(b), nil
}

func scanTenantRefs(ctx context.Context, q *ent.CouponQuery) ([]TenantRef, error) {
	var rows []struct {
		ID       string `json:"id"`
		TenantID string `json:"tenant_id"`
	}
	err := q.Modify(func(sel *sql.Selector) {
		sel.Select(sel.C(coupon.FieldID), sel.C(coupon.FieldTenantID))
	}).Scan(ctx, &rows)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	out := make([]TenantRef, len(rows))
	for i, r := range rows {
		out[i] = TenantRef{ID: r.ID, TenantID: r.TenantID}
	}
	return out, nil
}
