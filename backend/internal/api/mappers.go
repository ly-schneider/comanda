package api

import (
	"encoding/json"
	"time"

	"backend/internal/generated/api/generated"
	"backend/internal/generated/ent"
	"backend/internal/plugin"

	openapi_types "github.com/oapi-codegen/runtime/types"
)

// ---------------------------------------------------------------------------
// Generic helpers
// ---------------------------------------------------------------------------

// ptr returns a pointer to the given value.
func ptr[T any](v T) *T { return &v }

// derefStr safely dereferences a *string, returning "" if nil.
func derefStr(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// ---------------------------------------------------------------------------
// Category
// ---------------------------------------------------------------------------

func toAPICategory(e *ent.Category) generated.Category {
	return generated.Category{
		Id:        e.ID,
		Name:      e.Name,
		IsActive:  e.IsActive,
		Position:  e.Position,
		ParentId:  e.ParentID,
		CreatedAt: ptr(e.CreatedAt),
		UpdatedAt: ptr(e.UpdatedAt),
	}
}

func toAPICategories(rows []*ent.Category) []generated.Category {
	out := make([]generated.Category, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPICategory(r))
	}
	return out
}

func toAPICategorySummary(e *ent.Category) generated.CategorySummary {
	return generated.CategorySummary{
		Id:       ptr(e.ID),
		Name:     ptr(e.Name),
		Position: ptr(e.Position),
		ParentId: e.ParentID,
	}
}

// ---------------------------------------------------------------------------
// Product
// ---------------------------------------------------------------------------

func toAPIProduct(e *ent.Product) generated.Product {
	p := generated.Product{
		Id:           e.ID,
		CategoryId:   e.CategoryID,
		Type:         generated.ProductType(e.Type),
		Name:         e.Name,
		Image:        e.Image,
		Description:  e.Description,
		PriceCents:   e.PriceCents,
		DepositCents: e.DepositCents,
		JetonId:      (*string)(e.JetonID),
		IsActive:     e.IsActive,
		VariantLabel: e.VariantLabel,
		CreatedAt:    ptr(e.CreatedAt),
		UpdatedAt:    ptr(e.UpdatedAt),
	}

	// Map Category edge if loaded.
	if e.Edges.Category != nil {
		cs := toAPICategorySummary(e.Edges.Category)
		p.Category = &cs
	}

	// Map Jeton edge if loaded.
	if e.Edges.Jeton != nil {
		js := toAPIJetonSummary(e.Edges.Jeton)
		p.Jeton = &js
	}

	// Map BundleSlots edge if loaded.
	if slots, err := e.Edges.BundleSlotsOrErr(); err == nil && len(slots) > 0 {
		summaries := make([]generated.BundleSlotSummary, 0, len(slots))
		for _, s := range slots {
			summaries = append(summaries, toAPIBundleSlotSummary(s))
		}
		p.BundleSlots = &summaries
	}

	// Map Variants edge if loaded.
	if variants, err := e.Edges.VariantsOrErr(); err == nil && len(variants) > 0 {
		apiVariants := make([]generated.ProductVariant, 0, len(variants))
		for _, v := range variants {
			apiVariants = append(apiVariants, generated.ProductVariant{
				Id:                   v.ID,
				Value:                v.Value,
				PriceAdjustmentCents: v.PriceAdjustmentCents,
				IsActive:             v.IsActive,
				Sequence:             v.Sequence,
			})
		}
		p.Variants = &apiVariants
	}

	return p
}

func toAPIProducts(rows []*ent.Product) []generated.Product {
	out := make([]generated.Product, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIProduct(r))
	}
	return out
}

// ---------------------------------------------------------------------------
// Jeton
// ---------------------------------------------------------------------------

func toAPIJeton(e *ent.Jeton) generated.Jeton {
	return generated.Jeton{
		Id:        e.ID,
		Name:      e.Name,
		Color:     e.Color,
		CreatedAt: ptr(e.CreatedAt),
		UpdatedAt: ptr(e.UpdatedAt),
	}
}

