CREATE TYPE club100_booking_state AS ENUM ('booked', 'paid', 'released');

CREATE TABLE club100_booking (
    id VARCHAR(12) PRIMARY KEY,
    tenant_id VARCHAR(12) NOT NULL REFERENCES tenant (id),
    order_id VARCHAR(32) NOT NULL,
    member_id VARCHAR(512) NOT NULL,
    member_name VARCHAR(200) NOT NULL DEFAULT '',
    redemption_id VARCHAR(128) NOT NULL DEFAULT '',
    products JSONB NOT NULL,
    state club100_booking_state NOT NULL,
    refund_pending BOOLEAN NOT NULL DEFAULT FALSE,
    refund_attempts INTEGER NOT NULL DEFAULT 0,
    refund_next_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX club100_booking_tenant_id_order_id_idx ON club100_booking (tenant_id, order_id);
CREATE INDEX club100_booking_refund_pending_refund_next_at_idx ON club100_booking (refund_pending, refund_next_at);
CREATE INDEX club100_booking_state_created_at_idx ON club100_booking (state, created_at);

ALTER TABLE club100_booking ENABLE ROW LEVEL SECURITY;
CREATE POLICY club100_booking_isolation ON club100_booking FOR ALL
  USING (tenant_id = app_current_tenant_id() OR app_is_platform_admin())
  WITH CHECK (tenant_id = app_current_tenant_id() OR app_is_platform_admin());

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_app') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON club100_booking TO comanda_app;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_privileged') THEN
    GRANT ALL ON club100_booking TO comanda_privileged;
  END IF;
END$$;
