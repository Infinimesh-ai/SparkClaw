from pathlib import Path
import json
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parent))
from browser_extensions import extension_paths, missing_extensions


class BrowserExtensionsTest(unittest.TestCase):
    def test_bridge_alone_before_automation_script_is_installed(self):
        with patch.object(Path, 'exists', return_value=False):
            self.assertEqual(extension_paths(Path('/new-user/browser.json'), '/bridge'), '/bridge')

    def test_installed_automation_script_is_loaded_when_root_owned(self):
        with patch.object(Path, 'is_symlink', return_value=False), \
             patch.object(Path, 'stat') as info, patch.object(Path, 'is_file', return_value=True), \
             patch.object(Path, 'exists', return_value=True):
            info.return_value.st_uid = 0
            self.assertEqual(extension_paths(Path('/browser.json'), '/bridge'), '/bridge,/opt/sparkclaw/automation-script')
            info.return_value.st_uid = 1000
            with self.assertRaises(ValueError):
                extension_paths(Path('/browser.json'), '/bridge')

    def test_symlinked_or_incomplete_automation_script_fails_closed(self):
        with patch.object(Path, 'exists', return_value=True), patch.object(Path, 'is_symlink', return_value=True):
            with self.assertRaises(ValueError):
                extension_paths(Path('/browser.json'), '/bridge')
        with patch.object(Path, 'exists', return_value=True), patch.object(Path, 'is_symlink', return_value=False), \
             patch.object(Path, 'stat') as info, patch.object(Path, 'is_file', return_value=False):
            info.return_value.st_uid = 0
            with self.assertRaises(ValueError):
                extension_paths(Path('/browser.json'), '/bridge')


    def test_profile_must_have_each_folder_loaded_and_enabled(self):
        with tempfile.TemporaryDirectory() as folder:
            profile = Path(folder)
            self.assertEqual(missing_extensions(profile, '/bridge,/script'), ['/bridge', '/script'])
            (profile / 'Default').mkdir()
            settings = {'a': {'location': 4, 'path': '/bridge', 'disable_reasons': []},
                        'b': {'location': 8, 'path': '/script'}}
            source = profile / 'Default' / 'Preferences'
            source.write_text(json.dumps({'extensions': {'settings': settings}}))
            self.assertEqual(missing_extensions(profile, '/bridge,/script'), ['/script'])
            settings['b']['location'] = 4
            settings['a']['disable_reasons'] = [1]
            source.write_text(json.dumps({'extensions': {'settings': settings}}))
            self.assertEqual(missing_extensions(profile, '/bridge,/script'), ['/bridge'])


if __name__ == '__main__':
    unittest.main()
