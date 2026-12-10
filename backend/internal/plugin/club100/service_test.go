package club100

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/club100booking"
	"backend/internal/generated/ent/order"
	"backend/internal/generated/ent/orderline"
	"backend/internal/plugin"
	"backend/internal/repository"
	coresvc "backend/internal/service"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type stubPlugins struct {
	plugin.Service
	baseURL string
}

func (s *stubPlugins) Config(context.Context, string) (json.RawMessage, error) {
	return json.Marshal(map[string]string{"baseUrl": s.baseURL})
}

func (s *stubPlugins) Secrets(context.Context, string) (map[string]string, error) {
	return map[string]string{"apiKey": "secret"}, nil
}

type fakeClub struct {
	redeemableErr error
	redeemErr     error
	refundsErr    error
	free          []ProductQuantity
	basket        []ProductQuantity
	redeemed      []ProductQuantity
	reference     string
	memberID      string
	refunds       [][]OrderRefund
}

func (f *fakeClub) Redeemable(_ context.Context, _ Credentials, _ string, basket []ProductQuantity) (Redeemable, error) {
	f.basket = basket
	return Redeemable{Member: Member{DisplayName: "Anna Muster"}, Products: f.free}, f.redeemableErr
}

func (f *fakeClub) Redeem(_ context.Context, _ Credentials, orderID, memberID, reference string, products []ProductQuantity) (Redemption, error) {
	f.redeemed, f.reference, f.memberID = products, reference, memberID
	return Redemption{RedemptionID: "red_1", OrderID: orderID}, f.redeemErr
}

func (f *fakeClub) Refunds(_ context.Context, _ Credentials, orders []OrderRefund) ([]RefundResult, error) {
	f.refunds = append(f.refunds, orders)
	return nil, f.refundsErr
}

type fakeOrders struct {
	repository.OrderRepository
	orders map[string]*ent.Order
}

