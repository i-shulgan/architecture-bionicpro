"""Local demo integration: real PKCE, real DAG, real ClickHouse and JWT-protected API.
Requires a healthy `docker compose up -d --build` and scripts/requirements-dev.txt.
Never prints credentials or tokens. Pauses the demo DAG to serialize replay checks.
"""
import base64
import hashlib
import json
import secrets
import subprocess
import time
from html.parser import HTMLParser
from pathlib import Path
from urllib.parse import parse_qs, urlparse

import httpx

ROOT = Path(__file__).resolve().parents[1]
ENV = dict(line.split('=', 1) for line in (ROOT / '.env').read_text().splitlines()
           if line and not line.startswith('#'))
ISSUER = 'http://localhost:8080/realms/reports-realm'
API = 'http://localhost:3000/api'
REDIRECT = 'http://localhost:3000/'
PERIOD = '2025-01-15'


class LoginForm(HTMLParser):
    action = None

    def handle_starttag(self, tag, attrs):
        attrs = dict(attrs)
        if tag == 'form' and attrs.get('id') == 'kc-form-login':
            self.action = attrs['action']


def authorize(username, wrong_verifier=False):
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).decode().rstrip('=')
    state = secrets.token_urlsafe(24)
    with httpx.Client(timeout=20) as client:
        response = client.get(ISSUER + '/protocol/openid-connect/auth', params={
            'client_id': 'reports-frontend', 'redirect_uri': REDIRECT, 'response_type': 'code',
            'scope': 'openid', 'state': state, 'nonce': secrets.token_urlsafe(24),
            'code_challenge': challenge, 'code_challenge_method': 'S256'})
        response.raise_for_status()
        form = LoginForm()
        form.feed(response.text)
        assert form.action, 'Expected Keycloak login form'
        # Browsers treat HTTP localhost as a secure context; httpx does not send
        # Keycloak Secure cookies there. Forward this fresh test session only to loopback.
        assert urlparse(form.action).netloc == 'localhost:8080'
        cookie_header = '; '.join(f'{c.name}={c.value}' for c in client.cookies.jar)
        response = client.post(form.action, headers={'Cookie': cookie_header}, data={'username': username,
                                                  'password': ENV['DEMO_USER_PASSWORD'], 'credentialId': ''})
        assert response.status_code == 302, 'Login must return an authorization code'
        query = parse_qs(urlparse(response.headers['location']).query)
        assert query['state'] == [state]
        code = query['code'][0]
        response = client.post(ISSUER + '/protocol/openid-connect/token', data={
            'grant_type': 'authorization_code', 'client_id': 'reports-frontend',
            'redirect_uri': REDIRECT, 'code': code,
            'code_verifier': secrets.token_urlsafe(48) if wrong_verifier else verifier})
        if wrong_verifier:
            assert response.status_code == 400
            assert response.json()['error'] == 'invalid_grant'
            return None
        response.raise_for_status()
        # A spent code is unusable, even with the correct verifier.
        reused = client.post(ISSUER + '/protocol/openid-connect/token', data={
            'grant_type': 'authorization_code', 'client_id': 'reports-frontend',
            'redirect_uri': REDIRECT, 'code': code, 'code_verifier': verifier})
        assert reused.status_code == 400
        return response.json()['access_token']


def compose(*args):
    result = subprocess.run(['docker', 'compose', *args], cwd=ROOT, capture_output=True, text=True)
    if result.returncode:
        raise RuntimeError('Compose check failed; inspect service logs locally: ' + ' '.join(args[:4]))
    return result.stdout


def replay(period):
    # dag.test runs the real operators and records the run in Airflow metadata.
    code = ("from airflow.models.dagbag import DagBag; "
            "b=DagBag('/opt/airflow/dags'); assert not b.import_errors; "
            f"r=b.get_dag('user_reports_daily').test(run_conf={{'period': '{period}'}}); "
            "assert r.state == 'success', r.state")
    compose('exec', '-T', 'airflow-scheduler', 'python', '-c', code)


def snapshot():
    return compose('exec', '-T', 'clickhouse', 'bash', '-c',
                   'clickhouse-client --user bootstrap --password "$CLICKHOUSE_PASSWORD" '
                   '--query "SELECT user_id,payload FROM reports.user_reports '
                   "WHERE period='2025-01-15' ORDER BY user_id FORMAT JSONEachRow\"")


def get(token, query):
    return httpx.get(API + '/reports?' + query, headers={'Authorization': 'Bearer ' + token}, timeout=20)


