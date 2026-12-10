CREATE TYPE coupon_scope AS ENUM ('order', 'items');

CREATE TABLE coupon (
    id VARCHAR(12) PRIMARY KEY,
    tenant_id VARCHAR(12) NOT NULL REFERENCES tenant (id),
    code VARCHAR(40),
    label VARCHAR(60) NOT NULL,
    scope coupon_scope NOT NULL DEFAULT 'items',
    percent INTEGER NOT NULL CHECK (percent BETWEEN 1 AND 100),
    max_uses INTEGER CHECK (max_uses > 0),
    expires_at TIMESTAMPTZ,
    cancelled_at TIMESTAMPTZ,
    issuer VARCHAR(40),
    reference VARCHAR(100),
    member_id VARCHAR(64),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX coupon_code_idx ON coupon (code);
CREATE UNIQUE INDEX coupon_tenant_id_issuer_reference_idx ON coupon (tenant_id, issuer, reference);

CREATE TABLE coupon_product (
    id VARCHAR(12) PRIMARY KEY,
    tenant_id VARCHAR(12) NOT NULL REFERENCES tenant (id),
    coupon_id VARCHAR(12) NOT NULL REFERENCES coupon (id) ON DELETE CASCADE,
    product_id VARCHAR(12) NOT NULL REFERENCES product (id),
    units INTEGER NOT NULL CHECK (units > 0)
);

CREATE UNIQUE INDEX coupon_product_coupon_id_product_id_idx ON coupon_product (coupon_id, product_id);
CREATE INDEX coupon_product_tenant_id_idx ON coupon_product (tenant_id);

CREATE TABLE coupon_use (
    id VARCHAR(12) PRIMARY KEY,
    tenant_id VARCHAR(12) NOT NULL REFERENCES tenant (id),
    coupon_id VARCHAR(12) NOT NULL REFERENCES coupon (id) ON DELETE CASCADE,
    order_id VARCHAR(12) NOT NULL REFERENCES "order" (id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX coupon_use_coupon_id_order_id_idx ON coupon_use (coupon_id, order_id);
CREATE INDEX coupon_use_order_id_idx ON coupon_use (order_id);
CREATE INDEX coupon_use_tenant_id_idx ON coupon_use (tenant_id);

ALTER TABLE order_line
    ADD COLUMN discounted_units INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN discount_cents BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN coupon_id VARCHAR(12) REFERENCES coupon (id);

CREATE INDEX order_line_coupon_id_idx ON order_line (coupon_id);

ALTER TABLE coupon ENABLE ROW LEVEL SECURITY;
CREATE POLICY coupon_isolation ON coupon FOR ALL
  USING (tenant_id = app_current_tenant_id() OR app_is_platform_admin())
  WITH CHECK (tenant_id = app_current_tenant_id() OR app_is_platform_admin());

ALTER TABLE coupon_product ENABLE ROW LEVEL SECURITY;
CREATE POLICY coupon_product_isolation ON coupon_product FOR ALL
  USING (tenant_id = app_current_tenant_id() OR app_is_platform_admin())
  WITH CHECK (tenant_id = app_current_tenant_id() OR app_is_platform_admin());

ALTER TABLE coupon_use ENABLE ROW LEVEL SECURITY;
CREATE POLICY coupon_use_isolation ON coupon_use FOR ALL
  USING (tenant_id = app_current_tenant_id() OR app_is_platform_admin())
  WITH CHECK (tenant_id = app_current_tenant_id() OR app_is_platform_admin());

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_app') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON coupon, coupon_product, coupon_use TO comanda_app;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_privileged') THEN
    GRANT ALL ON coupon, coupon_product, coupon_use TO comanda_privileged;
  END IF;
END$$;
