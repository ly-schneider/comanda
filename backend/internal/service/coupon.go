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
	"backend/internal/generated/ent/couponproduct"
	"backend/internal/generated/ent/couponuse"
	"backend/internal/generated/ent/order"
	"backend/internal/generated/ent/predicate"
	"backend/internal/generated/ent/product"
	"backend/internal/plugin"
	"backend/internal/repository"

	"entgo.io/ent/dialect/sql"
)

var (
	ErrCouponInvalid           = errors.New("coupon: invalid request")
	ErrCouponReferenceConflict = errors.New("coupon: reference was used for a different coupon")
	ErrCouponNotFound          = errors.New("coupon: not found")
	ErrCouponNotOpen           = errors.New("coupon: used, expired or cancelled")
	ErrCouponInUse             = errors.New("coupon: held by an order being paid")
	ErrCouponNotApplicable     = errors.New("coupon: nothing on the order to discount")
	ErrCouponOrderNotPending   = errors.New("coupon: order is not pending")
)

// CouponProductUnavailableError names the first product that can't be sold now.
type CouponProductUnavailableError struct {
	ProductID string
}

func (e *CouponProductUnavailableError) Error() string {
	return "coupon: product not available: " + e.ProductID
}

const (
	CouponMaxLinkUnits    = 10
	CouponDefaultLifetime = 30 * time.Minute
	CouponMinLifetime     = 5 * time.Minute
	CouponMaxLifetime     = 24 * time.Hour
	couponCodeLength      = 24

	CouponStatusOpen      = "open"
	CouponStatusRedeemed  = "redeemed"
	CouponStatusExpired   = "expired"
	CouponStatusCancelled = "cancelled"
)

type CouponProductInput struct {
	ProductID string
	Units     int
}

type CouponInput struct {
	Label     string
	Scope     coupon.Scope
	Percent   int
	MaxUses   *int
	ExpiresAt *time.Time
	Issuer    *string
	Reference *string
	MemberID  *string
	// WithCode gives the coupon a secret link code, and checks that every
	// product can be sold right now and that it holds at most 10 units.
	WithCode bool
	Products []CouponProductInput
}

// CouponView is a coupon with its products and how often paid orders used it.
type CouponView struct {
	Coupon   *ent.Coupon
	Products []*ent.CouponProduct
	Uses     int
	Status   string
}

// AppliedCoupon is what using a coupon did to an order.
type AppliedCoupon struct {
	CouponID      string
	Label         string
	DiscountCents int64
	TotalCents    int64
}

type CouponService interface {
	// Create returns the existing coupon for a repeated issuer reference with
	// the same body, created = false.
	Create(ctx context.Context, in CouponInput) (v *CouponView, created bool, err error)
	GetByCode(ctx context.Context, code string) (*CouponView, error)
	List(ctx context.Context, limit int) ([]*CouponView, error)
	Cancel(ctx context.Context, id string) (*CouponView, error)
	// Labels returns the labels of the given coupons by id.
	Labels(ctx context.Context, ids []string) (map[string]string, error)

	// UseCode applies the coupon behind a shop link to a pending order. A
	// plugin that issued it books first and may refuse.
	UseCode(ctx context.Context, code, orderID string) (*AppliedCoupon, error)
	// Use applies a coupon to a pending order without asking its issuer: the
	// issuer is the one applying it.
	Use(ctx context.Context, couponID, orderID string) (*AppliedCoupon, error)
	// Preview says what an items coupon with these units would take off a
	// pending order. It changes nothing.
	Preview(ctx context.Context, orderID string, percent int, units map[string]int) (discount, total int64, err error)
	// RemoveFromOrder takes a coupon's discount off a pending order and frees
	// the use.
	RemoveFromOrder(ctx context.Context, couponID, orderID string) (*ent.Order, error)
}

type couponService struct {
	client   *ent.Client
	plugins  plugin.Service
	products ProductService
	orders   repository.OrderRepository
	lines    repository.OrderLineRepository
}

