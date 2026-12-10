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

// CouponUse ties a coupon to an order that used it. It goes with the order, so
// an unpaid order that is deleted frees the coupon again.
type CouponUse struct {
	ent.Schema
}

func (CouponUse) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "coupon_use"},
	}
}

func (CouponUse) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TenantMixin{},
	}
}

func (CouponUse) Fields() []ent.Field {
	return []ent.Field{
		nanoidPK(),
		field.String("coupon_id").MaxLen(12).Immutable(),
		field.String("order_id").MaxLen(12).Immutable(),
		field.Time("created_at").Default(time.Now).Immutable(),
	}
}

func (CouponUse) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("coupon", Coupon.Type).
			Ref("uses").
			Field("coupon_id").
			Unique().
			Required().
			Immutable(),
		edge.To("order", Order.Type).
			Field("order_id").
			Unique().
			Required().
			Immutable().
			Annotations(entsql.OnDelete(entsql.Cascade)),
	}
}

func (CouponUse) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("coupon_id", "order_id").Unique(),
		index.Fields("order_id"),
	}
}
