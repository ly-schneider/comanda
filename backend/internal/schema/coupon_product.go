package schema

import (
	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/edge"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// CouponProduct is one product an items coupon discounts, up to Units units.
type CouponProduct struct {
	ent.Schema
}

func (CouponProduct) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "coupon_product"},
	}
}

func (CouponProduct) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TenantMixin{},
	}
}

func (CouponProduct) Fields() []ent.Field {
	return []ent.Field{
		nanoidPK(),
		field.String("coupon_id").MaxLen(12).Immutable(),
		field.String("product_id").MaxLen(12).Immutable(),
		field.Int("units").Positive().Immutable(),
	}
}

func (CouponProduct) Edges() []ent.Edge {
	return []ent.Edge{
		edge.From("coupon", Coupon.Type).
			Ref("products").
			Field("coupon_id").
			Unique().
			Required().
			Immutable(),
		edge.To("product", Product.Type).
			Field("product_id").
			Unique().
			Required().
			Immutable(),
	}
}

func (CouponProduct) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("coupon_id", "product_id").Unique(),
	}
}
