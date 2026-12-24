#!/usr/bin/env python3
"""Installs the Automation Script extension, its MCP server and the mail bridge.

Mail browser work runs as userscripts in the Automation Script extension and is
called by Gateway through the extension's MCP server
(docs/app-cli-retirement-automation-script-migration.md). Artifacts are built by
scripts/build-automation-script-artifacts.sh and pinned in
configs/browser-components.json under "automationScript".

  install-system <ext.tar.gz> <mcp.tar.gz> <token file> <owner>   (root)
  install-user                                                     (owner)
  prepare-profile <profile dir>                                    (owner, browser stopped)
  check                                                            (owner)
"""
import argparse
import hashlib
import io
import json
import os
import pwd
import secrets
import shutil
import stat
import subprocess
import sys
import tarfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
EXTENSION = Path('/opt/sparkclaw/automation-script')
MCP = Path('/opt/sparkclaw/automation-script-mcp')
MANAGED = 'sparkclaw-managed.json'
RECEIPT = 'sparkclaw-receipt.json'
USER_CONFIG = Path(os.environ.get('XDG_CONFIG_HOME', str(Path.home() / '.config'))) / 'sparkclaw/mail-mcp'
UNITS = Path(os.environ.get('XDG_CONFIG_HOME', str(Path.home() / '.config'))) / 'systemd/user'
RUNTIME = Path(os.environ.get('XDG_RUNTIME_DIR', f'/run/user/{os.getuid()}')) / 'sparkclaw/mail-mcp'
MCP_PORT = 5678
ATTACHMENT_PORT = 5679
# No page is opened with the browser: every tab is "on_demand", so the
# extension opens a site only when Gateway asks for it (tab_open) — a mail
# provider when the owner opens its login or an enabled provider is used, X
# when the feed is read, JD and Taobao when a price is looked up. A site the
# owner does not use shows no window and no sign-in page; one that wants a
# sign-in is left open for the owner, and its session is used afterwards.
#
# Sites besides mail whose page scripts Gateway calls: the X 推荐 feed
# (services/gateway/internal/xfeed) reads the owner's signed-in X home; goals
# look product prices up from the JD and Taobao home tabs, whose product
# search scripts open the search pages in the background
# (services/gateway/internal/productsearch).
FEED_SITES = [
    {'origins': ['https://x.com'], 'url': 'https://x.com/home'},
    {'origins': ['https://www.jd.com', 'https://search.jd.com'], 'url': 'https://www.jd.com/'},
    {'origins': ['https://www.taobao.com', 'https://s.taobao.com'], 'url': 'https://www.taobao.com/'},
]


def digest(data):
    return hashlib.sha256(data).hexdigest()


def pins():
    value = json.loads((ROOT / 'configs/browser-components.json').read_text())['automationScript']
    for key in ('source_commit', 'extension', 'mcp'):
        if key not in value:
            raise ValueError('automationScript pin is incomplete')
    return value


def contract():
    value = json.loads((ROOT / 'services/gateway/internal/emailautomation/mail_userscripts.json').read_text())
    return value


def extension_id(path):
    return ''.join(chr(ord('a') + int(c, 16)) for c in digest(str(path).encode())[:32])


def extract(archive, expected, target):
    data = Path(archive).read_bytes()
    if digest(data) != expected:
        raise ValueError(f'{archive}: artifact digest differs from the pin')
    pending = target.with_name(target.name + '.pending')
    if pending.exists():
        shutil.rmtree(pending)
    pending.mkdir(parents=True)
    with tarfile.open(fileobj=io.BytesIO(data), mode='r:gz') as tar:
        for member in tar.getmembers():
            relative = Path(member.name)
            if relative.is_absolute() or '..' in relative.parts or not member.isfile():
                raise ValueError('unsafe artifact entry: ' + member.name)
        tar.extractall(pending, filter='data')
    for path in [pending, *pending.rglob('*')]:
        os.chown(path, 0, 0)
        path.chmod(0o755 if path.is_dir() else 0o644)
    return pending


def replace(pending, target):
    previous = target.with_name(target.name + '.previous')
    if target.exists():
        if previous.exists():
            shutil.rmtree(previous)
        target.rename(previous)
    pending.rename(target)


