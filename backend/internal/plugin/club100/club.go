package club100

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"backend/internal/config"
	"backend/internal/id"

	"go.uber.org/zap"
)

// The club's system decides who is a member, how much credit is left and which
// products count. Comanda asks it at every scan and books with it before any
// money is taken. Contract: "100er Club API for Comanda".

var (
	// ErrClubUnavailable means no decision: the club did not answer, answered
	// with a 5xx or something unreadable, or is not configured. The member
	// pays normally.
	ErrClubUnavailable = errors.New("club100: club system unavailable")
	// ErrClubRejected means the club's system refuses the request itself (400
	// or 401). Sending it again will not help.
	ErrClubRejected = errors.New("club100: club system rejected the request")
)

// rejectedError is a 400 or 401 from the club: sending it again won't help.
type rejectedError struct {
	Status int
}

func (e *rejectedError) Error() string {
	return fmt.Sprintf("%v: status %d", ErrClubRejected, e.Status)
}
func (e *rejectedError) Is(target error) bool { return target == ErrClubRejected }

// Decline is a "no" from the club: the member is unknown or not valid right
// now, or nothing in the basket can be redeemed.
type Decline struct {
	Code    string
	Message string
}

func (d *Decline) Error() string { return "club100: declined: " + d.Code }

const (
	DeclineMemberNotFound = "member_not_found"
	DeclineMemberInactive = "member_inactive"
	DeclineNotRedeemable  = "not_redeemable"
)

// The cashier waits for a check and a booking; after this the member pays normally.
const (
	tillTimeout       = 5 * time.Second
	backgroundTimeout = 15 * time.Second
	maxBodyBytes      = 1 << 20
	// The club accepts up to this many orders per refunds request.
	maxRefundOrders = 100
)

type Credentials struct {
	BaseURL string
	APIKey  string
}

func (c Credentials) configured() bool { return c.BaseURL != "" && c.APIKey != "" }

type Member struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type ProductQuantity struct {
	ProductID string `json:"product_id"`
	Name      string `json:"name,omitempty"`
	Quantity  int    `json:"quantity"`
}

type Redeemable struct {
	Member   Member            `json:"member"`
	Products []ProductQuantity `json:"redeemable_products"`
}

type Redemption struct {
	RedemptionID string `json:"redemption_id"`
	OrderID      string `json:"order_id"`
}

type RefundedProduct struct {
	ProductID        string `json:"product_id"`
	RefundedQuantity int    `json:"refunded_quantity"`
}

type OrderRefund struct {
	OrderID string `json:"order_id"`
	// Nil gives back the whole order.
	Products []RefundedProduct `json:"products,omitempty"`
}

type RefundResult struct {
	OrderID string `json:"order_id"`
	Status  string `json:"status"`
}

type Club interface {
	Redeemable(ctx context.Context, cfg Credentials, memberID string, basket []ProductQuantity) (Redeemable, error)
	// Redeem books the products for an order. couponReference names the
	// club's coupon for a shop order, and is empty at the POS.
	Redeem(ctx context.Context, cfg Credentials, orderID, memberID, couponReference string, products []ProductQuantity) (Redemption, error)
	Refunds(ctx context.Context, cfg Credentials, orders []OrderRefund) ([]RefundResult, error)
}

type httpClub struct {
	client *http.Client
	logger *zap.Logger
	// allowLoopback lets a developer point the plugin at a club running on
	// localhost; elsewhere it would let the backend call its own pod.
	allowLoopback bool
}

func NewClub(logger *zap.Logger, cfg config.Config) Club {
	return &httpClub{client: &http.Client{}, logger: logger, allowLoopback: cfg.App.AppEnv == "dev"}
}

func (c *httpClub) Redeemable(ctx context.Context, cfg Credentials, memberID string, basket []ProductQuantity) (Redeemable, error) {
	var out Redeemable
	err := c.call(ctx, cfg, http.MethodPost, "redeemable", map[string]any{"member_id": memberID, "products": basket}, tillTimeout, &out)
	return out, err
}