func toAPIJetons(rows []*ent.Jeton) []generated.Jeton {
	out := make([]generated.Jeton, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIJeton(r))
	}
	return out
}

func toAPIJetonSummary(e *ent.Jeton) generated.JetonSummary {
	return generated.JetonSummary{
		Id:    ptr(e.ID),
		Name:  ptr(e.Name),
		Color: ptr(e.Color),
	}
}

// ---------------------------------------------------------------------------
// Order
// ---------------------------------------------------------------------------

func toAPIOrder(e *ent.Order) generated.Order {
	o := generated.Order{
		Id:                   e.ID,
		CustomerId:           e.CustomerID,
		TotalCents:           e.TotalCents,
		Status:               generated.OrderStatus(e.Status),
		Origin:               generated.OrderOrigin(e.Origin),
		CreatedAt:            e.CreatedAt,
		UpdatedAt:            ptr(e.UpdatedAt),
		PaymentAttemptId:     e.PaymentAttemptID,
		PayrexxGatewayId:     e.PayrexxGatewayID,
		PayrexxTransactionId: e.PayrexxTransactionID,
		QrPayload:            e.QrPayload,
	}

	var discount int64
	for _, l := range e.Edges.Lines {
		discount += l.DiscountCents
	}
	if discount > 0 {
		o.DiscountCents = &discount
	}

	// ContactEmail: *string in ent -> *openapi_types.Email in API
	if e.ContactEmail != nil {
		o.ContactEmail = (*openapi_types.Email)(e.ContactEmail)
	}

	// Map Lines edge if loaded.
	if lines, err := e.Edges.LinesOrErr(); err == nil {
		apiLines := make([]generated.OrderLine, 0, len(lines))
		for _, l := range lines {
			apiLines = append(apiLines, toAPIOrderLine(l))
		}
		o.Lines = &apiLines
	}

	// Map Payments edge if loaded.
	if payments, err := e.Edges.PaymentsOrErr(); err == nil {
		apiPayments := make([]generated.OrderPaymentSummary, 0, len(payments))
		for _, p := range payments {
			apiPayments = append(apiPayments, toAPIOrderPaymentSummary(p))
		}
		o.Payments = &apiPayments
	}

	return o
}

// ---------------------------------------------------------------------------
// OrderLine
// ---------------------------------------------------------------------------

func toAPIOrderLine(e *ent.OrderLine) generated.OrderLine {
	ol := generated.OrderLine{
		Id:             e.ID,
		OrderId:        e.OrderID,
		LineType:       generated.OrderItemType(e.LineType),
		ProductId:      e.ProductID,
		Title:          e.Title,
		Quantity:       e.Quantity,
		UnitPriceCents: e.UnitPriceCents,
		ParentLineId:   (*string)(e.ParentLineID),
		BundleSlotId:   (*string)(e.BundleSlotID),
		BundleSlotName: e.BundleSlotName,
		VariantId:      (*string)(e.VariantID),
		VariantValue:   e.VariantValue,
	}

	if e.Edges.Product != nil {
		ol.ProductImage = e.Edges.Product.Image
		ol.ProductDescription = e.Edges.Product.Description
	}

	if e.DiscountedUnits > 0 {
		ol.DiscountedUnits = &e.DiscountedUnits
		ol.DiscountCents = &e.DiscountCents
		ol.CouponId = e.CouponID
		if c := e.Edges.Coupon; c != nil {
			ol.CouponLabel = &c.Label
		}
	}

	// Map Redemption edge if loaded.
	if e.Edges.Redemption != nil {
		r := toAPIOrderLineRedemption(e.Edges.Redemption)
		ol.Redemption = &r
	}

	// Map ChildLines edge if loaded.
	if children, err := e.Edges.ChildLinesOrErr(); err == nil && len(children) > 0 {
		childLines := make([]generated.OrderLine, 0, len(children))
		for _, c := range children {
			childLines = append(childLines, toAPIOrderLine(c))
		}
		ol.ChildLines = &childLines
	}

	return ol
}

