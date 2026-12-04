package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Club100Booking is a redemption the club's system booked for a till order.
// The club owns members and credit; Comanda keeps only what it needs to give
// the credit back: the order, the club's ids and the products per order.
// No foreign key to the order: an unpaid order is deleted, and its booking has
// to outlive it so the credit can still be returned.
type Club100Booking struct {
	ent.Schema
}

func (Club100Booking) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "club100_booking"},
	}
}

func (Club100Booking) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TenantMixin{},
	}
}

func (Club100Booking) Fields() []ent.Field {
	return []ent.Field{
		nanoidPK(),
		field.String("order_id").MaxLen(32).NotEmpty().Immutable(),
		field.String("member_id").MaxLen(512).NotEmpty().Immutable(),
		field.String("member_name").MaxLen(200).Default(""),
		// Empty when the club never answered the booking; the credit is then
		// returned blindly in case it was saved after all.
		field.String("redemption_id").MaxLen(128).Default(""),
		field.JSON("products", []Club100BookedProduct{}),
		field.Enum("state").Values("booked", "paid", "released"),
		// Set when the refunded quantities changed and the club has not
		// confirmed them yet.
		field.Bool("refund_pending").Default(false),
		field.Int("refund_attempts").Default(0),
		field.Time("refund_next_at").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Club100Booking) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "order_id").Unique(),
		index.Fields("refund_pending", "refund_next_at"),
		index.Fields("state", "created_at"),
	}
}

// Club100BookedProduct is one product of a booking. RefundedQuantity is the
// total given back so far, the way the club's refunds endpoint expects it.
type Club100BookedProduct struct {
	ProductID        string `json:"productId"`
	Quantity         int    `json:"quantity"`
	RefundedQuantity int    `json:"refundedQuantity"`
}