func (f *fakeOrders) GetByID(_ context.Context, id string) (*ent.Order, error) {
	if o, ok := f.orders[id]; ok {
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

type fakeRefunds struct {
	repository.RefundRepository
	returned map[string]int
}

func (f *fakeRefunds) SumSucceededLineQtyByOrder(context.Context, string) (map[string]int, error) {
	return f.returned, nil
}

type fakeCoupons struct {
	coresvc.CouponService
	created   []coresvc.CouponInput
	used      []string
	removed   []string
	cancelled []string
	useErr    error
}

func (f *fakeCoupons) Create(_ context.Context, in coresvc.CouponInput) (*coresvc.CouponView, bool, error) {
	f.created = append(f.created, in)
	return &coresvc.CouponView{Coupon: &ent.Coupon{ID: "cpn1", Label: in.Label}}, true, nil
}

func (f *fakeCoupons) Use(_ context.Context, couponID, orderID string) (*coresvc.AppliedCoupon, error) {
	f.used = append(f.used, couponID+"@"+orderID)
	return &coresvc.AppliedCoupon{CouponID: couponID, DiscountCents: 1200, TotalCents: 500}, f.useErr
}

func (f *fakeCoupons) Preview(context.Context, string, int, map[string]int) (int64, int64, error) {
	return 1200, 500, nil
}

func (f *fakeCoupons) RemoveFromOrder(_ context.Context, couponID, orderID string) (*ent.Order, error) {
	f.removed = append(f.removed, couponID+"@"+orderID)
	return &ent.Order{ID: orderID, TotalCents: 1700}, nil
}

func (f *fakeCoupons) Cancel(_ context.Context, id string) (*coresvc.CouponView, error) {
	f.cancelled = append(f.cancelled, id)
	return &coresvc.CouponView{Coupon: &ent.Coupon{ID: id}}, nil
}

type fakeBookings struct {
	BookingRepository
	rows map[string]*ent.Club100Booking
	sent []string
	next *time.Time
	seq  int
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

func (f *fakeBookings) GetByOrderID(_ context.Context, orderID string) (*ent.Club100Booking, error) {
	return f.byOrder(orderID), nil
}

func (f *fakeBookings) LockByOrderID(_ context.Context, orderID string) (*ent.Club100Booking, error) {
	return f.byOrder(orderID), nil
}

func (f *fakeBookings) Create(_ context.Context, orderID string, state club100booking.State) (*ent.Club100Booking, error) {
	f.seq++
	b := &ent.Club100Booking{ID: "bk" + string(rune('0'+f.seq)), OrderID: orderID, State: state, RefundPending: state == club100booking.StateReleased}
	f.rows[b.ID] = b
	return b, nil
}

func (f *fakeBookings) MarkBooked(_ context.Context, id, redemptionID, couponID string) error {
	b := f.rows[id]
	b.State, b.RedemptionID, b.CouponID = club100booking.StateBooked, redemptionID, &couponID
	return nil
}

func (f *fakeBookings) SetState(_ context.Context, id string, state club100booking.State) error {
	f.rows[id].State = state
	return nil
}

func (f *fakeBookings) Release(_ context.Context, id string) error {
	f.rows[id].State, f.rows[id].RefundPending = club100booking.StateReleased, true
	return nil
}

func (f *fakeBookings) RefundChanged(_ context.Context, id string) error {
	f.rows[id].RefundPending = true
	return nil
}

func (f *fakeBookings) Delete(_ context.Context, id string) error {
	delete(f.rows, id)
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

func (f *fakeBookings) RefundSent(_ context.Context, sent []*ent.Club100Booking) error {
	for _, b := range sent {
		b.RefundPending = false
		f.sent = append(f.sent, b.ID)
	}
	return nil
}

func (f *fakeBookings) RefundFailed(_ context.Context, _ []string, next time.Time) error {
	f.next = &next
	return nil
}

type harness struct {
	svc      *service
	club     *fakeClub
	orders   *fakeOrders
	lines    *fakeOrderLines
	refunds  *fakeRefunds
	coupons  *fakeCoupons
	bookings *fakeBookings
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		club:     &fakeClub{free: burgers(1)},
		orders:   &fakeOrders{orders: map[string]*ent.Order{"ord1": {ID: "ord1", Status: order.StatusPending, Origin: order.OriginPos, TotalCents: 1700}}},
		lines:    &fakeOrderLines{lines: []*ent.OrderLine{line("l1", "burger", 2, orderline.LineTypeSimple), line("l2", "fries", 1, orderline.LineTypeSimple)}},
		refunds:  &fakeRefunds{returned: map[string]int{}},
		coupons:  &fakeCoupons{},
		bookings: &fakeBookings{rows: map[string]*ent.Club100Booking{}},
	}
	h.svc = &service{
		plugins: &stubPlugins{baseURL: "https://club.example.ch"}, coupons: h.coupons, bookings: h.bookings, club: h.club,
		orders: h.orders, orderLines: h.lines, refunds: h.refunds, logger: zap.NewNop(),
	}
	h.svc.ownTx = func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
	return h
}

func line(id, productID string, qty int, lineType orderline.LineType) *ent.OrderLine {
	return &ent.OrderLine{ID: id, ProductID: productID, Title: productID, Quantity: qty, LineType: lineType, UnitPriceCents: 1200}
}

func burgers(n int) []ProductQuantity {
	return []ProductQuantity{{ProductID: "burger", Quantity: n}}
}

func TestCheckSendsTheOrdersProductsOnceWithoutDepositsAndComponents(t *testing.T) {
	h := newHarness(t)
	parent := "l1"
	h.lines.lines = append(h.lines.lines,
		line("l3", "burger", 1, orderline.LineTypeSimple),
		&ent.OrderLine{ID: "d1", ProductID: "cup", Quantity: 2, LineType: orderline.LineTypeDeposit, ParentLineID: &parent},
	)
	res, err := h.svc.Check(context.Background(), "ord1", "qr")
	require.NoError(t, err)
	require.Equal(t, []ProductQuantity{{ProductID: "burger", Name: "burger", Quantity: 3}, {ProductID: "fries", Name: "fries", Quantity: 1}}, h.club.basket)
	require.Equal(t, int64(1200), res.DiscountCents)
	require.Equal(t, int64(500), res.TotalCents)
}

func TestCheckRefusesAnOrderThatIsNotAPendingPOSOrder(t *testing.T) {
	h := newHarness(t)
	h.orders.orders["ord1"].Origin = order.OriginShop
	_, err := h.svc.Check(context.Background(), "ord1", "qr")
	require.ErrorIs(t, err, ErrOrderNotBookable)
}

func TestBookCreatesACouponAndAppliesItThenMarksTheBookingBooked(t *testing.T) {
	h := newHarness(t)
	res, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	require.NoError(t, err)
	require.Equal(t, int64(500), res.TotalCents)
	require.Equal(t, "100er Club", res.Label)

	require.Len(t, h.coupons.created, 1)
	in := h.coupons.created[0]
	require.Equal(t, Key, *in.Issuer)
	require.Equal(t, "member-1", *in.MemberID)
	require.Equal(t, 100, in.Percent)
	require.Equal(t, []string{"cpn1@ord1"}, h.coupons.used)

	b := h.bookings.byOrder("ord1")
	require.Equal(t, club100booking.StateBooked, b.State)
	require.Equal(t, "red_1", b.RedemptionID)
	require.Equal(t, "cpn1", *b.CouponID)
	require.Empty(t, h.club.reference, "a POS booking names no coupon")
}

func TestBookingTheSameOrderAgainReturnsTheBooking(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	require.NoError(t, err)
	_, err = h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	require.NoError(t, err)
	require.Len(t, h.coupons.created, 1)
}

func TestBookRefusesWhatTheOrderDoesNotHold(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(3))
	require.ErrorIs(t, err, ErrOrderNotBookable)
	require.Empty(t, h.bookings.rows)
}

func TestBookRemovesTheIntentWhenTheClubDeclines(t *testing.T) {
	h := newHarness(t)
	h.club.redeemErr = &Decline{Code: DeclineNotRedeemable}
	_, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	var decline *Decline
	require.ErrorAs(t, err, &decline)
	require.Empty(t, h.bookings.rows, "a decline stores nothing")
	require.Empty(t, h.coupons.created)
}

func TestBookWithoutAnAnswerReleasesWhatTheClubMayHaveSaved(t *testing.T) {
	h := newHarness(t)
	h.club.redeemErr = ErrClubUnavailable
	_, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	require.ErrorIs(t, err, ErrClubUnavailable)
	b := h.bookings.byOrder("ord1")
	require.Equal(t, club100booking.StateReleased, b.State)
	require.True(t, b.RefundPending)
}

func TestRemoveBookingTakesTheDiscountOffAndGivesTheCreditBack(t *testing.T) {
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	require.NoError(t, err)
	o, err := h.svc.RemoveBooking(context.Background(), "ord1")
	require.NoError(t, err)
	require.Equal(t, int64(1700), o.TotalCents)
	require.Equal(t, []string{"cpn1@ord1"}, h.coupons.removed)
	require.Equal(t, []string{"cpn1"}, h.coupons.cancelled)
	require.Equal(t, club100booking.StateReleased, h.bookings.byOrder("ord1").State)
}

func TestShopCouponOrderNamesTheCouponAndItsMember(t *testing.T) {
	h := newHarness(t)
	member, ref := "member-1", "hold-1"
	c := &ent.Coupon{ID: "cpn9", MemberID: &member, Reference: &ref}
	err := h.svc.BookCouponOrder(context.Background(), c, &ent.Order{ID: "shop1"}, map[string]int{"burger": 1})
	require.NoError(t, err)
	require.Equal(t, "hold-1", h.club.reference)
	require.Equal(t, "member-1", h.club.memberID)
	b := h.bookings.byOrder("shop1")
	require.Equal(t, club100booking.StateBooked, b.State)
	require.Equal(t, "cpn9", *b.CouponID)
}

func TestShopCouponOrderTurnsTheClubsAnswerIntoARefusal(t *testing.T) {
	member := "member-1"
	c := &ent.Coupon{ID: "cpn9", MemberID: &member}
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{&Decline{Code: DeclineMemberInactive}, http.StatusConflict, DeclineMemberInactive},
		{ErrClubUnavailable, http.StatusServiceUnavailable, "club_unavailable"},
	} {
		h := newHarness(t)
		h.club.redeemErr = tc.err
		err := h.svc.BookCouponOrder(context.Background(), c, &ent.Order{ID: "shop1"}, map[string]int{"burger": 1})
		var refusal *plugin.RefusalError
		require.ErrorAs(t, err, &refusal)
		require.Equal(t, tc.status, refusal.Status)
		require.Equal(t, tc.code, refusal.Code)
	}
}

func bookedOrder(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	_, err := h.svc.Book(context.Background(), "ord1", "member-1", burgers(1))
	require.NoError(t, err)
	coupon := "cpn1"
	h.lines.lines[0].CouponID = &coupon
	h.lines.lines[0].DiscountedUnits = 1
	h.lines.lines[0].DiscountCents = 1200
	return h
}

func TestRefundGivesBackFreeUnitsOnlyAfterThePaidOnes(t *testing.T) {
	h := bookedOrder(t)
	o := &ent.Order{ID: "ord1", Edges: ent.OrderEdges{Lines: h.lines.lines}}
	b := h.bookings.byOrder("ord1")

	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), o, plugin.RefundedOrder{RefundedUnits: map[string]int{"l1": 1}}))
	require.False(t, b.RefundPending, "the paid burger came back first")

	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), o, plugin.RefundedOrder{RefundedUnits: map[string]int{"l1": 2}}))
	require.True(t, b.RefundPending)

	h.refunds.returned = map[string]int{"l1": 2}
	require.NoError(t, h.svc.SendRefunds(context.Background(), time.Now()))
	require.Equal(t, []OrderRefund{{OrderID: "ord1", Products: []RefundedProduct{{ProductID: "burger", RefundedQuantity: 1}}}}, h.club.refunds[0])
	require.False(t, b.RefundPending)
}