// ---------------------------------------------------------------------------
// OrderLineRedemption
// ---------------------------------------------------------------------------

func toAPIOrderLineRedemption(e *ent.OrderLineRedemption) generated.OrderLineRedemption {
	return generated.OrderLineRedemption{
		Id:          e.ID,
		OrderLineId: e.OrderLineID,
		RedeemedAt:  e.RedeemedAt,
	}
}

// ---------------------------------------------------------------------------
// OrderPaymentSummary
// ---------------------------------------------------------------------------

func toAPIOrderPaymentSummary(e *ent.OrderPayment) generated.OrderPaymentSummary {
	method := generated.OrderPaymentSummaryMethod(e.Method)
	return generated.OrderPaymentSummary{
		Id:                ptr(e.ID),
		Method:            &method,
		AmountCents:       ptr(e.AmountCents),
		PaidAt:            ptr(e.PaidAt),
		CardBrand:         e.CardBrand,
		CardLast4:         e.CardLast4,
		EntryMode:         e.EntryMode,
		CardTransactionId: e.CardTransactionID,
	}
}

// ---------------------------------------------------------------------------
// Device (from ent.Device entity)
// ---------------------------------------------------------------------------

func toAPIDevice(e *ent.Device) generated.Device {
	return generated.Device{
		Id:        e.ID,
		Name:      e.Name,
		Model:     e.Model,
		Os:        e.Os,
		DeviceKey: ptr(e.DeviceKey),
		Type:      generated.DeviceType(e.Type),
		Status:    generated.DeviceStatus(e.Status),
		DecidedBy: e.DecidedBy,
		DecidedAt: e.DecidedAt,
		ExpiresAt: e.ExpiresAt,
		CreatedAt: ptr(e.CreatedAt),
		UpdatedAt: ptr(e.UpdatedAt),
	}
}

func toAPIDevices(rows []*ent.Device) []generated.Device {
	out := make([]generated.Device, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIDevice(r))
	}
	return out
}

// ---------------------------------------------------------------------------
// Invite (from ent.AdminInvite)
// ---------------------------------------------------------------------------

func toAPIInvite(e *ent.AdminInvite) generated.Invite {
	inv := generated.Invite{
		Id:              e.ID,
		InvitedByUserId: e.InvitedByUserID,
		InviteeEmail:    openapi_types.Email(e.InviteeEmail),
		Status:          generated.InviteStatus(e.Status),
		MemberRole:      generated.MemberRole(e.MemberRole),
		ExpiresAt:       e.ExpiresAt,
		UsedAt:          e.UsedAt,
		CreatedAt:       e.CreatedAt,
		UpdatedAt:       ptr(e.UpdatedAt),
	}

	if e.Edges.Inviter != nil {
		us := toAPIUserSummary(e.Edges.Inviter)
		inv.Inviter = &us
	}

	return inv
}

func toAPIInvites(rows []*ent.AdminInvite) []generated.Invite {
	out := make([]generated.Invite, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIInvite(r))
	}
	return out
}

// ---------------------------------------------------------------------------
// User
// ---------------------------------------------------------------------------

func toAPIUser(e *ent.User) generated.User {
	u := generated.User{
		Id:            e.ID,
		Name:          e.Name,
		Image:         e.Image,
		EmailVerified: ptr(e.EmailVerified),
		IsAnonymous:   ptr(e.IsAnonymous),
		CreatedAt:     e.CreatedAt,
		UpdatedAt:     ptr(e.UpdatedAt),
	}

	// Email: *string in ent -> openapi_types.Email in API
	if e.Email != nil {
		u.Email = openapi_types.Email(*e.Email)
	}

	return u
}

