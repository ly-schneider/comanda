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
	// Create writes a booking; released bookings are sent back right away.
	Create(ctx context.Context, orderID string, state club100booking.State) (*ent.Club100Booking, error)
	MarkBooked(ctx context.Context, id, redemptionID, couponID string) error
	SetState(ctx context.Context, id string, state club100booking.State) error
	// Release gives the whole order back to the club, unless it already is.
	Release(ctx context.Context, id string) error
	// RefundChanged queues the current refund totals for the club.
	RefundChanged(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
	// RefundSent clears what was sent, unless the booking changed since it was read.
	RefundSent(ctx context.Context, sent []*ent.Club100Booking) error
	RefundFailed(ctx context.Context, ids []string, next time.Time) error

	// The background job enumerates across tenants on the privileged client.
	ListStale(ctx context.Context, privileged *ent.Client, cutoff time.Time, limit int) ([]TenantRow, error)
	ListDueRefunds(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRow, error)
	ListDueRefundsForTenant(ctx context.Context, now time.Time, limit int) ([]*ent.Club100Booking, error)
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
	var rows []struct {
		ID string `json:"id"`
	}
	err := r.ec(ctx).Club100Booking.Query().
		Where(club100booking.OrderIDEQ(orderID)).
		Modify(func(s *sql.Selector) {
			s.Select(s.C(club100booking.FieldID)).ForUpdate()
		}).
		Scan(ctx, &rows)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return r.GetByID(ctx, rows[0].ID)
}

func (r *bookingRepo) Create(ctx context.Context, orderID string, state club100booking.State) (*ent.Club100Booking, error) {
	row, err := r.ec(ctx).Club100Booking.Create().
		SetOrderID(orderID).
		SetState(state).
		SetRefundPending(state == club100booking.StateReleased).
		Save(ctx)
	if err != nil {
		return nil, repository.TranslateError(err)
	}
	return row, nil
}

func (r *bookingRepo) MarkBooked(ctx context.Context, id, redemptionID, couponID string) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.UpdateOneID(id).
		SetState(club100booking.StateBooked).
		SetRedemptionID(redemptionID).
		SetCouponID(couponID).
		Exec(ctx))
}

func (r *bookingRepo) SetState(ctx context.Context, id string, state club100booking.State) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.UpdateOneID(id).SetState(state).Exec(ctx))
}

func (r *bookingRepo) Release(ctx context.Context, id string) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.Update().
		Where(club100booking.IDEQ(id), club100booking.StateNEQ(club100booking.StateReleased)).
		SetState(club100booking.StateReleased).
		SetRefundPending(true).
		SetRefundAttempts(0).
		ClearRefundNextAt().
		Exec(ctx))
}

func (r *bookingRepo) RefundChanged(ctx context.Context, id string) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.UpdateOneID(id).
		SetRefundPending(true).
		SetRefundAttempts(0).
		ClearRefundNextAt().
		Exec(ctx))
}

func (r *bookingRepo) Delete(ctx context.Context, id string) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.DeleteOneID(id).Exec(ctx))
}

func (r *bookingRepo) RefundSent(ctx context.Context, sent []*ent.Club100Booking) error {
	for _, b := range sent {
		if err := r.ec(ctx).Club100Booking.Update().
			Where(club100booking.IDEQ(b.ID), club100booking.UpdatedAtEQ(b.UpdatedAt)).
			SetRefundPending(false).
			SetRefundAttempts(0).
			ClearRefundNextAt().
			Exec(ctx); err != nil {
			return repository.TranslateError(err)
		}
	}
	return nil
}

func (r *bookingRepo) RefundFailed(ctx context.Context, ids []string, next time.Time) error {
	return repository.TranslateError(r.ec(ctx).Club100Booking.Update().
		Where(club100booking.IDIn(ids...)).
		AddRefundAttempts(1).
		SetRefundNextAt(next).
		Exec(ctx))
}

func (r *bookingRepo) ListStale(ctx context.Context, privileged *ent.Client, cutoff time.Time, limit int) ([]TenantRow, error) {
	return scanTenantRows(ctx, privileged.Club100Booking.Query().
		Where(
			club100booking.StateIn(club100booking.StateBooking, club100booking.StateBooked),
			club100booking.CreatedAtLT(cutoff),
		).
		Limit(limit))
}

func (r *bookingRepo) ListDueRefunds(ctx context.Context, privileged *ent.Client, now time.Time, limit int) ([]TenantRow, error) {
	return scanTenantRows(ctx, privileged.Club100Booking.Query().
		Where(dueRefund(now)...).
		Limit(limit))
}

func (r *bookingRepo) ListDueRefundsForTenant(ctx context.Context, now time.Time, limit int) ([]*ent.Club100Booking, error) {
	rows, err := r.ec(ctx).Club100Booking.Query().
		Where(dueRefund(now)...).
		Order(ent.Asc(club100booking.FieldUpdatedAt)).
		Limit(limit).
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
