from datetime import datetime, timedelta, timezone

from airflow import DAG
from airflow.operators.python import PythonOperator

from report_etl import run_period


def prepare_reports(data_interval_start, data_interval_end, dag_run, **_):
    # Explicit replay period for manual runs; scheduled intervals follow the daily timetable.
    period = (dag_run.conf or {}).get('period')
    if period:
        start = datetime.strptime(period, '%Y-%m-%d').replace(tzinfo=timezone.utc)
        end = start + timedelta(days=1)
    else:
        start, end = data_interval_start, data_interval_end
    run_period(start, end)


with DAG(
    dag_id='user_reports_daily', description='CRM + telemetry → daily per-user ClickHouse snapshot',
    start_date=datetime(2025, 1, 1, tzinfo=timezone.utc), schedule='@daily',
    catchup=False, max_active_runs=1, max_active_tasks=1,
    default_args={'owner': 'bionicpro', 'retries': 3, 'retry_delay': timedelta(minutes=1),
                  'retry_exponential_backoff': True},
    dagrun_timeout=timedelta(minutes=30), tags=['reports', 'daily', 'regional'],
) as dag:
    PythonOperator(task_id='prepare_and_publish', python_callable=prepare_reports,
                   execution_timeout=timedelta(minutes=20), do_xcom_push=False)
