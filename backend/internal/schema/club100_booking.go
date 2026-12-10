package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// Club100Booking records what happened in the club's system for one order.
// The coupon says what Comanda discounted; the booking holds the club's id, the
// state with the club, and the refunds still to send.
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
		field.String("order_id").MaxLen(12).NotEmpty().Immutable(),
		// Set once the club booked and Comanda applied the discount.
		field.String("coupon_id").MaxLen(12).Optional().Nillable(),
		// Empty when the club never answered; the credit is then returned
		// blindly in case it was saved after all.
		field.String("redemption_id").MaxLen(128).Default(""),
		// booking: written before the club is asked, so a crash in between
		// still gets released.
		field.Enum("state").Values("booking", "booked", "paid", "released"),
		// Set when the club hasn't confirmed the current refunds yet.
		field.Bool("refund_pending").Default(false),
		field.Int("refund_attempts").Default(0),
		field.Time("refund_next_at").Optional().Nillable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Club100Booking) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("coupon", Coupon.Type).
			Field("coupon_id").
			Unique(),
	}
}

func (Club100Booking) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("tenant_id", "order_id").Unique(),
		index.Fields("refund_pending", "refund_next_at"),
		index.Fields("state", "created_at"),
	}
}