func NewCouponService(
	client *ent.Client,
	plugins plugin.Service,
	products ProductService,
	orders repository.OrderRepository,
	lines repository.OrderLineRepository,
) CouponService {
	return &couponService{client: client, plugins: plugins, products: products, orders: orders, lines: lines}
}

func (s *couponService) ec(ctx context.Context) *ent.Client {
	return repository.ClientFromContext(ctx, s.client)
}

func (s *couponService) Create(ctx context.Context, in CouponInput) (*CouponView, bool, error) {
	products, err := normalizeCouponProducts(in.Products, in.WithCode)
	if err != nil {
		return nil, false, err
	}
	if in.Scope == "" {
		in.Scope = coupon.ScopeItems
	}
	if in.Label == "" || len([]rune(in.Label)) > 60 || in.Percent < 1 || in.Percent > 100 {
		return nil, false, fmt.Errorf("%w: label (1–60) and percent (1–100) are required", ErrCouponInvalid)
	}
	if in.Scope == coupon.ScopeItems && len(products) == 0 {
		return nil, false, fmt.Errorf("%w: an items coupon needs products", ErrCouponInvalid)
	}

	if in.Issuer != nil && in.Reference != nil {
		existing, err := s.ec(ctx).Coupon.Query().
			Where(coupon.IssuerEQ(*in.Issuer), coupon.ReferenceEQ(*in.Reference)).
			WithProducts().
			Only(ctx)
		if err == nil {
			if !sameCoupon(existing, in, products) {
				return nil, false, ErrCouponReferenceConflict
			}
			v, err := s.view(ctx, existing)
			return v, false, err
		}
		if !ent.IsNotFound(err) {
			return nil, false, repository.TranslateError(err)
		}
	}

	if in.WithCode {
		if err := s.checkSellable(ctx, products); err != nil {
			return nil, false, err
		}
	}

	create := s.ec(ctx).Coupon.Create().
		SetLabel(in.Label).
		SetScope(in.Scope).
		SetPercent(in.Percent).
		SetNillableMaxUses(in.MaxUses).
		SetNillableExpiresAt(in.ExpiresAt).
		SetNillableIssuer(in.Issuer).
		SetNillableReference(in.Reference).
		SetNillableMemberID(in.MemberID)
	if in.WithCode {
		code, err := couponCode()
		if err != nil {
			return nil, false, err
		}
		create.SetCode(code)
	}
	c, err := create.Save(ctx)
	if err != nil {
		return nil, false, repository.TranslateError(err)
	}
	for _, p := range products {
		if err := s.ec(ctx).CouponProduct.Create().
			SetCouponID(c.ID).
			SetProductID(p.ProductID).
			SetUnits(p.Units).
			Exec(ctx); err != nil {
			return nil, false, repository.TranslateError(err)
		}
	}
	c, err = s.ec(ctx).Coupon.Query().Where(coupon.IDEQ(c.ID)).WithProducts().Only(ctx)
	if err != nil {
		return nil, false, repository.TranslateError(err)
	}
	v, err := s.view(ctx, c)
	return v, true, err
}

func (s *couponService) checkSellable(ctx context.Context, products []CouponProductInput) error {
	ids := make([]string, len(products))
	for i, p := range products {
		ids[i] = p.ProductID
	}
	buyable, err := s.products.FilterBuyable(ctx, ids)
	if err != nil {
		return fmt.Errorf("check products: %w", err)
	}
	rows, err := s.products.GetByIDs(ctx, ids)
	if err != nil {
		return fmt.Errorf("load products: %w", err)
	}
	simple := make(map[string]bool, len(rows))
	for _, p := range rows {
		simple[p.ID] = p.Type == product.TypeSimple
	}
	// Same rule as the checkout: a simple product needs stock on hand.
	stock, err := s.products.GetStockBatch(ctx, ids)
	if err != nil {
		return fmt.Errorf("check stock: %w", err)
	}
	for _, p := range products {
		if _, ok := buyable[p.ProductID]; !ok {
			return &CouponProductUnavailableError{ProductID: p.ProductID}
		}
		if simple[p.ProductID] && stock[p.ProductID] < p.Units {
			return &CouponProductUnavailableError{ProductID: p.ProductID}
		}
	}
	return nil
}

