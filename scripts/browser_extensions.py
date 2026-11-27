#!/usr/bin/env python3
"""The product browser loads the pinned Bridge, managed Tampermonkey and, once
installed, the managed Automation Script extension that runs mail userscripts."""
import json
from pathlib import Path
import sys

AUTOMATION_SCRIPT = Path('/opt/sparkclaw/automation-script')


def extension_paths(config_path: Path, bridge: str) -> str:
    receipt = json.loads(Path('/opt/sparkclaw/browser-components/receipt.json').read_text())
    extension = Path(receipt['manifest']['tampermonkey']['path'])
    if extension != Path('/opt/sparkclaw/tampermonkey') or extension.is_symlink() or extension.stat().st_uid != 0:
        raise ValueError('managed Tampermonkey installation is missing or unsafe')
    if not (extension / 'manifest.json').is_file():
        raise ValueError('managed Tampermonkey manifest is missing')
    paths = [bridge, str(extension)]
    if AUTOMATION_SCRIPT.exists():
        if AUTOMATION_SCRIPT.is_symlink() or AUTOMATION_SCRIPT.stat().st_uid != 0 or not (AUTOMATION_SCRIPT / 'manifest.json').is_file():
            raise ValueError('managed Automation Script installation is unsafe')
        paths.append(str(AUTOMATION_SCRIPT))
    return ','.join(paths)


if __name__ == '__main__':
    print(extension_paths(Path(sys.argv[1]), sys.argv[2]))
