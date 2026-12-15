#!/usr/bin/env python3
"""The product browser loads the pinned Bridge and, once installed, the managed
Automation Script extension that runs the mail and AI conversation userscripts."""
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


if __name__ == '__main__':
    print(extension_paths(Path(sys.argv[1]), sys.argv[2]))
