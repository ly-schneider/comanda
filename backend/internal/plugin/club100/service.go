package club100

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"backend/internal/database"
	"backend/internal/generated/ent"
	"backend/internal/generated/ent/club100booking"
	"backend/internal/generated/ent/order"
	"backend/internal/generated/ent/orderline"
	"backend/internal/generated/ent/predicate"
	"backend/internal/plugin"
	"backend/internal/repository"
	coresvc "backend/internal/service"

	"go.uber.org/zap"
)

const Key = "club100"

// couponLabel is shown next to the discount on the basket, the receipt and the order.
const couponLabel = "100er Club"

type predicateBooking = predicate.Club100Booking

var (
	ErrOrderNotBookable = errors.New("club100: order cannot be booked")
	ErrNoBooking        = errors.New("club100: order has no booking")
)

// CheckResult is the club's answer for a member and what booking it would
// take off the order.
type CheckResult struct {
	Redeemable    Redeemable
	DiscountCents int64
	TotalCents    int64
}

// BookResult is the order after the booking's discount.
type BookResult struct {
	OrderID       string
	Label         string
	DiscountCents int64
	TotalCents    int64
}

type Service interface {
	// Check asks the club what of a pending POS order is free for the member.
	// It books nothing.
	Check(ctx context.Context, orderID, memberID string) (CheckResult, error)
	// Book books the products with the club for a pending POS order, before any
	// money is taken, and applies the discount. Booking the same order again
	// returns the booking.
	Book(ctx context.Context, orderID, memberID string, products []ProductQuantity) (BookResult, error)
	// RemoveBooking takes the discount off a pending POS order and gives the
	// credit back to the club.
	RemoveBooking(ctx context.Context, orderID string) (*ent.Order, error)
	// BookCouponOrder books a shop order that uses one of the club's coupons.
	BookCouponOrder(ctx context.Context, c *ent.Coupon, o *ent.Order, units map[string]int) error
	OnOrderRefunded(ctx context.Context, o *ent.Order, in plugin.RefundedOrder) error
	TestConnection(ctx context.Context) plugin.ConnectionTestResult

	// ReleaseIfAbandoned settles a booking whose order is done: paid keeps the
	// credit used; gone, cancelled or never booked gives it back.
	ReleaseIfAbandoned(ctx context.Context, bookingID string) error
	// SendRefunds tells the club about credit to give back, for the tenant in ctx.
	SendRefunds(ctx context.Context, now time.Time) error
}

type service struct {
	appDB      *database.AppClient
	plugins    plugin.Service
	coupons    coresvc.CouponService
	bookings   BookingRepository
	club       Club
	orders     repository.OrderRepository
	orderLines repository.OrderLineRepository
	refunds    repository.RefundRepository
	logger     *zap.Logger
	// ownTx runs fn in a tenant transaction of its own that commits whatever
	// the request does afterwards.
	ownTx func(ctx context.Context, fn func(ctx context.Context) error) error
}

func NewService(
	appDB *database.AppClient,
	plugins plugin.Service,
	coupons coresvc.CouponService,
	bookings BookingRepository,
	club Club,
	orders repository.OrderRepository,
	orderLines repository.OrderLineRepository,
	refunds repository.RefundRepository,
	logger *zap.Logger,
) Service {
	s := &service{
		appDB: appDB, plugins: plugins, coupons: coupons, bookings: bookings, club: club,
		orders: orders, orderLines: orderLines, refunds: refunds, logger: logger,
	}
	s.ownTx = s.tenantTx
	return s
}