func toAPIUserSummary(e *ent.User) generated.UserSummary {
	us := generated.UserSummary{
		Id:   ptr(e.ID),
		Name: e.Name,
	}
	if e.Email != nil {
		us.Email = (*openapi_types.Email)(e.Email)
	}
	return us
}

func toAPIUsers(rows []*ent.User) []generated.User {
	out := make([]generated.User, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIUser(r))
	}
	return out
}

// ---------------------------------------------------------------------------
// BundleSlot
// ---------------------------------------------------------------------------

func toAPIBundleSlot(e *ent.BundleSlot) generated.BundleSlot {
	ms := generated.BundleSlot{
		Id:              e.ID,
		BundleProductId: e.BundleProductID,
		Name:            e.Name,
		Sequence:        e.Sequence,
	}

	// Map Options edge if loaded.
	if opts, err := e.Edges.OptionsOrErr(); err == nil {
		apiOpts := make([]generated.BundleSlotOption, 0, len(opts))
		for _, o := range opts {
			apiOpts = append(apiOpts, toAPIBundleSlotOption(o))
		}
		ms.Options = &apiOpts
	}

	return ms
}

func toAPIBundleSlotSummary(e *ent.BundleSlot) generated.BundleSlotSummary {
	ms := generated.BundleSlotSummary{
		Id:       ptr(e.ID),
		Name:     ptr(e.Name),
		Sequence: ptr(e.Sequence),
	}

	// Map Options edge if loaded, producing inline option summaries.
	if opts, err := e.Edges.OptionsOrErr(); err == nil {
		type optEntry = struct {
			Description *string                 `json:"description"`
			Image       *string                 `json:"image"`
			Jeton       *generated.JetonSummary `json:"jeton,omitempty"`
			Name        *string                 `json:"name,omitempty"`
			PriceCents  *int64                  `json:"priceCents,omitempty"`
			ProductId   *string                 `json:"productId,omitempty"`
		}
		optSummaries := make([]optEntry, 0, len(opts))
		for _, o := range opts {
			entry := optEntry{
				ProductId: ptr(o.OptionProductID),
			}
			if o.Edges.OptionProduct != nil {
				entry.Name = ptr(o.Edges.OptionProduct.Name)
				entry.PriceCents = ptr(o.Edges.OptionProduct.PriceCents)
				entry.Image = o.Edges.OptionProduct.Image
				entry.Description = o.Edges.OptionProduct.Description
				if o.Edges.OptionProduct.Edges.Jeton != nil {
					js := toAPIJetonSummary(o.Edges.OptionProduct.Edges.Jeton)
					entry.Jeton = &js
				}
			}
			optSummaries = append(optSummaries, entry)
		}
		ms.Options = &optSummaries
	}

	return ms
}

// ---------------------------------------------------------------------------
// BundleSlotOption
// ---------------------------------------------------------------------------

func toAPIBundleSlotOption(e *ent.BundleSlotOption) generated.BundleSlotOption {
	mso := generated.BundleSlotOption{
		BundleSlotId:    e.BundleSlotID,
		OptionProductId: e.OptionProductID,
	}

	// Map OptionProduct edge if loaded.
	if e.Edges.OptionProduct != nil {
		p := e.Edges.OptionProduct
		mso.OptionProduct = &struct {
			Id         *string `json:"id,omitempty"`
			Image      *string `json:"image"`
			Name       *string `json:"name,omitempty"`
			PriceCents *int64  `json:"priceCents,omitempty"`
		}{
			Id:         ptr(p.ID),
			Image:      p.Image,
			Name:       ptr(p.Name),
			PriceCents: ptr(p.PriceCents),
		}
	}

	return mso
}

// ---------------------------------------------------------------------------
// Station (from ent.Device with type=STATION)
// ---------------------------------------------------------------------------

