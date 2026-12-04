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

	"go.uber.org/zap"
)

// CreateCoupon is called by a plugin's system with the key Comanda created for
// it; the key names the plugin that becomes the coupon's source.
func (h *Handlers) CreateCoupon(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	key := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	source, err := h.plugins.CouponSource(ctx, key)
	if err != nil {
		h.logger.Error("coupon key check failed", zap.Error(err))
		writeError(w, http.StatusInternalServerError, "internal_error", "Could not check the key")
		return
	}
	if source == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Invalid API key.")
		return
	}

	var body generated.CouponCreate
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "Invalid request body")
		return
	}
	in := service.CouponCreateInput{Source: source, Reference: body.Reference, Label: body.Label}
	for _, it := range body.Items {
		in.Items = append(in.Items, service.CouponItemInput{ProductID: it.ProductId, Quantity: it.Quantity})
	}
	if body.ExpiresInMinutes != nil {
		in.Lifetime = time.Duration(*body.ExpiresInMinutes) * time.Minute
	}

	c, created, err := h.coupons.Create(ctx, in)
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
		writeError(w, http.StatusConflict, "reference_conflict", "Reference "+body.Reference+" was used for a different coupon.")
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
	response.WriteJSON(w, status, generated.Coupon{
		Id:        c.ID,
		Reference: c.Reference,
		Status:    generated.CouponStatus(c.Status),
		Label:     c.Label,
		Items:     toAPICouponItems(c),
		ExpiresAt: c.ExpiresAt,
		Url:       couponURL(r, c.Code),
	})
}

func (h *Handlers) GetCouponByCode(w http.ResponseWriter, r *http.Request, code string) {
	ctx := r.Context()
	c, err := h.coupons.GetByCode(ctx, code)
	if errors.Is(err, service.ErrCouponNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "Coupon not found")
		return
	}
	if err != nil {
		writeEntError(w, err)
		return
	}
	ids := make([]string, len(c.Items))
	for i, it := range c.Items {
		ids[i] = it.ProductID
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
	items := make([]generated.CouponPublicItem, 0, len(c.Items))
	for _, it := range c.Items {
		p, ok := byID[it.ProductID]
		if !ok {
			continue
		}
		items = append(items, generated.CouponPublicItem{ProductId: p.ID, Name: p.Name, Image: p.Image, Quantity: it.Quantity})
	}
	response.WriteJSON(w, http.StatusOK, generated.CouponPublic{
		Status:    generated.CouponStatus(c.Status),
		Label:     c.Label,
		ExpiresAt: c.ExpiresAt,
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
	for _, c := range rows {
		items = append(items, toAPICouponAdmin(c))
	}
	response.WriteJSON(w, http.StatusOK, generated.CouponAdminList{Items: items})
}

func (h *Handlers) CancelCoupon(w http.ResponseWriter, r *http.Request, couponId string) {
	c, err := h.coupons.Cancel(r.Context(), couponId)
	switch {
	case errors.Is(err, service.ErrCouponNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Coupon not found")
	case errors.Is(err, service.ErrCouponNotOpen):
		writeError(w, http.StatusConflict, "coupon_not_open", "Only an open coupon can be cancelled")
	case errors.Is(err, service.ErrCouponInUse):
		writeError(w, http.StatusConflict, "coupon_in_use", "An order is paying with this coupon")
	case err != nil:
		writeEntError(w, err)
	default:
		response.WriteJSON(w, http.StatusOK, toAPICouponAdmin(c))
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

func toAPICouponItems(c *ent.Coupon) []generated.CouponItem {
	out := make([]generated.CouponItem, 0, len(c.Items))
	for _, it := range c.Items {
		out = append(out, generated.CouponItem{ProductId: it.ProductID, Quantity: it.Quantity})
	}
	return out
}

func toAPICouponAdmin(c *ent.Coupon) generated.CouponAdmin {
	return generated.CouponAdmin{
		Id:        c.ID,
		Source:    c.Source,
		Reference: c.Reference,
		Status:    generated.CouponStatus(c.Status),
		Label:     c.Label,
		Items:     toAPICouponItems(c),
		OrderId:   c.OrderID,
		ExpiresAt: c.ExpiresAt,
		CreatedAt: c.CreatedAt,
	}
}
