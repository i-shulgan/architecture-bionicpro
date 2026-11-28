"""Generate ignored local development secrets; never overwrite existing configuration."""
import base64
import json
import os
from pathlib import Path
import secrets

ROOT = Path(__file__).resolve().parents[1]
os.umask(0o077)
env_path = ROOT / '.env'
if not env_path.exists():
    template = (ROOT / '.env.example').read_text()
    lines = []
    for line in template.splitlines():
        if '=GENERATE_ME' in line:
            key = line.split('=')[0]
            value = (base64.urlsafe_b64encode(secrets.token_bytes(32)).decode()
                     if key == 'AIRFLOW_FERNET_KEY' else secrets.token_hex(24))
            line = f'{key}={value}'
        lines.append(line)
    env_path.write_text('\n'.join(lines) + '\n')
env_path.chmod(0o600)
env = dict(line.split('=', 1) for line in env_path.read_text().splitlines()
           if line and not line.startswith('#'))
if any(value == 'GENERATE_ME' for value in env.values()):
    raise SystemExit('Remove placeholder .env and rerun, or fill all values yourself.')
runtime = ROOT / '.runtime'
runtime.mkdir(exist_ok=True)
runtime.chmod(0o700)
realm = json.loads((ROOT / 'keycloak/realm-export.json').read_text())
for user in realm['users']:
    user['credentials'] = [{'type': 'password', 'value': env['DEMO_USER_PASSWORD'],
                            'temporary': False}]
(runtime / 'realm-export.json').write_text(json.dumps(realm, indent=2) + '\n')
(runtime / 'realm-export.json').chmod(0o644)  # Parent directory remains private (0700).
print('Local .env and .runtime/realm-export.json ready; credentials were not printed.')