def managed_file(token):
    spec = contract()
    origins, tabs = [], []
    for provider in spec['providers']:
        origins += provider['origins']
        tabs.append({'url': provider['login_url'], 'open': 'on_demand'})
    for site in FEED_SITES:
        origins += site['origins']
        tabs.append({'url': site['url'], 'open': 'on_demand'})
    return {'schema_version': 1, 'mcp': {'port': MCP_PORT, 'token': token}, 'grant_origins': origins, 'tabs': tabs}


def read_token(path):
    info = os.lstat(path)
    if not stat.S_ISREG(info.st_mode) or stat.S_IMODE(info.st_mode) & 0o077:
        raise ValueError('mail MCP token file must be a private regular file')
    token = Path(path).read_text().strip()
    if not token or len(token) < 32 or any(c not in '0123456789abcdefABCDEF_-' and not c.isalnum() for c in token):
        raise ValueError('mail MCP token file is malformed')
    return token


def install_system(extension_archive, mcp_archive, token_file, owner):
    if os.geteuid() != 0:
        raise SystemExit('install-system must run as root')
    pin = pins()
    token = read_token(token_file)
    group = pwd.getpwnam(owner).pw_gid
    Path('/opt/sparkclaw').mkdir(mode=0o755, exist_ok=True)
    extension = extract(extension_archive, pin['extension']['sha256'], EXTENSION)
    manifest = json.loads((extension / 'manifest.json').read_text())
    if manifest.get('manifest_version') != 3 or 'downloads' not in manifest.get('permissions', []):
        raise ValueError('extension artifact is not the managed MV3 build')
    files = {str(p.relative_to(extension)): digest(p.read_bytes()) for p in extension.rglob('*') if p.is_file()}
    # Chrome keeps the registered service worker script of an unpacked
    # extension, so changed worker code must come under a new script name.
    worker = manifest.get('background', {}).get('service_worker', '')
    installed = EXTENSION / 'manifest.json'
    if installed.exists():
        previous = json.loads(installed.read_text()).get('background', {}).get('service_worker', '')
        if previous == worker and (EXTENSION / worker).is_file() and digest((EXTENSION / worker).read_bytes()) != files.get(worker):
            shutil.rmtree(extension)
            raise ValueError(f'extension artifact changes {worker} under the installed name; rebuild it with the artifact script')
    # The token is readable by the browser owner only.
    managed = extension / MANAGED
    managed.write_text(json.dumps(managed_file(token), indent=2) + '\n')
    os.chown(managed, 0, group)
    managed.chmod(0o640)
    receipt = {'schema_version': 1, 'source_commit': pin['source_commit'], 'extension_sha256': pin['extension']['sha256'],
               'mcp_sha256': pin['mcp']['sha256'], 'files': files, 'managed_sha256': digest(managed.read_bytes())}
    (extension / RECEIPT).write_text(json.dumps(receipt, sort_keys=True))
    (extension / RECEIPT).chmod(0o644)
    server = extract(mcp_archive, pin['mcp']['sha256'], MCP)
    if not (server / 'cli.mjs').is_file():
        raise ValueError('MCP artifact has no cli.mjs')
    replace(extension, EXTENSION)
    replace(server, MCP)
    print('Installed Automation Script', pin['source_commit'][:12], 'extension', extension_id(EXTENSION))


def unit(name, description, command, environment=None, after=()):
    lines = ['[Unit]', f'Description={description}', 'After=' + ' '.join(['graphical-session.target', *after]), 'PartOf=graphical-session.target', '',
             '[Service]', 'Type=simple', f'ExecStart={command}', 'Restart=on-failure', 'RestartSec=3', 'UMask=0077']
    if environment:
        lines.append(f'EnvironmentFile={environment}')
    lines += ['', '[Install]', 'WantedBy=graphical-session.target', '']
    path = UNITS / name
    path.write_text('\n'.join(lines))
    path.chmod(0o644)


