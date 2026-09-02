CREATE EXTENSION IF NOT EXISTS btree_gist;
CREATE TABLE device_ownership (
  device_id text NOT NULL,
  keycloak_sub text NOT NULL CHECK (keycloak_sub <> ''),
  valid_from timestamptz NOT NULL,
  valid_to timestamptz,
  CHECK (valid_to IS NULL OR valid_to > valid_from),
  EXCLUDE USING gist (device_id WITH =, tstzrange(valid_from, valid_to, '[)') WITH &&)
);
-- Local identities prothetic1 / prothetic2; prothetic3 has no events.
INSERT INTO device_ownership VALUES
 ('arm-001', '00000000-0000-4000-8000-000000000004', '2025-01-01Z', NULL),
 ('arm-002', '00000000-0000-4000-8000-000000000004', '2025-01-01Z', NULL),
 ('arm-003', '00000000-0000-4000-8000-000000000005', '2025-01-01Z', NULL);
GRANT CONNECT ON DATABASE crm TO etl_reader;
GRANT USAGE ON SCHEMA public TO etl_reader;
GRANT SELECT ON device_ownership TO etl_reader;