// Redeem asks once more right away when the first try gets no answer or a 5xx:
// the order id makes the booking idempotent on the club's side. Both tries
// share one budget, so the member never waits longer than tillTimeout.
func (c *httpClub) Redeem(ctx context.Context, cfg Credentials, orderID, memberID, couponReference string, products []ProductQuantity) (Redemption, error) {
	body := map[string]any{"order_id": orderID, "member_id": memberID, "products": products}
	if couponReference != "" {
		body["coupon_reference"] = couponReference
	}
	ctx, cancel := context.WithTimeout(ctx, tillTimeout)
	defer cancel()
	var out Redemption
	err := c.call(ctx, cfg, http.MethodPost, "redeem", body, tillTimeout, &out)
	if errors.Is(err, ErrClubUnavailable) && cfg.configured() && ctx.Err() == nil {
		err = c.call(ctx, cfg, http.MethodPost, "redeem", body, tillTimeout, &out)
	}
	return out, err
}

func (c *httpClub) Refunds(ctx context.Context, cfg Credentials, orders []OrderRefund) ([]RefundResult, error) {
	var out struct {
		Results []RefundResult `json:"results"`
	}
	err := c.call(ctx, cfg, http.MethodPut, "refunds", map[string]any{"orders": orders}, backgroundTimeout, &out)
	return out.Results, err
}

func (c *httpClub) call(ctx context.Context, cfg Credentials, method, path string, payload any, timeout time.Duration, out any) error {
	if !cfg.configured() {
		return fmt.Errorf("%w: not configured", ErrClubUnavailable)
	}
	endpoint, err := endpointURL(cfg.BaseURL, path, c.allowLoopback)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrClubUnavailable, err)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("%w: encode request: %v", ErrClubUnavailable, err)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrClubUnavailable, err)
	}
	requestID := id.New()
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Request-Id", requestID)

	resp, err := c.client.Do(req)
	if err != nil {
		c.logger.Warn("club100 request failed", zap.String("call", path), zap.String("requestId", requestID), zap.Error(err))
		return fmt.Errorf("%w: %v", ErrClubUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return fmt.Errorf("%w: read response: %v", ErrClubUnavailable, err)
	}

	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated:
		if err := json.Unmarshal(raw, out); err != nil {
			c.logger.Warn("club100 sent an unreadable answer", zap.String("call", path), zap.String("requestId", requestID), zap.Error(err))
			return fmt.Errorf("%w: decode response: %v", ErrClubUnavailable, err)
		}
		return nil
	case http.StatusNotFound, http.StatusUnprocessableEntity:
		var e struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Code == DeclineMemberNotFound || e.Code == DeclineMemberInactive || e.Code == DeclineNotRedeemable {
			return &Decline{Code: e.Code, Message: e.Message}
		}
		c.logger.Warn("club100 declined with an unknown code", zap.String("call", path), zap.String("requestId", requestID), zap.Int("status", resp.StatusCode))
		return fmt.Errorf("%w: status %d", ErrClubUnavailable, resp.StatusCode)
	case http.StatusBadRequest, http.StatusUnauthorized:
		c.logger.Error("club100 rejected the request", zap.String("call", path), zap.String("requestId", requestID), zap.Int("status", resp.StatusCode))
		return &rejectedError{Status: resp.StatusCode}
	default:
		c.logger.Warn("club100 returned an error", zap.String("call", path), zap.String("requestId", requestID), zap.Int("status", resp.StatusCode))
		return fmt.Errorf("%w: status %d", ErrClubUnavailable, resp.StatusCode)
	}
}

// endpointURL joins the configured base with a path. Only https is allowed (a
// member's QR code travels in the body), except on localhost in development.
func endpointURL(base, path string, allowLoopback bool) (string, error) {
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return "", fmt.Errorf("invalid base url")
	}
	if u.Host == "" {
		return "", fmt.Errorf("base url without a host")
	}
	switch {
	case isLoopback(u.Hostname()) && !allowLoopback:
		return "", fmt.Errorf("base url must not point at localhost")
	case u.Scheme != "https" && !isLoopback(u.Hostname()):
		return "", fmt.Errorf("base url must be https")
	}
	u.Path = u.Path + "/comanda/" + path
	return u.String(), nil
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}
