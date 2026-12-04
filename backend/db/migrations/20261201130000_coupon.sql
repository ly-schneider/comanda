CREATE TYPE coupon_status AS ENUM ('open', 'redeemed', 'expired', 'cancelled');

CREATE TABLE coupon (
    id VARCHAR(12) PRIMARY KEY,
    tenant_id VARCHAR(12) NOT NULL REFERENCES tenant (id),
    source VARCHAR(40) NOT NULL,
    reference VARCHAR(100) NOT NULL,
    label VARCHAR(60) NOT NULL,
    code VARCHAR(40) NOT NULL,
    items JSONB NOT NULL,
    status coupon_status NOT NULL DEFAULT 'open',
    order_id VARCHAR(12),
    expires_at TIMESTAMPTZ NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    notify_pending BOOLEAN NOT NULL DEFAULT FALSE,
    notify_attempts INTEGER NOT NULL DEFAULT 0,
    notify_next_at TIMESTAMPTZ,
    changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX coupon_tenant_id_source_reference_idx ON coupon (tenant_id, source, reference);
CREATE UNIQUE INDEX coupon_code_idx ON coupon (code);
CREATE INDEX coupon_status_expires_at_idx ON coupon (status, expires_at);
CREATE INDEX coupon_notify_pending_notify_next_at_idx ON coupon (notify_pending, notify_next_at);

ALTER TABLE coupon ENABLE ROW LEVEL SECURITY;
CREATE POLICY coupon_isolation ON coupon FOR ALL
  USING (tenant_id = app_current_tenant_id() OR app_is_platform_admin())
  WITH CHECK (tenant_id = app_current_tenant_id() OR app_is_platform_admin());

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_app') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON coupon TO comanda_app;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_privileged') THEN
    GRANT ALL ON coupon TO comanda_privileged;
  END IF;
END$$;
