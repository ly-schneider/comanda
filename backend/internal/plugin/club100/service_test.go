package club100

import (
	"context"
	"fmt"
	"testing"
	"time"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/club100booking"
	"backend/internal/generated/ent/order"
	"backend/internal/generated/ent/orderline"
	"backend/internal/plugin"
	"backend/internal/repository"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type stubPlugins struct {
	plugin.Service
	secrets map[string]string
}

func (s *stubPlugins) Secrets(context.Context, string) (map[string]string, error) {
	return s.secrets, nil
}

type fakeClub struct {
	redeemable    Redeemable
	redeemableErr error
	redeemErr     error
	refundsErr    error
	basket        []ProductQuantity
	redeemCalls   int
	refunds       [][]OrderRefund
}

func (f *fakeClub) Redeemable(_ context.Context, _ Credentials, _ string, basket []ProductQuantity) (Redeemable, error) {
	f.basket = basket
	return f.redeemable, f.redeemableErr
}

func (f *fakeClub) Redeem(_ context.Context, _ Credentials, orderID, _ string, _ []ProductQuantity) (Redemption, error) {
	f.redeemCalls++
	return Redemption{RedemptionID: "red_1", OrderID: orderID}, f.redeemErr
}

func (f *fakeClub) CouponChanged(context.Context, Credentials, CouponState) error {
	return nil
}

func (f *fakeClub) Refunds(_ context.Context, _ Credentials, orders []OrderRefund) ([]RefundResult, error) {
	f.refunds = append(f.refunds, orders)
	return nil, f.refundsErr
}

type fakeOrders struct {
	repository.OrderRepository
	orders map[string]*ent.Order
}

func (f *fakeOrders) LockByID(_ context.Context, id string) error {
	if f.orders[id] == nil {
		return repository.ErrNotFound
	}
	return nil
}

func (f *fakeOrders) GetByID(_ context.Context, id string) (*ent.Order, error) {
	if o := f.orders[id]; o != nil {
		return o, nil
	}
	return nil, repository.ErrNotFound
}

type fakeOrderLines struct {
	repository.OrderLineRepository
	lines []*ent.OrderLine
}

func (f *fakeOrderLines) GetByOrderID(context.Context, string) ([]*ent.OrderLine, error) {
	return f.lines, nil
}

type fakePayments struct {
	repository.OrderPaymentRepository
	payments []*ent.OrderPayment
}

func (f *fakePayments) GetByOrderID(context.Context, string) ([]*ent.OrderPayment, error) {
	return f.payments, nil
}

type fakeBookings struct {
	BookingRepository
	rows map[string]*ent.Club100Booking
	sent []string
	next map[string]time.Time
}

func (f *fakeBookings) byOrder(orderID string) *ent.Club100Booking {
	for _, b := range f.rows {
		if b.OrderID == orderID {
			return b
		}
	}
	return nil
}

func (f *fakeBookings) GetByID(_ context.Context, id string) (*ent.Club100Booking, error) {
	return f.rows[id], nil
}

func (f *fakeBookings) LockByOrderID(_ context.Context, orderID string) (*ent.Club100Booking, error) {
	return f.byOrder(orderID), nil
}

func (f *fakeBookings) Create(_ context.Context, b NewBooking) (*ent.Club100Booking, error) {
	row := &ent.Club100Booking{
		ID: "bk" + b.OrderID, OrderID: b.OrderID, MemberID: b.MemberID, MemberName: b.MemberName,
		RedemptionID: b.RedemptionID, Products: b.Products, State: b.State, RefundPending: b.RefundPending,
	}
	f.rows[row.ID] = row
	return row, nil
}

func (f *fakeBookings) SetState(_ context.Context, id string, state club100booking.State) error {
	f.rows[id].State = state
	return nil
}

func (f *fakeBookings) SetRefunds(_ context.Context, id string, products []schemaProduct, state club100booking.State) error {
	f.rows[id].Products = products
	f.rows[id].State = state
	f.rows[id].RefundPending = true
	return nil
}

func (f *fakeBookings) ListDueRefundsForTenant(context.Context, time.Time, int) ([]*ent.Club100Booking, error) {
	var out []*ent.Club100Booking
	for _, b := range f.rows {
		if b.RefundPending {
			out = append(out, b)
		}
	}
	return out, nil
}

func (f *fakeBookings) RefundSent(_ context.Context, ids []string) error {
	f.sent = append(f.sent, ids...)
	for _, id := range ids {
		f.rows[id].RefundPending = false
	}
	return nil
}

func (f *fakeBookings) RefundFailed(_ context.Context, ids []string, next time.Time) error {
	for _, id := range ids {
		f.next[id] = next
	}
	return nil
}

type harness struct {
	svc      Service
	club     *fakeClub
	bookings *fakeBookings
	orders   *fakeOrders
	lines    *fakeOrderLines
	payments *fakePayments
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		club:     &fakeClub{},
		bookings: &fakeBookings{rows: map[string]*ent.Club100Booking{}, next: map[string]time.Time{}},
		orders: &fakeOrders{orders: map[string]*ent.Order{
			"ord1": {ID: "ord1", Status: order.StatusPending, Origin: order.OriginPos},
		}},
		lines: &fakeOrderLines{lines: []*ent.OrderLine{
			line("l1", "burger", 2, orderline.LineTypeSimple),
			line("l2", "fries", 1, orderline.LineTypeSimple),
			line("l3", "cup", 1, orderline.LineTypeDeposit),
		}},
		payments: &fakePayments{},
	}
	plugins := &stubPlugins{secrets: map[string]string{"baseUrl": "https://club.example.ch", "apiKey": "k"}}
	h.svc = NewService(nil, plugins, h.bookings, h.club, h.orders, h.lines, h.payments, zap.NewNop())
	return h
}

