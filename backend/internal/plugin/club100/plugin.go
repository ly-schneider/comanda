package club100

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"backend/internal/auth"
	"backend/internal/database"
	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"
	"backend/internal/plugin"
	"backend/internal/repository"

	"github.com/go-chi/chi/v5"
	"go.uber.org/fx"
	"go.uber.org/zap"
)

type Plugin struct {
	rt *runtime
}

// runtime is filled by Module's fx.Invoke at startup and read at request time,
// so the same registry instance can implement the hooks without its deps.
type runtime struct {
	svc    Service
	logger *zap.Logger
}

func New() *Plugin {
	return &Plugin{rt: &runtime{}}
}

func (p *Plugin) Key() string  { return Key }
func (p *Plugin) Name() string { return "100 Club" }

func (p *Plugin) Module() fx.Option {
	return fx.Options(
		fx.Provide(
			NewClub,
			NewBookingRepository,
			NewService,
		),
		fx.Invoke(func(s Service, logger *zap.Logger) {
			p.rt.svc = s
			p.rt.logger = logger
		}),
		fx.Invoke(startBackground),
	)
}

func (p *Plugin) Routes(wrapper *generated.ServerInterfaceWrapper, mw plugin.Middlewares) func(chi.Router) {
	w := *wrapper
	w.Handler = &handlers{rt: p.rt}
	return func(r chi.Router) {
		r.Group(func(gr chi.Router) {
			gr.Use(mw.RequireEnabled)
			gr.Use(mw.RequireDevice(auth.DeviceTypePOS))
			gr.Post("/redeemable", w.Club100CheckRedeemable)
			gr.Post("/orders/{orderId}/booking", w.Club100BookOrder)
		})
	}
}

// The payment carries the plugin only after the order was booked with the club.
func (p *Plugin) ValidatePayment(ctx context.Context, order *ent.Order, _ json.RawMessage) error {
	return p.rt.svc.ValidatePayment(ctx, order.ID)
}

func (p *Plugin) OnPaymentRecorded(ctx context.Context, order *ent.Order, _ string, _ json.RawMessage) error {
	return p.rt.svc.MarkPaid(ctx, order.ID)
}

func (p *Plugin) OnOrderRefunded(ctx context.Context, order *ent.Order, in plugin.RefundedOrder) error {
	return p.rt.svc.OnOrderRefunded(ctx, order, in)
}

// IssuesCoupons lets the club's system create shop coupons with the key whose
// hash is the secret "couponKeyHash".
func (p *Plugin) IssuesCoupons() {}

func (p *Plugin) OnCouponChanged(ctx context.Context, c *ent.Coupon) error {
	return p.rt.svc.CouponChanged(ctx, c)
}

const (
	backgroundInterval = 30 * time.Second
	// A booked order still unpaid after this long is checked: gone or cancelled
	// means the member never paid, and the club gets its credit back.
	abandonAfter = 10 * time.Minute
	batchLimit   = 500
)

// startBackground returns credit for abandoned bookings and sends pending
// refunds to the club until it confirms them. It enumerates across tenants on
// the privileged client and does each tenant's work in its own tenant tx.
func startBackground(lc fx.Lifecycle, priv *database.PrivilegedClient, appDB *database.AppClient, bookings BookingRepository, svc Service, logger *zap.Logger) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup

	pass := func() {
		now := time.Now()
		stale, err := bookings.ListStaleBooked(ctx, priv.Client, now.Add(-abandonAfter), batchLimit)
		if err != nil {
			logger.Warn("club100: list stale bookings failed", zap.Error(err))
		}
		for _, b := range stale {
			if err := repository.RunInTenantTx(ctx, appDB.DB, b.TenantID, func(tctx context.Context) error {
				return svc.ReleaseIfAbandoned(tctx, b.ID)
			}); err != nil {
				logger.Warn("club100: release abandoned booking failed", zap.String("bookingId", b.ID), zap.Error(err))
			}
		}

		due, err := bookings.ListDueRefunds(ctx, priv.Client, now, batchLimit)
		if err != nil {
			logger.Warn("club100: list due refunds failed", zap.Error(err))
			return
		}
		tenants := map[string]bool{}
		for _, b := range due {
			if tenants[b.TenantID] {
				continue
			}
			tenants[b.TenantID] = true
			if err := repository.RunInTenantTx(ctx, appDB.DB, b.TenantID, func(tctx context.Context) error {
				return svc.SendRefunds(tctx, now)
			}); err != nil {
				logger.Warn("club100: send refunds failed", zap.String("tenantId", b.TenantID), zap.Error(err))
			}
		}
	}

	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ticker := time.NewTicker(backgroundInterval)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						pass()
					}
				}
			}()
			return nil
		},
		OnStop: func(context.Context) error {
			cancel()
			wg.Wait()
			return nil
		},
	})
}