def install_user():
    USER_CONFIG.mkdir(parents=True, mode=0o700, exist_ok=True)
    token = USER_CONFIG / 'token'
    if not token.exists():
        token.write_text(secrets.token_urlsafe(32) + '\n')
    token.chmod(0o600)
    env = USER_CONFIG / 'mcp.env'
    env.write_text(f'AUTOMATION_SCRIPT_MCP_TOKEN={read_token(token)}\nAUTOMATION_SCRIPT_MCP_QUIET=1\n')
    env.chmod(0o600)
    node = shutil.which('node')
    if not node:
        raise ValueError('node is required for the MCP server')
    version = subprocess.run([node, '--version'], check=True, capture_output=True, text=True).stdout.strip()
    if int(version.lstrip('v').split('.')[0]) < 24:
        raise ValueError('the MCP server needs Node 24 or later')
    UNITS.mkdir(parents=True, exist_ok=True)
    unit('sparkclaw-mail-mcp.service', 'SparkClaw mail Automation Script MCP server',
         f'{node} {MCP}/cli.mjs --http --port {MCP_PORT}', environment=env)
    bridge = ROOT / 'scripts/mail_mcp_bridge.py'
    unit('sparkclaw-mail-bridge.service', 'SparkClaw mail MCP bridge for the Gateway container',
         f'/usr/bin/python3 {bridge} --runtime {RUNTIME} --mcp-port {MCP_PORT} --attachment-port {ATTACHMENT_PORT}',
         after=('sparkclaw-mail-mcp.service',))
    subprocess.run(['systemctl', '--user', 'daemon-reload'], check=True)
    print('Installed mail MCP user units; token at', token)


def prepare_profile(profile):
    default = profile / 'Default'
    default.mkdir(parents=True, exist_ok=True)
    pref = default / 'Preferences'
    value = json.loads(pref.read_text()) if pref.exists() else {}
    settings = value.setdefault('extensions', {}).setdefault('settings', {})
    settings.setdefault(extension_id(EXTENSION), {})['user_scripts_enabled'] = True
    temp = pref.with_suffix('.tmp')
    temp.write_text(json.dumps(value))
    temp.chmod(0o600)
    temp.replace(pref)
    print('Prepared Automation Script user scripts for', extension_id(EXTENSION))


def check():
    pin = pins()
    receipt = json.loads((EXTENSION / RECEIPT).read_text())
    if receipt['source_commit'] != pin['source_commit'] or receipt['extension_sha256'] != pin['extension']['sha256'] or receipt['mcp_sha256'] != pin['mcp']['sha256']:
        raise ValueError('installed Automation Script differs from the pin')
    for relative, expected in receipt['files'].items():
        if digest((EXTENSION / relative).read_bytes()) != expected:
            raise ValueError('installed extension file changed: ' + relative)
    managed = json.loads((EXTENSION / MANAGED).read_text())
    if managed['mcp']['token'] != read_token(USER_CONFIG / 'token'):
        raise ValueError('extension managed token differs from the MCP server token')
    if managed['grant_origins'] != managed_file('x' * 32)['grant_origins']:
        raise ValueError('extension managed origins differ from the userscript contract')
    if managed.get('tabs') != managed_file('x' * 32)['tabs']:
        raise ValueError('extension managed tabs differ from the on-demand configuration; run install-system again')
    for name in ('sparkclaw-mail-mcp.service', 'sparkclaw-mail-bridge.service'):
        if subprocess.run(['systemctl', '--user', 'is-active', '--quiet', name]).returncode != 0:
            raise ValueError(name + ' is not active')
    print('Automation Script', pin['source_commit'][:12], 'and mail MCP units are current')


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest='action', required=True)
    system = sub.add_parser('install-system')
    system.add_argument('extension', type=Path)
    system.add_argument('mcp', type=Path)
    system.add_argument('token', type=Path)
    system.add_argument('owner')
    sub.add_parser('install-user')
    profile = sub.add_parser('prepare-profile')
    profile.add_argument('profile', type=Path)
    sub.add_parser('check')
    args = parser.parse_args()
    if args.action == 'install-system':
        install_system(args.extension, args.mcp, args.token, args.owner)
    elif args.action == 'install-user':
        install_user()
    elif args.action == 'prepare-profile':
        prepare_profile(args.profile)
    else:
        check()


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, KeyError) as error:
        print('mail MCP setup failed:', error, file=sys.stderr)
        sys.exit(1)
