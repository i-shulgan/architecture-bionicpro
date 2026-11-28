CREATE DATABASE IF NOT EXISTS reports;
CREATE TABLE IF NOT EXISTS reports.user_reports
(
    period Date,
    user_id String COMMENT 'Local Keycloak sub; empty string is the completion marker',
    payload String COMMENT 'Precomputed JSON report; no clinical data or names',
    generated_at DateTime64(3, 'UTC')
)
ENGINE = MergeTree
PARTITION BY toYYYYMMDD(period)
ORDER BY (user_id, period);
CREATE TABLE IF NOT EXISTS reports.user_reports_stage AS reports.user_reports;
