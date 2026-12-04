package club100

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/internal/database"
	"backend/internal/generated/ent"
	"backend/internal/generated/ent/club100booking"
	"backend/internal/generated/ent/coupon"
	"backend/internal/generated/ent/order"
	"backend/internal/generated/ent/orderline"
	"backend/internal/generated/ent/predicate"
	"backend/internal/plugin"
	"backend/internal/repository"
	"backend/internal/schema"

	"go.uber.org/zap"
)

const Key = "club100"

type (
	schemaProduct    = schema.Club100BookedProduct
	predicateBooking = predicate.Club100Booking
)

var (
	ErrOrderNotBookable = errors.New("club100: order cannot be booked")
	ErrNoBooking        = errors.New("club100: order has no booking")
)

type Service interface {
	// Check asks the club what of the basket is free for this member. It books nothing.
	Check(ctx context.Context, memberID string, basket []ProductQuantity) (Redeemable, error)
	// Book books the redemption with the club for a pending till order, before
	// any money is taken. Booking the same order again returns its booking.
	Book(ctx context.Context, orderID, memberID, memberName string, products []ProductQuantity) (*ent.Club100Booking, error)
	ValidatePayment(ctx context.Context, orderID string) error
	MarkPaid(ctx context.Context, orderID string) error
	OnOrderRefunded(ctx context.Context, o *ent.Order, in plugin.RefundedOrder) error
	Configured(ctx context.Context) (bool, error)
	// CouponChanged tells the club about a coupon it created.
	CouponChanged(ctx context.Context, c *ent.Coupon) error

	// ReleaseIfAbandoned gives the credit of a booked order back once the order
	// is gone or cancelled without being paid.
	ReleaseIfAbandoned(ctx context.Context, bookingID string) error
	// SendRefunds tells the club about credit to give back, for the tenant in ctx.
	SendRefunds(ctx context.Context, now time.Time) error
}

type service struct {
	appDB      *database.AppClient
	plugins    plugin.Service
	bookings   BookingRepository
	club       Club
	orders     repository.OrderRepository
	orderLines repository.OrderLineRepository
	payments   repository.OrderPaymentRepository
	logger     *zap.Logger
}

func NewService(
	appDB *database.AppClient,
	plugins plugin.Service,
	bookings BookingRepository,
	club Club,
	orders repository.OrderRepository,
	orderLines repository.OrderLineRepository,
	payments repository.OrderPaymentRepository,
	logger *zap.Logger,
) Service {
	return &service{appDB: appDB, plugins: plugins, bookings: bookings, club: club, orders: orders, orderLines: orderLines, payments: payments, logger: logger}
}

func (s *service) credentials(ctx context.Context) (Credentials, error) {
	secrets, err := s.plugins.Secrets(ctx, Key)
	if err != nil {
		return Credentials{}, fmt.Errorf("read secrets: %w", err)
	}
	return Credentials{BaseURL: strings.TrimSpace(secrets["baseUrl"]), APIKey: strings.TrimSpace(secrets["apiKey"])}, nil
}

func (s *service) Configured(ctx context.Context) (bool, error) {
	creds, err := s.credentials(ctx)
	if err != nil {
		return false, err
	}
	return creds.configured(), nil
}

func (s *service) CouponChanged(ctx context.Context, c *ent.Coupon) error {
	creds, err := s.credentials(ctx)
	if err != nil {
		return err
	}
	state := CouponState{
		CouponID:  c.ID,
		Reference: c.Reference,
		Status:    string(c.Status),
		Version:   c.Version,
		ChangedAt: c.ChangedAt.UTC(),
		Products:  make([]CouponProduct, 0, len(c.Items)),
	}
	if c.Status == coupon.StatusRedeemed && c.OrderID != nil {
		state.OrderID = *c.OrderID
	}
	for _, it := range c.Items {
		state.Products = append(state.Products, CouponProduct{ProductID: it.ProductID, Quantity: it.Quantity, RefundedQuantity: it.RefundedQuantity})
	}
	err = s.club.CouponChanged(ctx, creds, state)
	if errors.Is(err, ErrClubRejected) {
		return errors.Join(err, plugin.ErrStopRetry)
	}
	return err
}

func (s *service) Check(ctx context.Context, memberID string, basket []ProductQuantity) (Redeemable, error) {
	creds, err := s.credentials(ctx)
	if err != nil {
		return Redeemable{}, err
	}
	return s.club.Redeemable(ctx, creds, memberID, mergeProducts(basket))
}

