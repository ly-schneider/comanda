package club100

import (
	"encoding/json"
	"errors"
	"net/http"

	"backend/internal/generated/api/generated"
	"backend/internal/repository"
	"backend/internal/response"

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
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.MemberId == "" || len(body.Products) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_body", "memberId and products are required")
		return
	}
	res, err := h.rt.svc.Check(r.Context(), body.MemberId, fromAPIProducts(body.Products))
	if err != nil {
		h.clubError(w, "check", err)
		return
	}
	response.WriteJSON(w, http.StatusOK, generated.Club100Redeemable{
		MemberId:    body.MemberId,
		DisplayName: res.Member.DisplayName,
		Products:    toAPIProducts(res.Products),
	})
}

func (h *handlers) Club100BookOrder(w http.ResponseWriter, r *http.Request, orderId string) {
	var body generated.Club100BookingRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.MemberId == "" || len(body.Products) == 0 {
		writeError(w, http.StatusBadRequest, "invalid_body", "memberId and products are required")
		return
	}
	name := ""
	if body.MemberName != nil {
		name = *body.MemberName
	}
	b, err := h.rt.svc.Book(r.Context(), orderId, body.MemberId, name, fromAPIProducts(body.Products))
	switch {
	case errors.Is(err, ErrOrderNotBookable):
		writeError(w, http.StatusUnprocessableEntity, "order_not_bookable", err.Error())
		return
	case errors.Is(err, repository.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "Order not found")
		return
	case err != nil:
		h.clubError(w, "book", err)
		return
	}
	products := make([]generated.Club100ProductQuantity, 0, len(b.Products))
	for _, p := range b.Products {
		products = append(products, generated.Club100ProductQuantity{ProductId: p.ProductID, Quantity: p.Quantity})
	}
	response.WriteJSON(w, http.StatusCreated, generated.Club100Booking{OrderId: b.OrderID, MemberName: b.MemberName, Products: products})
}

// clubError turns the club's answer into ours: a decline keeps its code for
// the till, anything else means the member pays normally.
func (h *handlers) clubError(w http.ResponseWriter, call string, err error) {
	var decline *Decline
	if errors.As(err, &decline) {
		writeError(w, http.StatusConflict, decline.Code, "The club declined")
		return
	}
	if !errors.Is(err, ErrClubUnavailable) {
		h.rt.logger.Error("club100 "+call+" failed", zap.Error(err))
	}
	writeError(w, http.StatusServiceUnavailable, "club_unavailable", "The club's system is not reachable")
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
