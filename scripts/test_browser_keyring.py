from pathlib import Path
import sys
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))
from browser_keyring import carry_over


class BrowserKeyringTest(unittest.TestCase):
    def run_with(self, items):
        return carry_over(items.get, lambda name, label, key: items.__setitem__(name, key)), items

    def test_copies_the_chromium_key_once(self):
        self.assertEqual(self.run_with({'chromium': 'k'}), ('copied', {'chromium': 'k', 'chrome': 'k'}))

    def test_never_replaces_a_chrome_key(self):
        self.assertEqual(self.run_with({'chromium': 'k', 'chrome': 'own'}), ('present', {'chromium': 'k', 'chrome': 'own'}))

    def test_new_host_needs_nothing(self):
        self.assertEqual(self.run_with({}), ('not-needed', {}))

    def test_a_lost_write_fails(self):
        with self.assertRaises(ValueError):
            carry_over({'chromium': 'k'}.get, lambda *_: None)


if __name__ == '__main__':
    unittest.main()