func TestCancelledOrderReleasesTheWholeBooking(t *testing.T) {
	h := bookedOrder(t)
	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), &ent.Order{ID: "ord1"}, plugin.RefundedOrder{Cancelled: true}))
	require.NoError(t, h.svc.SendRefunds(context.Background(), time.Now()))
	require.Equal(t, []OrderRefund{{OrderID: "ord1"}}, h.club.refunds[0])
}

func TestAbandonedBookingsSettleByTheirOrder(t *testing.T) {
	h := bookedOrder(t)
	b := h.bookings.byOrder("ord1")

	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StateBooked, b.State, "a pending order may still be paid")

	h.orders.orders["ord1"].Status = order.StatusPaid
	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StatePaid, b.State)

	h2 := bookedOrder(t)
	delete(h2.orders.orders, "ord1")
	b2 := h2.bookings.byOrder("ord1")
	require.NoError(t, h2.svc.ReleaseIfAbandoned(context.Background(), b2.ID))
	require.Equal(t, club100booking.StateReleased, b2.State)
}

func TestAnIntentThatNeverFinishedIsReleased(t *testing.T) {
	h := newHarness(t)
	b, err := h.bookings.Create(context.Background(), "ord1", club100booking.StateBooking)
	require.NoError(t, err)
	require.NoError(t, h.svc.ReleaseIfAbandoned(context.Background(), b.ID))
	require.Equal(t, club100booking.StateReleased, b.State)
	require.True(t, b.RefundPending)
}

