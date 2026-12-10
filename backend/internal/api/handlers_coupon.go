package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"
	"backend/internal/middleware"
	"backend/internal/response"
	"backend/internal/service"
)

// CreateCoupon is called by an outside system with an integration key that may
// create coupons; the key's plugin becomes the coupon's issuer.
func (h *Handlers) CreateCoupon(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	presented := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	key, err := h.integrationKeys.Check(ctx, presented, service.IntegrationScopeCouponsCreate)
	if errors.Is(err, service.ErrIntegrationKeyInvalid) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid API key.")
		return
	}
	if err != nil {
		writeEntError(w, err)
		return
	}

	var body generated.CouponCreate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid request body")
		return
	}
	lifetime := service.CouponDefaultLifetime
	if body.ExpiresInMinutes != nil {
		lifetime = time.Duration(*body.ExpiresInMinutes) * time.Minute
	}
	if lifetime < service.CouponMinLifetime || lifetime > service.CouponMaxLifetime {
		writeError(w, http.StatusBadRequest, "invalid_request", "expiresInMinutes must be between 5 and 1440.")
		return
	}
	reference := strings.TrimSpace(body.Reference)
	memberID := strings.TrimSpace(body.MemberId)
	if reference == "" || len(reference) > 100 || memberID == "" || len(memberID) > 64 {
		writeError(w, http.StatusBadRequest, "invalid_request", "reference (1–100) and memberId (1–64) are required.")
		return
	}
	expiresAt := time.Now().Add(lifetime)
	maxUses := 1
	in := service.CouponInput{
		Label:     strings.TrimSpace(body.Label),
		Percent:   100,
		MaxUses:   &maxUses,
		ExpiresAt: &expiresAt,
		Issuer:    key.Plugin,
		Reference: &reference,
		MemberID:  &memberID,
		WithCode:  true,
	}
	for _, it := range body.Items {
		in.Products = append(in.Products, service.CouponProductInput{ProductID: it.ProductId, Units: it.Quantity})
	}

	v, created, err := h.coupons.Create(ctx, in)
	var unavailable *service.CouponProductUnavailableError
	switch {
	case errors.As(err, &unavailable):
		response.WriteJSON(w, http.StatusConflict, generated.Error{
			Code:    "product_unavailable",
			Message: "Product " + unavailable.ProductID + " is not available.",
			Details: &map[string]interface{}{"productId": unavailable.ProductID},
		})
		return
	case errors.Is(err, service.ErrCouponReferenceConflict):
		writeError(w, http.StatusConflict, "reference_conflict", "Reference "+reference+" was used for a different coupon.")
		return
	case errors.Is(err, service.ErrCouponInvalid):
		writeError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	case err != nil:
		writeEntError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	c := v.Coupon
	out := generated.Coupon{
		Id:        c.ID,
		Reference: reference,
		Status:    generated.CouponStatus(v.Status),
		Label:     c.Label,
		Items:     toAPICouponItems(v.Products),
		Url:       couponURL(r, deref(c.Code)),
	}
	if c.ExpiresAt != nil {
		out.ExpiresAt = *c.ExpiresAt
	}
	response.WriteJSON(w, status, out)
}

func (h *Handlers) GetCouponByCode(w http.ResponseWriter, r *http.Request, code string) {
	ctx := r.Context()
	v, err := h.coupons.GetByCode(ctx, code)
	if errors.Is(err, service.ErrCouponNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "Coupon not found")
		return
	}
	if err != nil {
		writeEntError(w, err)
		return
	}
	ids := make([]string, len(v.Products))
	for i, p := range v.Products {
		ids[i] = p.ProductID
	}
	products, err := h.products.GetByIDs(ctx, ids)
	if err != nil {
		writeEntError(w, err)
		return
	}
	byID := make(map[string]*ent.Product, len(products))
	for _, p := range products {
		byID[p.ID] = p
	}
	items := make([]generated.CouponPublicItem, 0, len(v.Products))
	for _, cp := range v.Products {
		p, ok := byID[cp.ProductID]
		if !ok {
			continue
		}
		items = append(items, generated.CouponPublicItem{ProductId: p.ID, Name: p.Name, Image: p.Image, Quantity: cp.Units})
	}
	response.WriteJSON(w, http.StatusOK, generated.CouponPublic{
		Status:    generated.CouponStatus(v.Status),
		Label:     v.Coupon.Label,
		Percent:   v.Coupon.Percent,
		ExpiresAt: v.Coupon.ExpiresAt,
		Items:     items,
	})
}

func (h *Handlers) ListCoupons(w http.ResponseWriter, r *http.Request) {
	rows, err := h.coupons.List(r.Context(), 200)
	if err != nil {
		writeEntError(w, err)
		return
	}
	items := make([]generated.CouponAdmin, 0, len(rows))
	for _, v := range rows {
		items = append(items, toAPICouponAdmin(v))
	}
	response.WriteJSON(w, http.StatusOK, generated.CouponAdminList{Items: items})
}

func (h *Handlers) CancelCoupon(w http.ResponseWriter, r *http.Request, couponId string) {
	v, err := h.coupons.Cancel(r.Context(), couponId)
	switch {
	case errors.Is(err, service.ErrCouponNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Coupon not found")
	case errors.Is(err, service.ErrCouponInUse):
		writeError(w, http.StatusConflict, "coupon_in_use", "An order is paying with this coupon")
	case err != nil:
		writeEntError(w, err)
	default:
		response.WriteJSON(w, http.StatusOK, toAPICouponAdmin(v))
	}
}

// couponURL is the shop page that opens the coupon, on the host the caller used.
func couponURL(r *http.Request, code string) string {
	host := r.Header.Get(middleware.ForwardedHostHeader)
	if host == "" {
		host = r.Host
	}
	if i := strings.IndexByte(host, ','); i >= 0 {
		host = strings.TrimSpace(host[:i])
	}
	scheme := "https"
	if strings.HasPrefix(host, "localhost") || strings.HasPrefix(host, "127.0.0.1") {
		scheme = "http"
	}
	return scheme + "://" + host + "/coupon/" + code
}

func toAPICouponItems(products []*ent.CouponProduct) []generated.CouponItem {
	out := make([]generated.CouponItem, 0, len(products))
	for _, p := range products {
		out = append(out, generated.CouponItem{ProductId: p.ProductID, Quantity: p.Units})
	}
	return out
}

func toAPICouponAdmin(v *service.CouponView) generated.CouponAdmin {
	c := v.Coupon
	return generated.CouponAdmin{
		Id:        c.ID,
		Issuer:    c.Issuer,
		Reference: c.Reference,
		Status:    generated.CouponStatus(v.Status),
		Label:     c.Label,
		Percent:   c.Percent,
		Items:     toAPICouponItems(v.Products),
		Uses:      v.Uses,
		MaxUses:   c.MaxUses,
		ExpiresAt: c.ExpiresAt,
		CreatedAt: c.CreatedAt,
	}
}
