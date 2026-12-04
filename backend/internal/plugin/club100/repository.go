package club100

import (
	"context"
	"time"

	"backend/internal/generated/ent"
	"backend/internal/generated/ent/club100booking"
	"backend/internal/repository"

	"entgo.io/ent/dialect/sql"
)

type BookingRepository interface {
	// GetByID returns nil, nil when there is no such booking.
	GetByID(ctx context.Context, id string) (*ent.Club100Booking, error)
	// GetByOrderID returns nil, nil when the order has no booking.
	GetByOrderID(ctx context.Context, orderID string) (*ent.Club100Booking, error)
	// LockByOrderID takes the row lock for the request transaction.
	LockByOrderID(ctx context.Context, orderID string) (*ent.Club100Booking, error)
	Create(ctx context.Context, b NewBooking) (*ent.Club100Booking, error)
	SetState(ctx context.Context, id string, state club100booking.State) error
	SetRefunds(ctx context.Context, id string, products []schemaProduct, state club100booking.State) error
	RefundSent(ctx context.Context, ids []string) error
	RefundFailed(ctx context.Context, ids []string, next time.Time) error

	// The background job enumerates across tenants on the privileged client.
	ListStaleBooked(ctx context.Context, privileged *ent.Client, cutoff time.Time, limit int) ([]TenantRow, error)
	ListDueRefunds(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRow, error)
	ListDueRefundsForTenant(ctx context.Context, now time.Time, limit int) ([]*ent.Club100Booking, error)
}

type NewBooking struct {
	OrderID      string
	MemberID     string
	MemberName   string
	RedemptionID string
	Products     []schemaProduct
	State        club100booking.State
	// RefundPending sends the whole order back right away: the club may have
	// saved a booking it never confirmed.
	RefundPending bool
}

type TenantRow struct {
	ID       string
	TenantID string
}

type bookingRepo struct {
	client *ent.Client
}

func NewBookingRepository(client *ent.Client) BookingRepository {
	return &bookingRepo{client: client}
}

func (r *bookingRepo) ec(ctx context.Context) *ent.Client {
	return repository.ClientFromContext(ctx, r.client)
}

func (r *bookingRepo) GetByID(ctx context.Context, id string) (*ent.Club100Booking, error) {
	b, err := r.ec(ctx).Club100Booking.Get(ctx, id)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return b, nil
}

func (r *bookingRepo) GetByOrderID(ctx context.Context, orderID string) (*ent.Club100Booking, error) {
	b, err := r.ec(ctx).Club100Booking.Query().Where(club100booking.OrderIDEQ(orderID)).Only(ctx)
	if ent.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return b, nil
}

func (r *bookingRepo) LockByOrderID(ctx context.Context, orderID string) (*ent.Club100Booking, error) {
	ids, err := r.lockIDs(ctx, nil, club100booking.OrderIDEQ(orderID))
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return r.GetByID(ctx, ids[0])
}

// lockIDs takes FOR UPDATE row locks in the request tx and returns the ids.
func (r *bookingRepo) lockIDs(ctx context.Context, opts []sql.LockOption, where ...predicateBooking) ([]string, error) {
	var rows []struct {
		ID string `json:"id"`
	}
	err := r.ec(ctx).Club100Booking.Query().
		Where(where...).
		Modify(func(s *sql.Selector) {
			s.Select(s.C(club100booking.FieldID)).ForUpdate(opts...)
		}).
		Scan(ctx, &rows)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	return ids, nil
}

func (r *bookingRepo) Create(ctx context.Context, b NewBooking) (*ent.Club100Booking, error) {
	q := r.ec(ctx).Club100Booking.Create().
		SetOrderID(b.OrderID).
		SetMemberID(b.MemberID).
		SetMemberName(b.MemberName).
		SetRedemptionID(b.RedemptionID).
		SetProducts(b.Products).
		SetState(b.State).
		SetRefundPending(b.RefundPending)
	row, err := q.Save(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return row, nil
}

func (r *bookingRepo) SetState(ctx context.Context, id string, state club100booking.State) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.UpdateOneID(id).SetState(state).Exec(ctx))
}

func (r *bookingRepo) SetRefunds(ctx context.Context, id string, products []schemaProduct, state club100booking.State) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.UpdateOneID(id).
		SetProducts(products).
		SetState(state).
		SetRefundPending(true).
		SetRefundAttempts(0).
		ClearRefundNextAt().
		Exec(ctx))
}

func (r *bookingRepo) RefundSent(ctx context.Context, ids []string) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.Update().
		Where(club100booking.IDIn(ids...)).
		SetRefundPending(false).
		SetRefundAttempts(0).
		ClearRefundNextAt().
		Exec(ctx))
}

func (r *bookingRepo) RefundFailed(ctx context.Context, ids []string, next time.Time) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.Update().
		Where(club100booking.IDIn(ids...)).
		AddRefundAttempts(1).
		SetRefundNextAt(next).
		Exec(ctx))
}

func (r *bookingRepo) ListStaleBooked(ctx context.Context, privileged *ent.Client, cutoff time.Time, limit int) ([]TenantRow, error) {
	return scanTenantRows(ctx, privileged.Club100Booking.Query().
		Where(club100booking.StateEQ(club100booking.StateBooked), club100booking.CreatedAtLT(cutoff)).
		Limit(limit))
}

func (r *bookingRepo) ListDueRefunds(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRow, error) {
	return scanTenantRows(ctx, privileged.Club100Booking.Query().
		Where(dueRefund(now)...).
		Limit(limit))
}

func (r *bookingRepo) ListDueRefundsForTenant(ctx context.Context, now time.Time, limit int) ([]*ent.Club100Booking, error) {
	// Another pod sending the same refunds skips the rows locked here.
	ids, err := r.lockIDs(ctx, []sql.LockOption{sql.WithLockAction(sql.SkipLocked)}, dueRefund(now)...)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	if len(ids) > limit {
		ids = ids[:limit]
	}
	rows, err := r.ec(ctx).Club100Booking.Query().
		Where(club100booking.IDIn(ids...)).
		Order(ent.Asc(club100booking.FieldUpdatedAt)).
		All(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return rows, nil
}

func dueRefund(now time.Time) []predicateBooking {
	return []predicateBooking{
		club100booking.RefundPendingEQ(true),
		club100booking.Or(club100booking.RefundNextAtIsNil(), club100booking.RefundNextAtLTE(now)),
	}
}

func scanTenantRows(ctx context.Context, q *ent.Club100BookingQuery) ([]TenantRow, error) {
	var rows []struct {
		ID       string `json:"id"`
		TenantID string `json:"tenant_id"`
	}
	err := q.Modify(func(s *sql.Selector) {
		s.Select(s.C(club100booking.FieldID), s.C(club100booking.FieldTenantID))
	}).Scan(ctx, &rows)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	out := make([]TenantRow, len(rows))
	for i, row := range rows {
		out[i] = TenantRow{ID: row.ID, TenantID: row.TenantID}
	}
	return out, nil
}
