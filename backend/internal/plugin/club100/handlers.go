package club100

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"backend/internal/generated/api/generated"
	"backend/internal/repository"
	"backend/internal/response"
	coresvc "backend/internal/service"

	"go.uber.org/zap"
)

// embeds generated.Unimplemented to satisfy the full ServerInterface; only the
// club100 operationIds are real.
type handlers struct {
	generated.Unimplemented
	rt *runtime
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	response.WriteJSON(w, status, generated.Error{Code: code, Message: message})
}

func (h *handlers) Club100CheckRedeemable(w http.ResponseWriter, r *http.Request) {
	var body generated.Club100RedeemableRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.MemberId) == "" || body.OrderId == "" {
		writeError(w, http.StatusBadRequest, "invalid_body", "memberId and orderId are required")
		return
	}
	res, err := h.rt.svc.Check(r.Context(), body.OrderId, strings.TrimSpace(body.MemberId))
	if err != nil {
		h.writeErr(w, "check", err)
		return
	}
	response.WriteJSON(w, http.StatusOK, generated.Club100Redeemable{
		MemberId:      strings.TrimSpace(body.MemberId),
		DisplayName:   res.Redeemable.Member.DisplayName,
		Products:      toAPIProducts(res.Redeemable.Products),
		DiscountCents: int(res.DiscountCents),
		TotalCents:    int(res.TotalCents),
	})
}

func (h *handlers) Club100BookOrder(w http.ResponseWriter, r *http.Request, orderId string) {
	var body generated.Club100BookingRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.MemberId) == "" || len(body.Products) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_body", "memberId and products are required")
		return
	}
	res, err := h.rt.svc.Book(r.Context(), orderId, strings.TrimSpace(body.MemberId), fromAPIProducts(body.Products))
	if err != nil {
		h.writeErr(w, "book", err)
		return
	}
	response.WriteJSON(w, http.StatusCreated, generated.Club100Booking{
		OrderId:       res.OrderID,
		Label:         res.Label,
		DiscountCents: int(res.DiscountCents),
		TotalCents:    int(res.TotalCents),
	})
}

func (h *handlers) Club100RemoveBooking(w http.ResponseWriter, r *http.Request, orderId string) {
	o, err := h.rt.svc.RemoveBooking(r.Context(), orderId)
	switch {
	case errors.Is(err, ErrNoBooking):
		writeError(w, http.StatusNotFound, "not_found", "The order has no 100er Club booking")
	case err != nil:
		h.writeErr(w, "remove", err)
	default:
		response.WriteJSON(w, http.StatusOK, generated.Club100BookingRemoved{OrderId: o.ID, TotalCents: int(o.TotalCents)})
	}
}

// writeErr turns the club's answer into ours: a decline keeps its code for the
// POS, an order that can't take the booking is a 422, and anything else means
// the member pays normally.
func (h *handlers) writeErr(w http.ResponseWriter, call string, err error) {
	var decline *Decline
	switch {
	case errors.As(err, &decline):
		writeError(w, http.StatusConflict, decline.Code, "The club declined")
	case errors.Is(err, ErrOrderNotBookable),
		errors.Is(err, coresvc.ErrCouponOrderNotPending),
		errors.Is(err, coresvc.ErrCouponNotApplicable):
		writeError(w, http.StatusUnprocessableEntity, "order_not_bookable", err.Error())
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Order not found")
	default:
		if !errors.Is(err, ErrClubUnavailable) {
			h.rt.logger.Error("club100 "+call+" failed", zap.Error(err))
		}
		writeError(w, http.StatusServiceUnavailable, "club_unavailable", "The club's system is not reachable")
	}
}

func fromAPIProducts(in []generated.Club100ProductQuantity) []ProductQuantity {
	out := make([]ProductQuantity, 0, len(in))
	for _, p := range in {
		name := ""
		if p.Name != nil {
			name = *p.Name
		}
		out = append(out, ProductQuantity{ProductID: p.ProductId, Name: name, Quantity: p.Quantity})
	}
	return out
}

func toAPIProducts(in []ProductQuantity) []generated.Club100ProductQuantity {
	out := make([]generated.Club100ProductQuantity, 0, len(in))
	for _, p := range in {
		out = append(out, generated.Club100ProductQuantity{ProductId: p.ProductID, Quantity: p.Quantity})
	}
	return out
}
