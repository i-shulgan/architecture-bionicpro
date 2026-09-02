CREATE TABLE events (
  event_id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  device_id text NOT NULL,
  occurred_at timestamptz NOT NULL,
  movement boolean NOT NULL,
  latency_ms numeric(8,2) NOT NULL CHECK (latency_ms >= 0),
  battery_percent numeric(5,2) NOT NULL CHECK (battery_percent BETWEEN 0 AND 100)
);
CREATE INDEX ON events (occurred_at);
-- Reproducible demo day, independent of the machine's current date.
INSERT INTO events (device_id, occurred_at, movement, latency_ms, battery_percent) VALUES
 ('arm-001', '2025-01-15 10:00:00Z', true, 80, 90),
 ('arm-001', '2025-01-15 11:00:00Z', true, 100, 70),
 ('arm-002', '2025-01-15 12:00:00Z', false, 60, 80),
 ('arm-003', '2025-01-15 10:00:00Z', true, 40, 95);
GRANT CONNECT ON DATABASE telemetry TO etl_reader;
GRANT USAGE ON SCHEMA public TO etl_reader;
GRANT SELECT ON events TO etl_reader;
