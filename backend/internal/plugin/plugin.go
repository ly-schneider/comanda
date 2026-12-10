package plugin

import (
	"context"
	"encoding/json"
	"net/http"

	"backend/internal/auth"
	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"

	"github.com/go-chi/chi/v5"
	"go.uber.org/fx"
)

type Plugin interface {
	Key() string
	Name() string
	Module() fx.Option
	Routes(wrapper *generated.ServerInterfaceWrapper, mw Middlewares) func(chi.Router)
}

type Middlewares struct {
	RequireEnabled    func(http.Handler) http.Handler
	RequireDevice     func(auth.DeviceType) func(http.Handler) http.Handler
	RequireAuth       func() func(http.Handler) http.Handler
	OptionalAuth      func() func(http.Handler) http.Handler
	RequireTenantRole func(auth.TenantTier) func(http.Handler) http.Handler
	CSRF              func(http.Handler) http.Handler
}

type PaymentHook interface {
	ValidatePayment(ctx context.Context, order *ent.Order, data json.RawMessage) error
	OnPaymentRecorded(ctx context.Context, order *ent.Order, method string, data json.RawMessage) error
}

// RefundHook lets a plugin give back what an order consumed when that order is
// refunded or cancelled. It runs for every plugin key the order was paid with,
// after the refund rows are written and before the refund is marked succeeded.
type RefundHook interface {
	OnOrderRefunded(ctx context.Context, order *ent.Order, in RefundedOrder) error
}

// RefundedOrder describes an order as the refund being committed leaves it.
type RefundedOrder struct {
	// Cancelled is set when the whole order was cancelled.
	Cancelled bool
	// RefundedUnits counts the units refunded so far per order line id,
	// including the refund being committed. Empty for an arbitrary refund,
	// which names no lines.
	RefundedUnits map[string]int
}

// CouponBooker is a plugin whose outside system issues coupons and has to
// agree each time an order uses one: a shop order placed with the coupon's link.
// units are the units per product the coupon will discount on the order. An
// error refuses the order; a *RefusalError carries what to tell the guest.
type CouponBooker interface {
	BookCouponOrder(ctx context.Context, c *ent.Coupon, order *ent.Order, units map[string]int) error
}

// RefusalError is a plugin's reason not to let something go ahead, answered
// to the caller as Status with Code.
type RefusalError struct {
	Status  int
	Code    string
	Message string
}

func (e *RefusalError) Error() string { return "plugin: refused: " + e.Code }

// ConnectionTester calls the plugin's outside system once with the stored
// settings, for the platform admin. It changes nothing there.
type ConnectionTester interface {
	TestConnection(ctx context.Context) ConnectionTestResult
}

type ConnectionTestResult struct {
	// Result is ok, wrong_key, unreachable, unexpected or not_configured.
	Result  string
	Message string
}

type Starter interface {
	Start(ctx context.Context) error
}