def main():
    assert httpx.get(API + '/ready').status_code == 200
    assert httpx.get(API + '/reports?period=' + PERIOD).status_code == 401
    assert get('broken', 'period=' + PERIOD).status_code == 401
    no_pkce = httpx.get(ISSUER + '/protocol/openid-connect/auth', params={
        'client_id': 'reports-frontend', 'redirect_uri': REDIRECT,
        'response_type': 'code', 'scope': 'openid', 'state': 'check-no-pkce'
    })
    assert no_pkce.status_code == 302
    assert parse_qs(urlparse(no_pkce.headers['location']).query)['error'] == ['invalid_request']
    password_grant = httpx.post(ISSUER + '/protocol/openid-connect/token', data={
        'grant_type': 'password', 'client_id': 'reports-frontend',
        'username': 'prothetic1', 'password': ENV['DEMO_USER_PASSWORD']})
    assert password_grant.status_code == 400
    authorize('prothetic1', wrong_verifier=True)
    alice, bob, empty, regular = (authorize(name) for name in
                                 ['prothetic1', 'prothetic2', 'prothetic3', 'user1'])
    print('PASS: Keycloak import, S256 code exchange, wrong verifier/replay/password-grant rejection')
    compose('exec', '-T', 'airflow-scheduler', 'airflow', 'dags', 'pause', 'user_reports_daily')
    replay(PERIOD)
    before = snapshot()
    replay(PERIOD)
    assert snapshot() == before, 'Replay must preserve exactly the same user rows and metrics'
    rows = [json.loads(line) for line in before.splitlines()]
    assert len(rows) == 3 and len({row['user_id'] for row in rows}) == 3
    own = get(alice, 'period=' + PERIOD)
    assert own.status_code == 200
    assert own.json()['report'] == {'device_ids': ['arm-001', 'arm-002'], 'samples': 3,
                                    'movements': 2, 'average_latency_ms': 80,
                                    'min_battery_percent': 70}
    assert get(bob, 'period=' + PERIOD).json()['report']['device_ids'] == ['arm-003']
    assert get(empty, 'period=' + PERIOD).json()['status'] == 'no_data'
    assert get(regular, 'period=' + PERIOD).status_code == 403
    assert get(alice, 'period=' + PERIOD + '&user_id=other').status_code == 403
    assert get(alice, 'period=2025-02-30').status_code == 400
    assert get(alice, 'period=2099-01-01').status_code == 409
    replay('2025-01-16')
    assert get(alice, 'period=2025-01-16').json()['status'] == 'no_data'
    print('PASS: real DAG, CRM+telemetry metrics, atomic replay, own reports, access restriction, pending/empty')
    # Verify read-only API credentials cannot write, without changing any records.
    forbidden = subprocess.run(['docker', 'compose', 'exec', '-T', 'clickhouse', 'bash', '-c',
        'clickhouse-client --user reports_api --password "$CLICKHOUSE_API_PASSWORD" '
        '--query "INSERT INTO reports.user_reports SELECT * FROM reports.user_reports WHERE 0"'],
        cwd=ROOT, capture_output=True)
    assert forbidden.returncode != 0
    print('PASS: API ClickHouse account cannot INSERT')
    # Exercise the scheduler as well as dag.test; leave the local demo paused afterwards.
    run_id = 'integration-' + secrets.token_hex(6)
    try:
        compose('exec', '-T', 'airflow-scheduler', 'airflow', 'dags', 'unpause', 'user_reports_daily')
        compose('exec', '-T', 'airflow-scheduler', 'airflow', 'dags', 'trigger',
                'user_reports_daily', '--run-id', run_id, '--conf', json.dumps({'period': PERIOD}))
        for _ in range(36):
            runs = json.loads(compose('exec', '-T', 'airflow-scheduler', 'airflow', 'dags',
                                      'list-runs', '-d', 'user_reports_daily', '--output', 'json'))
            state = next((r['state'] for r in runs if r['run_id'] == run_id), None)
            if state in {'success', 'failed'}:
                break
            time.sleep(3)
        assert state == 'success', 'Scheduler did not complete the queued run'
    finally:
        compose('exec', '-T', 'airflow-scheduler', 'airflow', 'dags', 'pause', 'user_reports_daily')
    print('PASS: queued DAG run executed successfully by the real Airflow scheduler')
    print('All integration checks passed. DAG remains paused; unpause it to enable daily scheduling.')


if __name__ == '__main__':
    main()
