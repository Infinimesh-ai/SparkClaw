#!/usr/bin/env bash
# Builds the pinned Automation Script extension and MCP server artifacts from a
# checkout of the SparkClaw fork. Output: two deterministic .tar.gz files and
# their SHA-256, to be recorded in configs/browser-components.json.
set -Eeuo pipefail
umask 022
source_dir="${1:?usage: build-automation-script-artifacts.sh <automation-script checkout> <output dir>}"
out="${2:?usage: build-automation-script-artifacts.sh <automation-script checkout> <output dir>}"
commit="$(git -C "$source_dir" rev-parse HEAD)"
[[ -z "$(git -C "$source_dir" status --porcelain --untracked-files=no)" ]] || { echo 'automation-script checkout has uncommitted changes' >&2; exit 1; }
work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT
git -C "$source_dir" archive "$commit" | tar -x -C "$work"
(cd "$work" && pnpm install --frozen-lockfile >/dev/null && pnpm run build:mv3 >/dev/null)
(cd "$work/mcp" && npm ci --omit=dev --ignore-scripts >/dev/null)
# Chrome keeps the registered service worker script of an unpacked extension
# across version changes; a per-commit script name forces a new registration.
python3 - "$work/dist-mv3" "${commit:0:12}" <<'PY'
import json, os, sys
root, rev = sys.argv[1], sys.argv[2]
manifest = os.path.join(root, 'manifest.json')
value = json.load(open(manifest))
if value['background'].get('service_worker') != 'sw.js':
    raise SystemExit('unexpected service worker in the extension manifest')
os.rename(os.path.join(root, 'sw.js'), os.path.join(root, f'sw-{rev}.js'))
value['background']['service_worker'] = f'sw-{rev}.js'
with open(manifest, 'w') as out:
    json.dump(value, out, indent=2)
    out.write('\n')
PY
mkdir -p "$out"
pack() { # <dir> <archive>
  python3 - "$1" "$2" <<'PY'
import gzip, os, sys, tarfile
root, archive = sys.argv[1], sys.argv[2]
with open(archive, 'wb') as raw, gzip.GzipFile(fileobj=raw, mode='wb', mtime=0) as gz, tarfile.open(fileobj=gz, mode='w', format=tarfile.PAX_FORMAT) as tar:
    for base, dirs, files in os.walk(root):
        dirs.sort()
        for name in sorted(files):
            path = os.path.join(base, name)
            if os.path.islink(path):
                raise SystemExit('symlink in artifact: ' + path)
            info = tar.gettarinfo(path, os.path.relpath(path, root))
            info.uid = info.gid = 0
            info.uname = info.gname = ''
            info.mtime = 0
            info.mode = 0o644
            with open(path, 'rb') as data:
                tar.addfile(info, data)
PY
}
pack "$work/dist-mv3" "$out/automation-script-extension-${commit:0:12}.tar.gz"
rm -rf "$work/mcp/test" "$work/mcp/node_modules/.bin" "$work/mcp/node_modules/.package-lock.json"
pack "$work/mcp" "$out/automation-script-mcp-${commit:0:12}.tar.gz"
cd "$out"
shasum -a 256 "automation-script-extension-${commit:0:12}.tar.gz" "automation-script-mcp-${commit:0:12}.tar.gz"
echo "source_commit $commit"
