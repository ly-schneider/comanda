package club100

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func clubServer(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, body map[string]any)) (Club, Credentials) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer secret", r.Header.Get("Authorization"))
		require.NotEmpty(t, r.Header.Get("X-Request-Id"))
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		handle(w, r, body)
	}))
	t.Cleanup(srv.Close)
	// httptest listens on 127.0.0.1, which only a development backend may call.
	return &httpClub{client: &http.Client{}, logger: zap.NewNop(), allowLoopback: true}, Credentials{BaseURL: srv.URL + "/club/", APIKey: "secret"}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func TestClubRedeemableUsesTheSpecPathAndFields(t *testing.T) {
	club, cfg := clubServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/club/comanda/redeemable", r.URL.Path)
		require.Equal(t, "qr-text", body["member_id"])
		reply(w, http.StatusOK, map[string]any{
			"member":              map[string]any{"id": "qr-text", "display_name": "Anna Muster"},
			"redeemable_products": []map[string]any{{"product_id": "burger", "quantity": 1}},
		})
	})
	res, err := club.Redeemable(context.Background(), cfg, "qr-text", burgers(2))
	require.NoError(t, err)
	require.Equal(t, "Anna Muster", res.Member.DisplayName)
	require.Equal(t, burgers(1), res.Products)
}

func TestClubDeclineKeepsItsCode(t *testing.T) {
	club, cfg := clubServer(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		reply(w, http.StatusUnprocessableEntity, map[string]any{"code": "not_redeemable", "message": "no credit"})
	})
	_, err := club.Redeemable(context.Background(), cfg, "qr", burgers(1))
	var decline *Decline
	require.ErrorAs(t, err, &decline)
	require.Equal(t, DeclineNotRedeemable, decline.Code)
}

func TestClubRedeemTriesOnceMoreAfterAServerError(t *testing.T) {
	calls := 0
	club, cfg := clubServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		calls++
		require.Equal(t, "/club/comanda/redeem", r.URL.Path)
		require.Equal(t, "ord1", body["order_id"])
		if calls == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		reply(w, http.StatusOK, map[string]any{"redemption_id": "red_9", "order_id": "ord1"})
	})
	res, err := club.Redeem(context.Background(), cfg, "ord1", "qr", "", burgers(1))
	require.NoError(t, err)
	require.Equal(t, "red_9", res.RedemptionID)
	require.Equal(t, 2, calls)
}

func TestClubRedeemNamesTheCouponOfAShopOrder(t *testing.T) {
	club, cfg := clubServer(t, func(w http.ResponseWriter, _ *http.Request, body map[string]any) {
		require.Equal(t, "hold-1", body["coupon_reference"])
		require.Equal(t, "member-1", body["member_id"])
		reply(w, http.StatusCreated, map[string]any{"redemption_id": "red_1", "order_id": "ord1"})
	})
	_, err := club.Redeem(context.Background(), cfg, "ord1", "member-1", "hold-1", burgers(1))
	require.NoError(t, err)
}

func TestClubRejectionIsNotRetried(t *testing.T) {
	calls := 0
	club, cfg := clubServer(t, func(w http.ResponseWriter, _ *http.Request, _ map[string]any) {
		calls++
		reply(w, http.StatusUnauthorized, map[string]any{"code": "unauthorized", "message": "wrong key"})
	})
	_, err := club.Redeem(context.Background(), cfg, "ord1", "qr", "", burgers(1))
	require.ErrorIs(t, err, ErrClubRejected)
	require.Equal(t, 1, calls)
}

func TestClubRefundsSendsWholeOrdersWithoutProducts(t *testing.T) {
	club, cfg := clubServer(t, func(w http.ResponseWriter, r *http.Request, body map[string]any) {
		require.Equal(t, http.MethodPut, r.Method)
		require.Equal(t, "/club/comanda/refunds", r.URL.Path)
		orders := body["orders"].([]any)
		require.Equal(t, map[string]any{"order_id": "ord1"}, orders[0])
		require.Equal(t, map[string]any{
			"order_id": "ord2",
			"products": []any{map[string]any{"product_id": "burger", "refunded_quantity": float64(1)}},
		}, orders[1])
		reply(w, http.StatusOK, map[string]any{"results": []map[string]any{{"order_id": "ord1", "status": "reversed"}}})
	})
	_, err := club.Refunds(context.Background(), cfg, []OrderRefund{
		{OrderID: "ord1"},
		{OrderID: "ord2", Products: []RefundedProduct{{ProductID: "burger", RefundedQuantity: 1}}},
	})
	require.NoError(t, err)
}

func TestClubNeedsHTTPSAwayFromLocalhost(t *testing.T) {
	_, err := endpointURL("http://club.example.ch", "redeem", false)
	require.Error(t, err)
	u, err := endpointURL("https://club.example.ch/apps/100er-club/", "redeem", false)
	require.NoError(t, err)
	require.Equal(t, "https://club.example.ch/apps/100er-club/comanda/redeem", u)
}

func TestClubCallsLocalhostOnlyInDevelopment(t *testing.T) {
	_, err := endpointURL("http://localhost:8090", "redeem", false)
	require.Error(t, err)
	u, err := endpointURL("http://localhost:8090", "redeem", true)
	require.NoError(t, err)
	require.Equal(t, "http://localhost:8090/comanda/redeem", u)
}
