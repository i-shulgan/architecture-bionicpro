#!/usr/bin/env bash
set -euo pipefail
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname postgres \
  --set=reader_password="$SOURCE_READER_PASSWORD" <<'SQL'
CREATE USER etl_reader PASSWORD :'reader_password';
CREATE DATABASE crm;
CREATE DATABASE telemetry;
SQL
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname crm -f /seed/crm.sql
psql -v ON_ERROR_STOP=1 --username "$POSTGRES_USER" --dbname telemetry -f /seed/telemetry.sql
