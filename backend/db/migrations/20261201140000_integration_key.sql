CREATE TABLE integration_key (
    id VARCHAR(12) PRIMARY KEY,
    tenant_id VARCHAR(12) NOT NULL REFERENCES tenant (id),
    name VARCHAR(60) NOT NULL,
    prefix VARCHAR(16) NOT NULL,
    key_hash VARCHAR(64) NOT NULL,
    scope VARCHAR(40) NOT NULL,
    plugin VARCHAR(40),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_used_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ
);

CREATE UNIQUE INDEX integration_key_key_hash_idx ON integration_key (key_hash);
CREATE INDEX integration_key_tenant_id_idx ON integration_key (tenant_id);

ALTER TABLE integration_key ENABLE ROW LEVEL SECURITY;
CREATE POLICY integration_key_isolation ON integration_key FOR ALL
  USING (tenant_id = app_current_tenant_id() OR app_is_platform_admin())
  WITH CHECK (tenant_id = app_current_tenant_id() OR app_is_platform_admin());

DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_app') THEN
    GRANT SELECT, INSERT, UPDATE, DELETE ON integration_key TO comanda_app;
  END IF;
  IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'comanda_privileged') THEN
    GRANT ALL ON integration_key TO comanda_privileged;
  END IF;
END$$;
