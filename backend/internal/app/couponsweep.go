package app

import (
	"context"
	"sync"
	"time"

	"backend/internal/database"
	"backend/internal/repository"
	"backend/internal/service"

	"go.uber.org/fx"
	"go.uber.org/zap"
)

const (
	couponSweepInterval = 30 * time.Second
	couponSweepLimit    = 1000
)

// StartCouponSweeper follows every open or recently redeemed coupon: a paid
// order redeems it, an order given up opens it again, refunds of its free
// units count back, and an unused one expires. Each change is sent to the
// plugin that created the coupon until it confirms.
//
// It enumerates across tenants on the privileged client and handles each
// coupon in its own tenant tx, so one failure doesn't hold up the rest.
func StartCouponSweeper(
	lc fx.Lifecycle,
	priv *database.PrivilegedClient,
	appDB *database.AppClient,
	coupons service.CouponService,
	logger *zap.Logger,
) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup

	inTenant := func(ref service.TenantRef, fn func(context.Context) error) {
		if err := repository.RunInTenantTx(ctx, appDB.DB, ref.TenantID, fn); err != nil {
			logger.Warn("coupon sweep failed", zap.String("couponId", ref.ID), zap.String("tenantId", ref.TenantID), zap.Error(err))
		}
	}

	pass := func() {
		now := time.Now()
		active, err := coupons.ListActive(ctx, priv.Client, now, couponSweepLimit)
		if err != nil {
			logger.Warn("coupon sweep: list active failed", zap.Error(err))
		}
		for _, ref := range active {
			inTenant(ref, func(tctx context.Context) error { return coupons.Reconcile(tctx, ref.ID, now) })
		}
		due, err := coupons.ListDueNotifications(ctx, priv.Client, now, couponSweepLimit)
		if err != nil {
			logger.Warn("coupon sweep: list notifications failed", zap.Error(err))
			return
		}
		for _, ref := range due {
			inTenant(ref, func(tctx context.Context) error { return coupons.Notify(tctx, ref.ID, now) })
		}
	}

	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			wg.Add(1)
			go func() {
				defer wg.Done()
				ticker := time.NewTicker(couponSweepInterval)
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
