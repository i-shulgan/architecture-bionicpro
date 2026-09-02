from datetime import datetime, timedelta, timezone

import pytest

from report_etl import aggregate, run_period

START = datetime(2025, 1, 15, tzinfo=timezone.utc)
END = START + timedelta(days=1)


def test_multiple_devices_and_users():
    ownership = [('a', 'alice', START, None), ('b', 'alice', START, None),
                 ('c', 'bob', START, None)]
    events = [('a', START, True, 80, 90), ('a', START, True, 100, 70),
              ('b', START, False, 60, 80), ('c', START, True, 40, 95)]
    result = aggregate(ownership, events, START, END)
    assert result['alice'] == {'device_ids': ['a', 'b'], 'samples': 3, 'movements': 2,
                               'average_latency_ms': 80, 'min_battery_percent': 70}
    assert result['bob']['samples'] == 1


def test_empty_unlinked_and_ownership_transfer():
    assert aggregate([], [], START, END) == {}
    assert aggregate([], [('orphan', START, True, 1, 100)], START, END) == {}
    boundary = START + timedelta(hours=12)
    owners = [('a', 'alice', START, boundary), ('a', 'bob', boundary, None)]
    rows = [('a', START, True, 1, 100), ('a', boundary, True, 2, 90)]
    result = aggregate(owners, rows, START, END)
    assert result['alice']['samples'] == result['bob']['samples'] == 1


def test_ambiguity_and_invalid_sources_fail_closed():
    with pytest.raises(ValueError, match='Ambiguous'):
        aggregate([('a', 'alice', START, None), ('a', 'bob', START, None)],
                  [('a', START, True, 1, 100)], START, END)
    with pytest.raises(ValueError, match='outside'):
        aggregate([], [('a', END, True, 1, 100)], START, END)
    with pytest.raises(ValueError, match='empty'):
        aggregate([('a', '', START, None)], [], START, END)


def test_incomplete_or_non_daily_period_rejected_before_connect():
    with pytest.raises(ValueError):
        run_period(START.replace(tzinfo=None), END)
    with pytest.raises(ValueError):
        run_period(START, END + timedelta(days=1))
    with pytest.raises(ValueError):
        run_period(START + timedelta(hours=1), END + timedelta(hours=1))
    future = datetime.now(timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0)
    with pytest.raises(ValueError):
        run_period(future, future + timedelta(days=1))


def test_failed_staging_keeps_previous_snapshot_and_retry_replaces_it(monkeypatch):
    from unittest.mock import MagicMock

    import report_etl

    crm, telemetry = MagicMock(), MagicMock()
    crm.cursor.return_value.__enter__.return_value.fetchall.return_value = [('a', 'alice', START, None)]
    telemetry.cursor.return_value.__enter__.return_value.__iter__.return_value = iter(
        [('a', START, True, 80, 90)])
    monkeypatch.setattr(report_etl, 'source_connection', lambda db: crm if db == 'crm' else telemetry)
    monkeypatch.setenv('CLICKHOUSE_ETL_PASSWORD', 'test-only')

    class ClickHouse:
        live = ['previous committed snapshot']
        stage = []
        fail_insert = True

        def command(self, sql):
            if sql.startswith('TRUNCATE'):
                self.stage = []
            elif sql.startswith('ALTER'):
                self.live = list(self.stage)

        def insert(self, table, rows, column_names):
            self.stage = rows[:1]  # Simulate an interrupted partially uploaded snapshot.
            if self.fail_insert:
                raise ConnectionError('temporary insert failure')
            self.stage = list(rows)

        def close(self):
            pass

    ch = ClickHouse()
    monkeypatch.setattr(report_etl.clickhouse_connect, 'get_client', lambda **_: ch)
    with pytest.raises(ConnectionError):
        run_period(START, END)
    assert ch.live == ['previous committed snapshot']
    ch.fail_insert = False
    telemetry.cursor.return_value.__enter__.return_value.__iter__.return_value = iter(
        [('a', START, True, 80, 90)])
    run_period(START, END)
    assert len(ch.live) == 2
    assert [row[1] for row in ch.live] == ['', 'alice']
    # Empty sources replace stale users with a completion marker, not an absent partition.
    telemetry.cursor.return_value.__enter__.return_value.__iter__.return_value = iter([])
    run_period(START, END)
    assert len(ch.live) == 1 and ch.live[0][1] == ''