func (s *service) Book(ctx context.Context, orderID, memberID, memberName string, products []ProductQuantity) (*ent.Club100Booking, error) {
	products = mergeProducts(products)
	if len(products) == 0 {
		return nil, fmt.Errorf("%w: no products", ErrOrderNotBookable)
	}
	if err := s.orders.LockByID(ctx, orderID); err != nil {
		return nil, err
	}
	o, err := s.orders.GetByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if o.Status != order.StatusPending || o.Origin != order.OriginPos {
		return nil, fmt.Errorf("%w: order is not a pending till order", ErrOrderNotBookable)
	}
	existing, err := s.bookings.LockByOrderID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		if existing.State == club100booking.StateBooked && existing.MemberID == memberID {
			return existing, nil
		}
		return nil, fmt.Errorf("%w: order already has a club booking", ErrOrderNotBookable)
	}

	units, err := s.orderUnits(ctx, orderID)
	if err != nil {
		return nil, err
	}
	for _, p := range products {
		if p.Quantity > units[p.ProductID] {
			return nil, fmt.Errorf("%w: order holds fewer units of %s", ErrOrderNotBookable, p.ProductID)
		}
	}

	creds, err := s.credentials(ctx)
	if err != nil {
		return nil, err
	}
	booked, err := s.club.Redeem(ctx, creds, orderID, memberID, products)
	var decline *Decline
	switch {
	case err == nil:
		b, cerr := s.bookings.Create(ctx, NewBooking{
			OrderID:      orderID,
			MemberID:     memberID,
			MemberName:   trim(memberName, 200),
			RedemptionID: trim(booked.RedemptionID, 128),
			Products:     toSchemaProducts(products),
			State:        club100booking.StateBooked,
		})
		if cerr != nil {
			return nil, errors.Join(cerr, s.releaseUnrecorded(ctx, orderID, memberID, memberName, products))
		}
		return b, nil
	case errors.As(err, &decline):
		return nil, err
	case errors.Is(err, ErrClubUnavailable):
		return nil, errors.Join(err, s.releaseUnrecorded(ctx, orderID, memberID, memberName, products))
	default:
		return nil, err
	}
}

// releaseUnrecorded hands the credit back for a booking the club may have
// saved without us recording it: no answer, or our own write failed. It runs
// in its own transaction, because the failed request rolls back its own.
func (s *service) releaseUnrecorded(ctx context.Context, orderID, memberID, memberName string, products []ProductQuantity) error {
	tenantID, ok := repository.TenantIDFromContext(ctx)
	if !ok || s.appDB == nil {
		return errors.New("club100: no tenant to record the release")
	}
	return repository.RunInTenantTx(context.WithoutCancel(ctx), s.appDB.DB, tenantID, func(tctx context.Context) error {
		_, err := s.bookings.Create(tctx, NewBooking{
			OrderID:       orderID,
			MemberID:      memberID,
			MemberName:    trim(memberName, 200),
			Products:      fullyRefunded(toSchemaProducts(products)),
			State:         club100booking.StateReleased,
			RefundPending: true,
		})
		return err
	})
}

// orderUnits counts the units per product a guest picked: no deposit lines and
// no bundle components, which belong to their parent.
func (s *service) orderUnits(ctx context.Context, orderID string) (map[string]int, error) {
	lines, err := s.orderLines.GetByOrderID(ctx, orderID)
	if err != nil {
		return nil, fmt.Errorf("get order lines: %w", err)
	}
	units := map[string]int{}
	for _, l := range lines {
		if l.LineType == orderline.LineTypeDeposit || l.LineType == orderline.LineTypeComponent || l.ParentLineID != nil {
			continue
		}
		units[l.ProductID] += l.Quantity
	}
	return units, nil
}

func (s *service) ValidatePayment(ctx context.Context, orderID string) error {
	b, err := s.bookings.LockByOrderID(ctx, orderID)
	if err != nil {
		return err
	}
	if b == nil || b.State != club100booking.StateBooked {
		return ErrNoBooking
	}
	return nil
}

func (s *service) MarkPaid(ctx context.Context, orderID string) error {
	b, err := s.bookings.LockByOrderID(ctx, orderID)
	if err != nil {
		return err
	}
	if b == nil || b.State != club100booking.StateBooked {
		return ErrNoBooking
	}
	return s.bookings.SetState(ctx, b.ID, club100booking.StatePaid)
}

