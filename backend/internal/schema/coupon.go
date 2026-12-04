package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Coupon makes a set of products free in one shop order. Its link opens the
// shop with them in the basket; the server prices them at 0 when the order is
// placed. Whoever created it (a plugin, by its source key) hears about every
// change: redeemed, refunded, expired or cancelled.
// No foreign key to the order: an unpaid order is deleted, which frees the
// coupon again.
type Coupon struct {
	ent.Schema
}

func (Coupon) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "coupon"},
	}
}

func (Coupon) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TenantMixin{},
	}
}

func (Coupon) Fields() []ent.Field {
	return []ent.Field{
		nanoidPK(),
		// The plugin that created the coupon; it is told about every change.
		field.String("source").MaxLen(40).NotEmpty().Immutable(),
		// The creator's own id for the coupon: the same reference twice is one coupon.
		field.String("reference").MaxLen(100).NotEmpty().Immutable(),
		field.String("label").MaxLen(60).NotEmpty().Immutable(),
		// The secret in the coupon's link. Whoever has it gets the products.
		field.String("code").MaxLen(40).NotEmpty().Immutable().Sensitive(),
		field.JSON("items", []CouponItem{}),
		field.Enum("status").Values("open", "redeemed", "expired", "cancelled").Default("open"),
		// The order holding the coupon: pending while the guest pays, then paid.
		field.String("order_id").MaxLen(12).Optional().Nillable(),
		field.Time("expires_at"),
		field.Int("version").Default(1),
		// Set when the creator has not confirmed the current version yet.
		field.Bool("notify_pending").Default(false),
		field.Int("notify_attempts").Default(0),
		field.Time("notify_next_at").Optional().Nillable(),
		field.Time("changed_at").Default(time.Now),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Coupon) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "source", "reference").Unique(),
		index.Fields("code").Unique(),
		index.Fields("status", "expires_at"),
		index.Fields("notify_pending", "notify_next_at"),
	}
}

// CouponItem is one free product of a coupon. RefundedQuantity is the total
// of its free units refunded so far.
type CouponItem struct {
	ProductID        string `json:"productId"`
	Quantity         int    `json:"quantity"`
	RefundedQuantity int    `json:"refundedQuantity"`
}