func toAPIStation(e *ent.Device) generated.Station {
	s := generated.Station{
		Id:        e.ID,
		Name:      e.Name,
		Model:     e.Model,
		Os:        e.Os,
		Status:    generated.DeviceStatus(e.Status),
		DecidedAt: e.DecidedAt,
		DecidedBy: e.DecidedBy,
		CreatedAt: ptr(e.CreatedAt),
		UpdatedAt: ptr(e.UpdatedAt),
	}

	// Map DeviceProducts edge -> StationProduct list if loaded.
	if dps, err := e.Edges.DeviceProductsOrErr(); err == nil {
		products := make([]generated.StationProduct, 0, len(dps))
		for _, dp := range dps {
			sp := generated.StationProduct{
				DeviceId:  ptr(dp.DeviceID),
				ProductId: ptr(dp.ProductID),
			}
			// If the Product edge is loaded on the DeviceProduct, include details.
			if dp.Edges.Product != nil {
				sp.Name = ptr(dp.Edges.Product.Name)
				sp.PriceCents = ptr(dp.Edges.Product.PriceCents)
			}
			products = append(products, sp)
		}
		s.Products = &products
	}

	return s
}

func toAPIStations(rows []*ent.Device) []generated.Station {
	out := make([]generated.Station, 0, len(rows))
	for _, r := range rows {
		out = append(out, toAPIStation(r))
	}
	return out
}

// ---------------------------------------------------------------------------
// InventoryLedger
// ---------------------------------------------------------------------------

func toAPIInventoryLedgerEntry(e *ent.InventoryLedger) generated.InventoryLedgerEntry {
	entry := generated.InventoryLedgerEntry{
		Id:        e.ID,
		ProductId: e.ProductID,
		Delta:     e.Delta,
		Reason:    generated.InventoryReason(e.Reason),
		CreatedAt: e.CreatedAt,
		CreatedBy: e.CreatedBy,
	}
	if e.OrderID != nil {
		entry.OrderId = (*string)(e.OrderID)
	}
	if e.OrderLineID != nil {
		entry.OrderLineId = (*string)(e.OrderLineID)
	}
	if e.DeviceID != nil {
		entry.DeviceId = (*string)(e.DeviceID)
	}
	if e.VariantID != nil {
		entry.VariantId = (*string)(e.VariantID)
	}
	if e.Edges.Variant != nil {
		entry.VariantValue = &e.Edges.Variant.Value
	}
	if e.Edges.CreatedByUser != nil {
		us := toAPIUserSummary(e.Edges.CreatedByUser)
		entry.CreatedByUser = &us
	}
	return entry
}

// ---------------------------------------------------------------------------
// Plugin
// ---------------------------------------------------------------------------

func toAPIPublicPlugin(p plugin.PublicPlugin) generated.PublicPlugin {
	return generated.PublicPlugin{
		Key:    p.Key,
		Name:   p.Name,
		Config: pluginConfigMap(p.Config),
	}
}

func toAPIPublicPlugins(items []plugin.PublicPlugin) []generated.PublicPlugin {
	out := make([]generated.PublicPlugin, 0, len(items))
	for _, p := range items {
		out = append(out, toAPIPublicPlugin(p))
	}
	return out
}

func toAPITenantPluginState(p plugin.TenantPluginState) generated.TenantPluginState {
	return generated.TenantPluginState{
		Key:                 p.Key,
		Name:                p.Name,
		Enabled:             p.Enabled,
		Config:              pluginConfigMap(p.Config),
		SecretsConfiguredAt: p.SecretsConfiguredAt,
	}
}

func toAPITenantPluginStates(items []plugin.TenantPluginState) []generated.TenantPluginState {
	out := make([]generated.TenantPluginState, 0, len(items))
	for _, p := range items {
		out = append(out, toAPITenantPluginState(p))
	}
	return out
}

func pluginConfigMap(raw json.RawMessage) map[string]interface{} {
	out := map[string]interface{}{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &out)
	}
	return out
}

// ---------------------------------------------------------------------------
// Suppress unused import warnings — these are used by mapper functions.
// ---------------------------------------------------------------------------

var _ time.Time
