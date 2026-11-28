"""Validate draw.io references, realm policy and repository hygiene."""
import json
import subprocess
import xml.etree.ElementTree as E
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
diagram_path = ROOT / 'docs/architecture'
for name in ['task1-sso.drawio', 'task2-reports.drawio']:
    root = E.parse(diagram_path / name).getroot()
    pages = root.findall('diagram')
    assert len(pages) == 1, f'Expected one final diagram: {name}'
    for page in pages:
        nodes = page.find('mxGraphModel/root')
        ids = [node.get('id') for node in nodes]
        assert None not in ids and len(ids) == len(set(ids)), f'Duplicate IDs: {name}'
        for cell in page.iter('mxCell'):
            for attr in ['parent', 'source', 'target']:
                if cell.get(attr):
                    assert cell.get(attr) in ids, (name, attr, cell.get(attr))
    print('PASS:', name, 'XML and references')
realm = json.loads((ROOT / 'keycloak/realm-export.json').read_text())
client = next(c for c in realm['clients'] if c['clientId'] == 'reports-frontend')
assert client['publicClient'] and client['standardFlowEnabled']
assert 'basic' in client['defaultClientScopes']
assert not client['implicitFlowEnabled'] and not client['directAccessGrantsEnabled']
assert client['attributes']['pkce.code.challenge.method'] == 'S256'
assert client['redirectUris'] == ['http://localhost:3000/']
assert all(not u.get('credentials') for u in realm['users'])
assert all('secret' not in c for c in realm['clients'])
files = subprocess.check_output(['git', 'ls-files', '--cached', '--others', '--exclude-standard'],
                                cwd=ROOT, text=True).splitlines()
secrets = []
if (ROOT / '.env').exists():
    secrets = [line.split('=', 1)[1] for line in (ROOT / '.env').read_text().splitlines()
               if '=' in line and not line.startswith('#')
               and not line.startswith('COMPOSE_PROJECT_NAME=') and len(line.split('=', 1)[1]) > 15]
for file in files:
    if not (ROOT / file).exists():
        continue
    assert not any(part in {'.local', '.runtime', 'node_modules', '__pycache__', '.venv'}
                   for part in Path(file).parts), file
    assert Path(file).name != '.env', file
    if (ROOT / file).is_file():
        contents = (ROOT / file).read_text(errors='ignore')
        assert not any(secret in contents for secret in secrets), file
print('PASS: realm policy and no runtime files/secrets in candidate Git paths')