// OnOrderRefunded gives back the credit of free units that came back. The paid
// units of a product are refunded first: a guest who returns one of a free and
// a paid burger gets money back, and the free one stays used.
func (s *service) OnOrderRefunded(ctx context.Context, o *ent.Order, in plugin.RefundedOrder) error {
	b, err := s.bookings.LockByOrderID(ctx, o.ID)
	if err != nil || b == nil || b.State == club100booking.StateReleased {
		return err
	}
	if in.Cancelled {
		return s.bookings.SetRefunds(ctx, b.ID, fullyRefunded(b.Products), club100booking.StateReleased)
	}
	lines, err := s.orderLines.GetByOrderID(ctx, o.ID)
	if err != nil {
		return fmt.Errorf("get order lines: %w", err)
	}
	ordered := map[string]int{}
	returned := map[string]int{}
	for _, l := range lines {
		if l.LineType == orderline.LineTypeDeposit || l.LineType == orderline.LineTypeComponent || l.ParentLineID != nil {
			continue
		}
		ordered[l.ProductID] += l.Quantity
		returned[l.ProductID] += in.RefundedUnits[l.ID]
	}
	next := refundedFreeUnits(b.Products, ordered, returned)
	if sameRefunds(b.Products, next) {
		return nil
	}
	return s.bookings.SetRefunds(ctx, b.ID, next, b.State)
}

func (s *service) ReleaseIfAbandoned(ctx context.Context, bookingID string) error {
	b, err := s.bookings.GetByID(ctx, bookingID)
	if err != nil || b == nil {
		return err
	}
	b, err = s.bookings.LockByOrderID(ctx, b.OrderID)
	if err != nil || b == nil || b.State != club100booking.StateBooked {
		return err
	}
	o, err := s.orders.GetByID(ctx, b.OrderID)
	switch {
	case errors.Is(err, repository.ErrNotFound):
	case err != nil:
		return err
	case o.Status == order.StatusPending:
		return nil
	case o.Status == order.StatusCancelled:
	default:
		// Paid: the credit stays used only if the payment carried the club,
		// i.e. the member actually got the products for free.
		withClub, err := s.paidWithClub(ctx, o.ID)
		if err != nil {
			return err
		}
		if withClub {
			return s.bookings.SetState(ctx, b.ID, club100booking.StatePaid)
		}
	}
	return s.bookings.SetRefunds(ctx, b.ID, fullyRefunded(b.Products), club100booking.StateReleased)
}

func (s *service) paidWithClub(ctx context.Context, orderID string) (bool, error) {
	payments, err := s.payments.GetByOrderID(ctx, orderID)
	if err != nil {
		return false, err
	}
	for _, p := range payments {
		if p.PluginKey != nil && *p.PluginKey == Key {
			return true, nil
		}
	}
	return false, nil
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
		orders = append(orders, refundOf(b))
		ids = append(ids, b.ID)
	}
	_, err = s.club.Refunds(ctx, creds, orders)
	// A failure is recorded, not returned: an error would roll the pause back
	// with the tenant tx, and the next pass would try again right away.
	switch {
	case err == nil:
		return s.bookings.RefundSent(ctx, ids)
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

func refundOf(b *ent.Club100Booking) OrderRefund {
	if b.State == club100booking.StateReleased {
		return OrderRefund{OrderID: b.OrderID}
	}
	products := make([]RefundedProduct, 0, len(b.Products))
	for _, p := range b.Products {
		products = append(products, RefundedProduct{ProductID: p.ProductID, RefundedQuantity: p.RefundedQuantity})
	}
	return OrderRefund{OrderID: b.OrderID, Products: products}
}

// refundedFreeUnits says how many free units of each booked product are back,
// given what the order holds and what was returned so far.
func refundedFreeUnits(booked []schemaProduct, ordered, returned map[string]int) []schemaProduct {
	out := make([]schemaProduct, len(booked))
	for i, p := range booked {
		paid := ordered[p.ProductID] - p.Quantity
		free := returned[p.ProductID] - paid
		if free < 0 {
			free = 0
		}
		if free > p.Quantity {
			free = p.Quantity
		}
		// Refunds only grow: a total the club already has is never lowered.
		if free < p.RefundedQuantity {
			free = p.RefundedQuantity
		}
		out[i] = schemaProduct{ProductID: p.ProductID, Quantity: p.Quantity, RefundedQuantity: free}
	}
	return out
}

func sameRefunds(a, b []schemaProduct) bool {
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

func fullyRefunded(products []schemaProduct) []schemaProduct {
	out := make([]schemaProduct, len(products))
	for i, p := range products {
		out[i] = schemaProduct{ProductID: p.ProductID, Quantity: p.Quantity, RefundedQuantity: p.Quantity}
	}
	return out
}

func toSchemaProducts(products []ProductQuantity) []schemaProduct {
	out := make([]schemaProduct, len(products))
	for i, p := range products {
		out[i] = schemaProduct{ProductID: p.ProductID, Quantity: p.Quantity}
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

func trim(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		r = r[:max]
	}
	return string(r)
}
