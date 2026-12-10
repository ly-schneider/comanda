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

// Coupon takes a percentage off an order, or off some units of chosen products.
// Every discount on an order line points to the coupon it came from: one an
// admin made, one a plugin's system created for a shop link, or one a plugin
// created while booking a POS order.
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
		// The secret in a shop link. Whoever has it gets the discount.
		field.String("code").MaxLen(40).Optional().Nillable().Immutable().Sensitive(),
		field.String("label").MaxLen(60).NotEmpty(),
		field.Enum("scope").Values("order", "items").Default("items").Immutable(),
		field.Int("percent").Range(1, 100).Immutable(),
		// Nil means unlimited.
		field.Int("max_uses").Optional().Nillable().Positive(),
		field.Time("expires_at").Optional().Nillable(),
		field.Time("cancelled_at").Optional().Nillable(),
		// The plugin that issued the coupon, its own id for it, and the member
		// it's for; the plugin gets them back when an order uses the coupon.
		field.String("issuer").MaxLen(40).Optional().Nillable().Immutable(),
		field.String("reference").MaxLen(100).Optional().Nillable().Immutable(),
		field.String("member_id").MaxLen(64).Optional().Nillable().Immutable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("updated_at").Default(time.Now).UpdateDefault(time.Now),
	}
}

func (Coupon) Edges() []ent.Edge {
	return []ent.Edge{
		edge.To("products", CouponProduct.Type),
		edge.To("uses", CouponUse.Type),
	}
}

func (Coupon) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("code").Unique(),
		index.Fields("tenant_id", "issuer", "reference").Unique(),
	}
}