func TestSendRefundsKeepsTryingUntilTheClubConfirms(t *testing.T) {
	h := bookedOrder(t)
	require.NoError(t, h.svc.OnOrderRefunded(context.Background(), &ent.Order{ID: "ord1"}, plugin.RefundedOrder{Cancelled: true}))
	h.club.refundsErr = ErrClubUnavailable
	now := time.Now()
	require.NoError(t, h.svc.SendRefunds(context.Background(), now))
	require.NotNil(t, h.bookings.next)
	require.Equal(t, now.Add(time.Minute), *h.bookings.next)
	require.True(t, h.bookings.byOrder("ord1").RefundPending)
}

func TestRefundBackoffGrowsAndStopsAtSixHours(t *testing.T) {
	require.Equal(t, time.Minute, refundBackoff(0))
	require.Equal(t, 4*time.Minute, refundBackoff(2))
	require.Equal(t, 6*time.Hour, refundBackoff(20))
}

func TestConnectionTestTellsWhatWentWrong(t *testing.T) {
	for _, tc := range []struct {
		err    error
		result string
	}{
		{&Decline{Code: DeclineMemberNotFound}, "ok"},
		{&rejectedError{Status: http.StatusUnauthorized}, "wrong_key"},
		{ErrClubUnavailable, "unreachable"},
	} {
		h := newHarness(t)
		h.club.redeemableErr = tc.err
		require.Equal(t, tc.result, h.svc.TestConnection(context.Background()).Result)
	}
	h := newHarness(t)
	h.svc.plugins = &stubPlugins{}
	require.Equal(t, "not_configured", h.svc.TestConnection(context.Background()).Result)
}