func line(id, productID string, qty int, lineType orderline.LineType) *ent.OrderLine {
	return &ent.OrderLine{ID: id, ProductID: productID, Quantity: qty, LineType: lineType}
}

func burgers(n int) []ProductQuantity {
	return []ProductQuantity{{ProductID: "burger", Quantity: n}}
}

func TestCheckSendsEachProductOnce(t *testing.T) {
	h := newHarness(t)
	h.club.redeemable = Redeemable{Member: Member{DisplayName: "Anna Muster"}, Products: burgers(1)}

	res, err := h.svc.Check(context.Background(), "qr", []ProductQuantity{
		{ProductID: "burger", Quantity: 1}, {ProductID: "burger", Quantity: 1}, {ProductID: "fries", Quantity: 1},
	})
	require.NoError(t, err)
	require.Equal(t, "Anna Muster", res.Member.DisplayName)
	require.Equal(t, []ProductQuantity{{ProductID: "burger", Quantity: 2}, {ProductID: "fries", Quantity: 1}}, h.club.basket)
}

func TestCheckPassesTheClubsDeclineOn(t *testing.T) {
	h := newHarness(t)
	h.club.redeemableErr = &Decline{Code: DeclineMemberInactive}

	_, err := h.svc.Check(context.Background(), "qr", burgers(1))
	var decline *Decline
	require.ErrorAs(t, err, &decline)
	require.Equal(t, DeclineMemberInactive, decline.Code)
}

func TestBookRecordsTheBookingOnceForTheOrder(t *testing.T) {
	h := newHarness(t)

	b, err := h.svc.Book(context.Background(), "ord1", "qr", "Anna Muster", burgers(2))
	require.NoError(t, err)
	require.Equal(t, club100booking.StateBooked, b.State)
	require.Equal(t, "red_1", b.RedemptionID)

	again, err := h.svc.Book(context.Background(), "ord1", "qr", "Anna Muster", burgers(2))
	require.NoError(t, err)
	require.Equal(t, b.ID, again.ID)
	require.Equal(t, 1, h.club.redeemCalls, "a repeat at the till must not book twice")
}

func TestBookRefusesWhatTheOrderDoesNotHold(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(3))
	require.ErrorIs(t, err, ErrOrderNotBookable)

	h.orders.orders["ord1"].Status = order.StatusPaid
	_, err = h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.ErrorIs(t, err, ErrOrderNotBookable)
	require.Zero(t, h.club.redeemCalls)
}

func TestBookStoresNothingWhenTheClubDeclines(t *testing.T) {
	h := newHarness(t)
	h.club.redeemErr = &Decline{Code: DeclineNotRedeemable}

	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	var decline *Decline
	require.ErrorAs(t, err, &decline)
	require.Empty(t, h.bookings.rows)
}

func TestBookWithoutAnAnswerLetsTheMemberPayNormally(t *testing.T) {
	h := newHarness(t)
	h.club.redeemErr = ErrClubUnavailable

	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.ErrorIs(t, err, ErrClubUnavailable)
}

func TestPaymentNeedsABookedOrder(t *testing.T) {
	h := newHarness(t)
	require.ErrorIs(t, h.svc.ValidatePayment(context.Background(), "ord1"), ErrNoBooking)

	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.NoError(t, err)
	require.NoError(t, h.svc.ValidatePayment(context.Background(), "ord1"))
	require.NoError(t, h.svc.MarkPaid(context.Background(), "ord1"))
	require.Equal(t, club100booking.StatePaid, h.bookings.byOrder("ord1").State)
}

