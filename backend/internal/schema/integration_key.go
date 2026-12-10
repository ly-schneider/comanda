package schema

import (
	"time"

	"entgo.io/ent"
	"entgo.io/ent/dialect/entsql"
	"entgo.io/ent/schema"
	"entgo.io/ent/schema/field"
	"entgo.io/ent/schema/index"
)

// IntegrationKey lets an outside system call Comanda for one tenant. Only the SHA-256
// of the key is stored: the key is 32 random bytes, so the hash can't be
// reversed, and a request is found by hashing the key it sends.
type IntegrationKey struct {
	ent.Schema
}

func (IntegrationKey) Annotations() []schema.Annotation {
	return []schema.Annotation{
		entsql.Annotation{Table: "integration_key"},
	}
}

func (IntegrationKey) Mixin() []ent.Mixin {
	return []ent.Mixin{
		TenantMixin{},
	}
}

func (IntegrationKey) Fields() []ent.Field {
	return []ent.Field{
		nanoidPK(),
		field.String("name").MaxLen(60).NotEmpty(),
		// The key's first characters, so an admin can tell keys apart.
		field.String("prefix").MaxLen(16).NotEmpty().Immutable(),
		field.String("key_hash").MaxLen(64).NotEmpty().Immutable().Sensitive(),
		field.String("scope").MaxLen(40).NotEmpty().Immutable(),
		// The plugin the key acts for. Coupons it creates have this issuer.
		field.String("plugin").MaxLen(40).Optional().Nillable().Immutable(),
		field.Time("created_at").Default(time.Now).Immutable(),
		field.Time("last_used_at").Optional().Nillable(),
		field.Time("revoked_at").Optional().Nillable(),
	}
}

func (IntegrationKey) Indexes() []ent.Index {
	return []ent.Index{
		index.Fields("key_hash").Unique(),
	}
}
