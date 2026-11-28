"""Daily UTC snapshots. Importable without Airflow for deterministic unit tests."""
import json
import logging
import os
from collections import defaultdict
from datetime import datetime, timedelta, timezone

import clickhouse_connect
import psycopg2

log = logging.getLogger(__name__)


def aggregate(ownership, events, start, end):
    owners = defaultdict(list)
    for device, subject, valid_from, valid_to in ownership:
        if not subject:
            raise ValueError('CRM subject must not be empty (reserved completion marker)')
        owners[device].append((subject, valid_from, valid_to))
    totals = {}
    skipped = 0
    for device, occurred_at, movement, latency, battery in events:
        matches = [subject for subject, left, right in owners[device]
                   if left <= occurred_at and (right is None or occurred_at < right)]
        if not start <= occurred_at < end:
            raise ValueError('Source returned event outside the report period')
        if len(matches) > 1:
            raise ValueError('Ambiguous device ownership; refuse to publish')
        if not matches:
            skipped += 1
            continue
        subject = matches[0]
        row = totals.setdefault(subject, {'devices': set(), 'samples': 0, 'movements': 0,
                                          'latency_sum': 0.0, 'battery_min': 100.0})
        row['devices'].add(device)
        row['samples'] += 1
        row['movements'] += int(movement)
        row['latency_sum'] += float(latency)
        row['battery_min'] = min(row['battery_min'], float(battery))
    result = {}
    for subject, row in totals.items():
        result[subject] = {'device_ids': sorted(row['devices']), 'samples': row['samples'],
                           'movements': row['movements'],
                           'average_latency_ms': round(row['latency_sum'] / row['samples'], 2),
                           'min_battery_percent': row['battery_min']}
    log.info('Prepared %s user reports; skipped %s unlinked events', len(result), skipped)
    return result


def source_connection(database):
    conn = psycopg2.connect(host=os.getenv('SOURCE_HOST', 'sources'), dbname=database,
                            user='etl_reader', password=os.environ['SOURCE_READER_PASSWORD'],
                            connect_timeout=5, options='-c statement_timeout=60000',
                            sslmode=os.getenv('SOURCE_SSLMODE', 'prefer'))
    conn.set_session(readonly=True, isolation_level='REPEATABLE READ')
    return conn


def run_period(start, end):
    if start.tzinfo is None or end.tzinfo is None:
        raise ValueError('Timezone-aware UTC interval required')
    start, end = start.astimezone(timezone.utc), end.astimezone(timezone.utc)
    if start.hour or start.minute or start.second or start.microsecond or end-start != timedelta(days=1):
        raise ValueError('Only complete UTC days are supported')
    if end > datetime.now(timezone.utc):
        raise ValueError('Cannot publish an unfinished day')
    crm = source_connection('crm')
    telemetry = None
    try:
        telemetry = source_connection('telemetry')
        with crm, crm.cursor() as cur:
            cur.execute('SELECT device_id, keycloak_sub, valid_from, valid_to '
                        'FROM device_ownership WHERE valid_from < %s '
                        'AND (valid_to IS NULL OR valid_to > %s)', (end, start))
            ownership = cur.fetchall()
        with telemetry, telemetry.cursor(name='daily_events') as cur:
            cur.itersize = 5000
            cur.execute('SELECT device_id, occurred_at, movement, latency_ms, battery_percent '
                        'FROM events WHERE occurred_at >= %s AND occurred_at < %s', (start, end))
            reports = aggregate(ownership, cur, start, end)
    finally:
        crm.close()
        if telemetry is not None:
            telemetry.close()
    client = clickhouse_connect.get_client(
        host=os.getenv('CLICKHOUSE_HOST', 'clickhouse'),
        port=int(os.getenv('CLICKHOUSE_PORT', '8123')), username='reports_etl',
        password=os.environ['CLICKHOUSE_ETL_PASSWORD'], database='reports',
        secure=os.getenv('CLICKHOUSE_SECURE', 'false') == 'true',
        connect_timeout=5, send_receive_timeout=60)
    try:
        # One Airflow task/run at a time; shared staging is never read by the API.
        client.command('TRUNCATE TABLE reports.user_reports_stage')
        generated = datetime.now(timezone.utc).replace(tzinfo=None)
        rows = [[start.date(), '', json.dumps({'users': len(reports)}), generated]]
        rows += [[start.date(), sub, json.dumps(payload), generated]
                 for sub, payload in sorted(reports.items())]
        client.insert('reports.user_reports_stage', rows,
                      column_names=['period', 'user_id', 'payload', 'generated_at'])
        partition = int(start.strftime('%Y%m%d'))
        # Data and completion marker are atomically replaced in the same partition.
        client.command(f'ALTER TABLE reports.user_reports REPLACE PARTITION {partition} '
                       'FROM reports.user_reports_stage')
        log.info('Published UTC day %s: %s reports (including empty-source completion)',
                 start.date(), len(reports))
    finally:
        client.close()