func TestRefundGivesBackFreeUnitsOnlyAfterThePaidOnes(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.NoError(t, err)
	require.NoError(t, h.svc.MarkPaid(context.Background(), "ord1"))
	o := h.orders.orders["ord1"]

	// One of two burgers back: that is the paid one.
	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), o, plugin.RefundedOrder{RefundedUnits: map[string]int{"l1": 1}}))
	require.Equal(t, 0, h.bookings.byOrder("ord1").Products[0].RefundedQuantity)
	require.False(t, h.bookings.byOrder("ord1").RefundPending)

	// Both back: the free one too.
	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), o, plugin.RefundedOrder{RefundedUnits: map[string]int{"l1": 2}}))
	b := h.bookings.byOrder("ord1")
	require.Equal(t, 1, b.Products[0].RefundedQuantity)
	require.True(t, b.RefundPending)
	require.Equal(t, club100booking.StatePaid, b.State)
}

func TestCancelledOrderReleasesTheWholeBooking(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(2))
	require.NoError(t, err)

	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), h.orders.orders["ord1"], plugin.RefundedOrder{Cancelled: true}))
	b := h.bookings.byOrder("ord1")
	require.Equal(t, club100booking.StateReleased, b.State)
	require.Equal(t, OrderRefund{OrderID: "ord1"}, refundOf(b), "a released booking gives back the whole order")
}

func TestAbandonedOrderReleasesItsBooking(t *testing.T) {
	h := newHarness(t)
	b, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.NoError(t, err)

	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StateBooked, h.bookings.rows[b.ID].State, "a pending order may still be paid")

	delete(h.orders.orders, "ord1")
	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StateReleased, h.bookings.rows[b.ID].State)
	require.True(t, h.bookings.rows[b.ID].RefundPending)
}

func TestPaidWithoutTheClubGivesTheCreditBack(t *testing.T) {
	h := newHarness(t)
	b, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.NoError(t, err)
	h.orders.orders["ord1"].Status = order.StatusPaid

	// The cashier dropped the discount and took cash for everything.
	h.payments.payments = []*ent.OrderPayment{{PluginKey: nil, Method: "cash"}}
	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StateReleased, h.bookings.rows[b.ID].State)
}

func TestPaidWithTheClubKeepsTheCreditUsed(t *testing.T) {
	h := newHarness(t)
	b, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.NoError(t, err)
	h.orders.orders["ord1"].Status = order.StatusPaid
	key := Key
	h.payments.payments = []*ent.OrderPayment{{PluginKey: &key}}

	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StatePaid, h.bookings.rows[b.ID].State)
}

func TestSendRefundsKeepsTryingUntilTheClubConfirms(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "qr", "", burgers(1))
	require.NoError(t, err)
	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), h.orders.orders["ord1"], plugin.RefundedOrder{Cancelled: true}))
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	h.club.refundsErr = ErrClubUnavailable
	require.NoError(t, h.svc.SendRefunds(context.Background(), now), "the pause must be committed")
	require.Equal(t, now.Add(time.Minute), h.bookings.next["bkord1"])
	require.True(t, h.bookings.rows["bkord1"].RefundPending)

	h.club.refundsErr = fmt.Errorf("%w: status 401", ErrClubRejected)
	require.NoError(t, h.svc.SendRefunds(context.Background(), now))
	require.Equal(t, now.Add(24*time.Hour), h.bookings.next["bkord1"], "a rejected request waits for a fixed setup")

	h.club.refundsErr = nil
	require.NoError(t, h.svc.SendRefunds(context.Background(), now))
	require.Equal(t, []string{"bkord1"}, h.bookings.sent)
	require.Equal(t, []OrderRefund{{OrderID: "ord1"}}, h.club.refunds[2])
}

func TestRefundBackoffGrowsAndStopsAtSixHours(t *testing.T) {
	require.Equal(t, time.Minute, refundBackoff(0))
	require.Equal(t, 4*time.Minute, refundBackoff(2))
	require.Equal(t, 6*time.Hour, refundBackoff(30))
}

func TestRefundedTotalsNeverShrink(t *testing.T) {
	booked := []schemaProduct{{ProductID: "burger", Quantity: 1, RefundedQuantity: 1}}
	next := refundedFreeUnits(booked, map[string]int{"burger": 2}, map[string]int{"burger": 0})
	require.Equal(t, 1, next[0].RefundedQuantity)
}