func (s *couponService) GetByCode(ctx context.Context, code string) (*CouponView, error) {
	if code == "" || len(code) > 40 {
		return nil, ErrCouponNotFound
	}
	c, err := s.ec(ctx).Coupon.Query().Where(coupon.CodeEQ(code)).WithProducts().Only(ctx)
	if ent.IsNotFound(err) {
		return nil, ErrCouponNotFound
	}
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return s.view(ctx, c)
}

func (s *couponService) List(ctx context.Context, limit int) ([]*CouponView, error) {
	rows, err := s.ec(ctx).Coupon.Query().
		WithProducts().
		Order(ent.Desc(coupon.FieldCreatedAt)).
		Limit(limit).
		All(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	ids := make([]string, len(rows))
	for i, c := range rows {
		ids[i] = c.ID
	}
	paid, _, err := s.countUses(ctx, ids...)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := make([]*CouponView, len(rows))
	for i, c := range rows {
		out[i] = &CouponView{Coupon: c, Products: c.Edges.Products, Uses: paid[c.ID], Status: couponStatus(c, paid[c.ID], now)}
	}
	return out, nil
}

func (s *couponService) Cancel(ctx context.Context, id string) (*CouponView, error) {
	c, err := s.lock(ctx, coupon.IDEQ(id))
	if err != nil {
		return nil, err
	}
	if c.CancelledAt == nil {
		_, pending, err := s.countUses(ctx, c.ID)
		if err != nil {
			return nil, err
		}
		if pending[c.ID] > 0 {
			return nil, ErrCouponInUse
		}
		if err := s.ec(ctx).Coupon.UpdateOneID(c.ID).SetCancelledAt(time.Now()).Exec(ctx); err != nil {
			return nil, repository.TranslateError(err)
		}
	}
	c, err = s.ec(ctx).Coupon.Query().Where(coupon.IDEQ(id)).WithProducts().Only(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return s.view(ctx, c)
}

func (s *couponService) Labels(ctx context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.ec(ctx).Coupon.Query().Where(coupon.IDIn(ids...)).All(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	for _, c := range rows {
		out[c.ID] = c.Label
	}
	return out, nil
}

func (s *couponService) UseCode(ctx context.Context, code, orderID string) (*AppliedCoupon, error) {
	if code == "" || len(code) > 40 {
		return nil, ErrCouponNotFound
	}
	c, err := s.lock(ctx, coupon.CodeEQ(code))
	if err != nil {
		return nil, err
	}
	return s.use(ctx, c, orderID, true)
}

func (s *couponService) Use(ctx context.Context, couponID, orderID string) (*AppliedCoupon, error) {
	c, err := s.lock(ctx, coupon.IDEQ(couponID))
	if err != nil {
		return nil, err
	}
	return s.use(ctx, c, orderID, false)
}

// use runs with the coupon row locked, so two orders can't both take its last use.
func (s *couponService) use(ctx context.Context, c *ent.Coupon, orderID string, askIssuer bool) (*AppliedCoupon, error) {
	paid, pending, err := s.countUses(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	switch status := couponStatus(c, paid[c.ID], time.Now()); {
	case status != CouponStatusOpen:
		return nil, ErrCouponNotOpen
	case c.MaxUses != nil && paid[c.ID]+pending[c.ID] >= *c.MaxUses:
		return nil, ErrCouponInUse
	}

	o, lines, err := s.pendingOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	units, err := s.couponUnits(ctx, c)
	if err != nil {
		return nil, err
	}
	plan := planDiscount(lines, c.Scope, c.Percent, units)
	if len(plan) == 0 {
		return nil, ErrCouponNotApplicable
	}

	if askIssuer && c.Issuer != nil {
		booker, err := s.plugins.CouponBooker(ctx, *c.Issuer)
		switch {
		case err == nil:
			if err := booker.BookCouponOrder(ctx, c, o, unitsByProduct(plan)); err != nil {
				return nil, err
			}
		case errors.Is(err, plugin.ErrNoCouponBooker):
		default:
			// An issuer that is gone or switched off can't agree to the order.
			return nil, ErrCouponNotOpen
		}
	}

	for _, d := range plan {
		if err := s.ec(ctx).OrderLine.UpdateOneID(d.LineID).
			SetDiscountedUnits(d.Units).
			SetDiscountCents(d.cents()).
			SetCouponID(c.ID).
			Exec(ctx); err != nil {
			return nil, repository.TranslateError(err)
		}
	}
	discount := totalDiscount(plan)
	total := o.TotalCents - discount
	if err := s.ec(ctx).Order.UpdateOneID(o.ID).SetTotalCents(total).Exec(ctx); err != nil {
		return nil, repository.TranslateError(err)
	}
	if err := s.ec(ctx).CouponUse.Create().SetCouponID(c.ID).SetOrderID(o.ID).Exec(ctx); err != nil {
		return nil, repository.TranslateError(err)
	}
	return &AppliedCoupon{CouponID: c.ID, Label: c.Label, DiscountCents: discount, TotalCents: total}, nil
}

func (s *couponService) Preview(ctx context.Context, orderID string, percent int, units map[string]int) (int64, int64, error) {
	o, err := s.orders.GetByID(ctx, orderID)
	if err != nil {
		return 0, 0, err
	}
	lines, err := s.lines.GetByOrderID(ctx, orderID)
	if err != nil {
		return 0, 0, fmt.Errorf("get order lines: %w", err)
	}
	discount := totalDiscount(planDiscount(lines, coupon.ScopeItems, percent, units))
	return discount, o.TotalCents - discount, nil
}

func (s *couponService) RemoveFromOrder(ctx context.Context, couponID, orderID string) (*ent.Order, error) {
	o, lines, err := s.pendingOrder(ctx, orderID)
	if err != nil {
		return nil, err
	}
	var back int64
	for _, l := range lines {
		if l.CouponID == nil || *l.CouponID != couponID {
			continue
		}
		back += l.DiscountCents
		if err := s.ec(ctx).OrderLine.UpdateOneID(l.ID).
			SetDiscountedUnits(0).
			SetDiscountCents(0).
			ClearCouponID().
			Exec(ctx); err != nil {
			return nil, repository.TranslateError(err)
		}
	}
	if _, err := s.ec(ctx).CouponUse.Delete().
		Where(couponuse.CouponIDEQ(couponID), couponuse.OrderIDEQ(orderID)).
		Exec(ctx); err != nil {
		return nil, repository.TranslateError(err)
	}
	o, err = s.ec(ctx).Order.UpdateOneID(o.ID).SetTotalCents(o.TotalCents + back).Save(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return o, nil
}

// pendingOrder locks a pending order and loads its lines.
func (s *couponService) pendingOrder(ctx context.Context, orderID string) (*ent.Order, []*ent.OrderLine, error) {
	if err := s.orders.LockByID(ctx, orderID); err != nil {
		return nil, nil, err
	}
	o, err := s.orders.GetByID(ctx, orderID)
	if err != nil {
		return nil, nil, err
	}
	if o.Status != order.StatusPending {
		return nil, nil, ErrCouponOrderNotPending
	}
	lines, err := s.lines.GetByOrderID(ctx, orderID)
	if err != nil {
		return nil, nil, fmt.Errorf("get order lines: %w", err)
	}
	return o, lines, nil
}

func (s *couponService) couponUnits(ctx context.Context, c *ent.Coupon) (map[string]int, error) {
	rows, err := s.ec(ctx).CouponProduct.Query().Where(couponproduct.CouponIDEQ(c.ID)).All(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	units := make(map[string]int, len(rows))
	for _, p := range rows {
		units[p.ProductID] += p.Units
	}
	return units, nil
}

// countUses counts, per coupon, the uses by orders that were paid (or since
// refunded) and those still being paid. A cancelled order's use doesn't count.
func (s *couponService) countUses(ctx context.Context, ids ...string) (paid, pending map[string]int, err error) {
	paid, pending = map[string]int{}, map[string]int{}
	if len(ids) == 0 {
		return paid, pending, nil
	}
	uses, err := s.ec(ctx).CouponUse.Query().
		Where(couponuse.CouponIDIn(ids...)).
		WithOrder().
		All(ctx)
	if err != nil {
		return nil, nil, repository.TranslateError(err)
	}
	for _, u := range uses {
		o := u.Edges.Order
		switch {
		case o == nil || o.Status == order.StatusCancelled:
		case o.Status == order.StatusPending:
			pending[u.CouponID]++
		default:
			paid[u.CouponID]++
		}
	}
	return paid, pending, nil
}

func (s *couponService) view(ctx context.Context, c *ent.Coupon) (*CouponView, error) {
	paid, _, err := s.countUses(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return &CouponView{Coupon: c, Products: c.Edges.Products, Uses: paid[c.ID], Status: couponStatus(c, paid[c.ID], time.Now())}, nil
}

func couponStatus(c *ent.Coupon, paidUses int, now time.Time) string {
	switch {
	case c.CancelledAt != nil:
		return CouponStatusCancelled
	case c.MaxUses != nil && paidUses >= *c.MaxUses:
		return CouponStatusRedeemed
	case c.ExpiresAt != nil && !now.Before(*c.ExpiresAt):
		return CouponStatusExpired
	default:
		return CouponStatusOpen
	}
}

// lock takes the coupon's row lock in the request tx and loads it.
func (s *couponService) lock(ctx context.Context, where ...predicate.Coupon) (*ent.Coupon, error) {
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

func normalizeCouponProducts(in []CouponProductInput, link bool) ([]CouponProductInput, error) {
	out := make([]CouponProductInput, 0, len(in))
	seen := map[string]int{}
	units := 0
	for _, p := range in {
		if p.ProductID == "" || len(p.ProductID) > 32 || p.Units < 1 {
			return nil, fmt.Errorf("%w: each item needs a productId and a quantity of at least 1", ErrCouponInvalid)
		}
		units += p.Units
		if i, ok := seen[p.ProductID]; ok {
			out[i].Units += p.Units
			continue
		}
		seen[p.ProductID] = len(out)
		out = append(out, p)
	}
	if link && units > CouponMaxLinkUnits {
		return nil, fmt.Errorf("%w: a coupon holds at most %d units", ErrCouponInvalid, CouponMaxLinkUnits)
	}
	return out, nil
}

// sameCoupon compares what a repeated create asks for with what exists.
func sameCoupon(c *ent.Coupon, in CouponInput, products []CouponProductInput) bool {
	if c.Label != in.Label || c.Percent != in.Percent || !sameStringPtr(c.MemberID, in.MemberID) {
		return false
	}
	if len(c.Edges.Products) != len(products) {
		return false
	}
	units := map[string]int{}
	for _, p := range c.Edges.Products {
		units[p.ProductID] = p.Units
	}
	for _, p := range products {
		if units[p.ProductID] != p.Units {
			return false
		}
	}
	return true
}

func sameStringPtr(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

const couponAlphabet = "23456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func couponCode() (string, error) {
	return randomString(couponAlphabet, couponCodeLength)
}

func randomString(alphabet string, n int) (string, error) {
	b := make([]byte, n)
	max := big.NewInt(int64(len(alphabet)))
	for i := range b {
		r, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", fmt.Errorf("random string: %w", err)
		}
		b[i] = alphabet[r.Int64()]
	}
	return string(b), nil
}