func (s *service) credentials(ctx context.Context) (Credentials, error) {
	raw, err := s.plugins.Config(ctx, Key)
	if err != nil {
		return Credentials{}, fmt.Errorf("read config: %w", err)
	}
	var cfg struct {
		BaseURL string `json:"baseUrl"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return Credentials{}, fmt.Errorf("read config: %w", err)
		}
	}
	secrets, err := s.plugins.Secrets(ctx, Key)
	if err != nil {
		return Credentials{}, fmt.Errorf("read secrets: %w", err)
	}
	return Credentials{BaseURL: strings.TrimSpace(cfg.BaseURL), APIKey: strings.TrimSpace(secrets["apiKey"])}, nil
}

func (s *service) Check(ctx context.Context, orderID, memberID string) (CheckResult, error) {
	o, err := s.posOrder(ctx, orderID)
	if err != nil {
		return CheckResult{}, err
	}
	lines, err := s.orderLines.GetByOrderID(ctx, o.ID)
	if err != nil {
		return CheckResult{}, fmt.Errorf("get order lines: %w", err)
	}
	creds, err := s.credentials(ctx)
	if err != nil {
		return CheckResult{}, err
	}
	res, err := s.club.Redeemable(ctx, creds, memberID, basketOf(lines))
	if err != nil {
		return CheckResult{}, err
	}
	discount, total, err := s.coupons.Preview(ctx, o.ID, 100, unitsOf(res.Products))
	if err != nil {
		return CheckResult{}, err
	}
	return CheckResult{Redeemable: res, DiscountCents: discount, TotalCents: total}, nil
}

func (s *service) Book(ctx context.Context, orderID, memberID string, products []ProductQuantity) (BookResult, error) {
	products = mergeProducts(products)
	if len(products) == 0 {
		return BookResult{}, fmt.Errorf("%w: no products", ErrOrderNotBookable)
	}
	o, err := s.posOrder(ctx, orderID)
	if err != nil {
		return BookResult{}, err
	}
	existing, err := s.bookings.GetByOrderID(ctx, o.ID)
	if err != nil {
		return BookResult{}, err
	}
	if existing != nil {
		if existing.State == club100booking.StateBooked {
			return s.bookResult(ctx, o.ID)
		}
		return BookResult{}, fmt.Errorf("%w: the order was already booked once; start a new order", ErrOrderNotBookable)
	}
	lines, err := s.orderLines.GetByOrderID(ctx, o.ID)
	if err != nil {
		return BookResult{}, fmt.Errorf("get order lines: %w", err)
	}
	held := unitsOf(basketOf(lines))
	for _, p := range products {
		if p.Quantity > held[p.ProductID] {
			return BookResult{}, fmt.Errorf("%w: order holds fewer units of %s", ErrOrderNotBookable, p.ProductID)
		}
	}

	b, redemption, err := s.bookWithClub(ctx, o.ID, memberID, "", products)
	if err != nil {
		return BookResult{}, err
	}
	maxUses := 1
	view, _, err := s.coupons.Create(ctx, coresvc.CouponInput{
		Label:     couponLabel,
		Percent:   100,
		MaxUses:   &maxUses,
		Issuer:    ptr(Key),
		Reference: ptr(b.ID),
		MemberID:  ptr(memberID),
		Products:  couponProducts(products),
	})
	if err != nil {
		return BookResult{}, err
	}
	applied, err := s.coupons.Use(ctx, view.Coupon.ID, o.ID)
	if err != nil {
		return BookResult{}, err
	}
	if err := s.bookings.MarkBooked(ctx, b.ID, trim(redemption.RedemptionID, 128), view.Coupon.ID); err != nil {
		return BookResult{}, err
	}
	return BookResult{OrderID: o.ID, Label: couponLabel, DiscountCents: applied.DiscountCents, TotalCents: applied.TotalCents}, nil
}

func (s *service) bookResult(ctx context.Context, orderID string) (BookResult, error) {
	o, err := s.orders.GetByID(ctx, orderID)
	if err != nil {
		return BookResult{}, err
	}
	lines, err := s.orderLines.GetByOrderID(ctx, orderID)
	if err != nil {
		return BookResult{}, fmt.Errorf("get order lines: %w", err)
	}
	var discount int64
	for _, l := range lines {
		discount += l.DiscountCents
	}
	return BookResult{OrderID: orderID, Label: couponLabel, DiscountCents: discount, TotalCents: o.TotalCents}, nil
}

func (s *service) RemoveBooking(ctx context.Context, orderID string) (*ent.Order, error) {
	b, err := s.bookings.LockByOrderID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if b == nil || b.State != club100booking.StateBooked || b.CouponID == nil {
		return nil, ErrNoBooking
	}
	o, err := s.coupons.RemoveFromOrder(ctx, *b.CouponID, orderID)
	if err != nil {
		return nil, err
	}
	if _, err := s.coupons.Cancel(ctx, *b.CouponID); err != nil {
		return nil, err
	}
	if err := s.bookings.Release(ctx, b.ID); err != nil {
		return nil, err
	}
	return o, nil
}

func (s *service) BookCouponOrder(ctx context.Context, c *ent.Coupon, o *ent.Order, units map[string]int) error {
	if c.MemberID == nil || *c.MemberID == "" {
		return &plugin.RefusalError{Status: http.StatusConflict, Code: DeclineMemberNotFound, Message: "The coupon names no member"}
	}
	products := make([]ProductQuantity, 0, len(units))
	for id, n := range units {
		products = append(products, ProductQuantity{ProductID: id, Quantity: n})
	}
	b, redemption, err := s.bookWithClub(ctx, o.ID, *c.MemberID, derefStr(c.Reference), mergeProducts(products))
	var decline *Decline
	switch {
	case errors.As(err, &decline):
		return &plugin.RefusalError{Status: http.StatusConflict, Code: decline.Code, Message: "The club declined"}
	case err != nil:
		return &plugin.RefusalError{Status: http.StatusServiceUnavailable, Code: "club_unavailable", Message: "The club's system is not reachable"}
	}
	return s.bookings.MarkBooked(ctx, b.ID, trim(redemption.RedemptionID, 128), c.ID)
}

// bookWithClub writes the booking as an intent and commits it, then asks the
// club. Committed first, a crash or a rolled-back request still leaves a row
// the background job releases. A decline removes the intent; no answer turns
// it into a release of whatever the club may have saved.
func (s *service) bookWithClub(ctx context.Context, orderID, memberID, couponReference string, products []ProductQuantity) (*ent.Club100Booking, Redemption, error) {
	creds, err := s.credentials(ctx)
	if err != nil {
		return nil, Redemption{}, err
	}
	if !creds.configured() {
		return nil, Redemption{}, fmt.Errorf("%w: not configured", ErrClubUnavailable)
	}
	var b *ent.Club100Booking
	if err := s.ownTx(ctx, func(tctx context.Context) error {
		var err error
		b, err = s.bookings.Create(tctx, orderID, club100booking.StateBooking)
		return err
	}); err != nil {
		return nil, Redemption{}, err
	}

	redemption, err := s.club.Redeem(ctx, creds, orderID, memberID, couponReference, products)
	if err == nil {
		return b, redemption, nil
	}
	var decline *Decline
	if errors.As(err, &decline) {
		if derr := s.ownTx(ctx, func(tctx context.Context) error { return s.bookings.Delete(tctx, b.ID) }); derr != nil {
			return nil, Redemption{}, errors.Join(err, derr)
		}
		return nil, Redemption{}, err
	}
	if rerr := s.ownTx(ctx, func(tctx context.Context) error { return s.bookings.Release(tctx, b.ID) }); rerr != nil {
		return nil, Redemption{}, errors.Join(err, rerr)
	}
	return nil, Redemption{}, err
}

func (s *service) tenantTx(ctx context.Context, fn func(ctx context.Context) error) error {
	tenantID, ok := repository.TenantIDFromContext(ctx)
	if !ok || s.appDB == nil {
		return errors.New("club100: no tenant for a transaction of its own")
	}
	return repository.RunInTenantTx(context.WithoutCancel(ctx), s.appDB.DB, tenantID, fn)
}

// posOrder returns a pending POS order.
func (s *service) posOrder(ctx context.Context, orderID string) (*ent.Order, error) {
	o, err := s.orders.GetByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if o.Status != order.StatusPending || o.Origin != order.OriginPos {
		return nil, fmt.Errorf("%w: not a pending POS order", ErrOrderNotBookable)
	}
	return o, nil
}

// OnOrderRefunded queues the club's refund totals once discounted units come
// back. The paid units of a line are refunded first, so a guest who returns
// one of a free and a paid burger gets money back and the free one stays used.
func (s *service) OnOrderRefunded(ctx context.Context, o *ent.Order, in plugin.RefundedOrder) error {
	b, err := s.bookings.LockByOrderID(ctx, o.ID)
	if err != nil || b == nil || b.State == club100booking.StateReleased || b.State == club100booking.StateBooking {
		return err
	}
	if in.Cancelled {
		return s.bookings.Release(ctx, b.ID)
	}
	if b.CouponID == nil {
		return nil
	}
	for _, l := range o.Edges.Lines {
		if l.CouponID != nil && *l.CouponID == *b.CouponID && coresvc.DiscountedUnitsReturned(l, in.RefundedUnits[l.ID]) > 0 {
			return s.bookings.RefundChanged(ctx, b.ID)
		}
	}
	return nil
}

func (s *service) ReleaseIfAbandoned(ctx context.Context, bookingID string) error {
	b, err := s.bookings.GetByID(ctx, bookingID)
	if err != nil || b == nil {
		return err
	}
	b, err = s.bookings.LockByOrderID(ctx, b.OrderID)
	if err != nil || b == nil {
		return err
	}
	switch b.State {
	case club100booking.StateBooking:
		// The request that wrote the intent never finished.
		return s.bookings.Release(ctx, b.ID)
	case club100booking.StateBooked:
	default:
		return nil
	}
	o, err := s.orders.GetByID(ctx, b.OrderID)
	switch {
	case errors.Is(err, repository.ErrNotFound):
		return s.bookings.Release(ctx, b.ID)
	case err != nil:
		return err
	case o.Status == order.StatusPending:
		return nil
	case o.Status == order.StatusCancelled:
		return s.bookings.Release(ctx, b.ID)
	default:
		return s.bookings.SetState(ctx, b.ID, club100booking.StatePaid)
	}
}

// SendRefunds sends up to one batch of pending refunds. The totals make a
// repeat harmless, so a booking stays pending until the club answers 200.
func (s *service) SendRefunds(ctx context.Context, now time.Time) error {
	due, err := s.bookings.ListDueRefundsForTenant(ctx, now, maxRefundOrders)
	if err != nil || len(due) == 0 {
		return err
	}
	creds, err := s.credentials(ctx)
	if err != nil {
		return err
	}
	orders := make([]OrderRefund, 0, len(due))
	ids := make([]string, 0, len(due))
	for _, b := range due {
		r, err := s.refundOf(ctx, b)
		if err != nil {
			return err
		}
		orders = append(orders, r)
		ids = append(ids, b.ID)
	}
	_, err = s.club.Refunds(ctx, creds, orders)
	// A failure is recorded, not returned: an error would roll the pause back
	// with the tenant tx, and the next pass would try again right away.
	switch {
	case err == nil:
		return s.bookings.RefundSent(ctx, due)
	case errors.Is(err, ErrClubRejected):
		// Sending it again won't help; the error log alerts the team, and a
		// fixed key or URL picks the refunds up a day later.
		s.logger.Error("club100 rejected refunds, retrying in a day", zap.Int("orders", len(ids)), zap.Error(err))
		return s.bookings.RefundFailed(ctx, ids, now.Add(24*time.Hour))
	default:
		next := now.Add(refundBackoff(due[0].RefundAttempts))
		s.logger.Warn("club100 refunds failed, retrying later", zap.Int("orders", len(ids)), zap.Time("next", next), zap.Error(err))
		return s.bookings.RefundFailed(ctx, ids, next)
	}
}

// refundOf states the booking's refunds as totals: a released booking gives
// the whole order back; otherwise each product's discounted units that came
// back so far.
func (s *service) refundOf(ctx context.Context, b *ent.Club100Booking) (OrderRefund, error) {
	if b.State == club100booking.StateReleased || b.CouponID == nil {
		return OrderRefund{OrderID: b.OrderID}, nil
	}
	lines, err := s.orderLines.GetByOrderID(ctx, b.OrderID)
	if err != nil {
		return OrderRefund{}, fmt.Errorf("get order lines: %w", err)
	}
	returned, err := s.refunds.SumSucceededLineQtyByOrder(ctx, b.OrderID)
	if err != nil {
		return OrderRefund{}, fmt.Errorf("get refunds: %w", err)
	}
	byProduct := map[string]int{}
	var productIDs []string
	for _, l := range lines {
		if l.CouponID == nil || *l.CouponID != *b.CouponID {
			continue
		}
		if _, seen := byProduct[l.ProductID]; !seen {
			productIDs = append(productIDs, l.ProductID)
		}
		byProduct[l.ProductID] += coresvc.DiscountedUnitsReturned(l, returned[l.ID])
	}
	products := make([]RefundedProduct, 0, len(productIDs))
	for _, id := range productIDs {
		products = append(products, RefundedProduct{ProductID: id, RefundedQuantity: byProduct[id]})
	}
	return OrderRefund{OrderID: b.OrderID, Products: products}, nil
}

func (s *service) TestConnection(ctx context.Context) plugin.ConnectionTestResult {
	creds, err := s.credentials(ctx)
	if err != nil {
		return plugin.ConnectionTestResult{Result: "unexpected", Message: "Die Einstellungen konnten nicht gelesen werden."}
	}
	if !creds.configured() {
		return plugin.ConnectionTestResult{Result: "not_configured", Message: "URL oder API-Schlüssel fehlt."}
	}
	_, err = s.club.Redeemable(ctx, creds, randomMemberID(), []ProductQuantity{{ProductID: "verbindungstest", Quantity: 1}})
	var decline *Decline
	var rejected *rejectedError
	switch {
	case err == nil, errors.As(err, &decline):
		return plugin.ConnectionTestResult{Result: "ok", Message: "Die Verbindung funktioniert: Der 100er Club hat geantwortet."}
	case errors.As(err, &rejected) && rejected.Status == http.StatusUnauthorized:
		return plugin.ConnectionTestResult{Result: "wrong_key", Message: "Der 100er Club hat den API-Schlüssel abgelehnt."}
	case errors.Is(err, ErrClubRejected):
		return plugin.ConnectionTestResult{Result: "unexpected", Message: "Der 100er Club hat die Anfrage abgelehnt (400)."}
	default:
		return plugin.ConnectionTestResult{Result: "unreachable", Message: "Der 100er Club ist nicht erreichbar. Stimmt die URL?"}
	}
}

// refundBackoff grows from one minute to at most six hours.
func refundBackoff(attempts int) time.Duration {
	d := time.Minute
	for i := 0; i < attempts && d < 6*time.Hour; i++ {
		d *= 2
	}
	if d > 6*time.Hour {
		d = 6 * time.Hour
	}
	return d
}

// basketOf lists the products a guest picked, each once with its units: no
// deposit lines and no bundle components, which belong to their parent.
func basketOf(lines []*ent.OrderLine) []ProductQuantity {
	var out []ProductQuantity
	for _, l := range lines {
		if l.LineType == orderline.LineTypeDeposit || l.LineType == orderline.LineTypeComponent || l.ParentLineID != nil {
			continue
		}
		out = append(out, ProductQuantity{ProductID: l.ProductID, Name: l.Title, Quantity: l.Quantity})
	}
	return mergeProducts(out)
}

func unitsOf(products []ProductQuantity) map[string]int {
	out := make(map[string]int, len(products))
	for _, p := range products {
		out[p.ProductID] += p.Quantity
	}
	return out
}

func couponProducts(products []ProductQuantity) []coresvc.CouponProductInput {
	out := make([]coresvc.CouponProductInput, len(products))
	for i, p := range products {
		out[i] = coresvc.CouponProductInput{ProductID: p.ProductID, Units: p.Quantity}
	}
	return out
}

// mergeProducts lists each product once with its units added up, the way the
// club expects a basket.
func mergeProducts(products []ProductQuantity) []ProductQuantity {
	out := make([]ProductQuantity, 0, len(products))
	at := map[string]int{}
	for _, p := range products {
		if p.ProductID == "" || p.Quantity <= 0 {
			continue
		}
		if i, ok := at[p.ProductID]; ok {
			out[i].Quantity += p.Quantity
			continue
		}
		at[p.ProductID] = len(out)
		out = append(out, p)
	}
	return out
}

func randomMemberID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func trim(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}

func ptr[T any](v T) *T { return &v }

func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
