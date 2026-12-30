#!/usr/bin/env python3
"""The product browser uses the pinned Bridge and, once installed, the managed
Automation Script extension that runs the mail and AI conversation userscripts.

Google Chrome ignores --load-extension, so the owner loads both folders once in
chrome://extensions; the profile keeps them. With a profile argument this checks
that the profile has exactly these folders loaded and enabled."""
import json
from pathlib import Path
import sys

AUTOMATION_SCRIPT = Path('/opt/sparkclaw/automation-script')


def extension_paths(config_path: Path, bridge: str) -> str:
    paths = [bridge]
    if AUTOMATION_SCRIPT.exists():
        if AUTOMATION_SCRIPT.is_symlink() or AUTOMATION_SCRIPT.stat().st_uid != 0 or not (AUTOMATION_SCRIPT / 'manifest.json').is_file():
            raise ValueError('managed Automation Script installation is unsafe')
        paths.append(str(AUTOMATION_SCRIPT))
    return ','.join(paths)


def missing_extensions(profile: Path, paths: str) -> list[str]:
    loaded = set()
    for name in ('Preferences', 'Secure Preferences'):
        source = profile / 'Default' / name
        if source.is_file():
            settings = json.loads(source.read_text(encoding='utf-8')).get('extensions', {}).get('settings', {})
            # Location 4 is an unpacked folder that the owner loaded.
            loaded |= {item.get('path') for item in settings.values()
                       if item.get('location') == 4 and not item.get('disable_reasons')}
    return [path for path in paths.split(',') if path not in loaded]


if __name__ == '__main__':
    required = extension_paths(Path(sys.argv[1]), sys.argv[2])
    if len(sys.argv) > 3:
        missing = missing_extensions(Path(sys.argv[3]), required)
        if missing:
            raise SystemExit('open chrome://extensions in SparkClaw Browser, turn on Developer mode and use '
                             'Load unpacked for: ' + ', '.join(missing))
    print(required)
