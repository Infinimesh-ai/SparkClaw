#!/usr/bin/env python3
"""Keep the sign-ins of a profile that Chromium or Chrome for Testing wrote.

Both encrypt cookies with the login keyring item of application "chromium";
Google Chrome looks for application "chrome". Copy the item once, inside the
owner's keyring, before Google Chrome first opens the profile. The key is never
printed or written anywhere else, and an existing Chrome item is not replaced.
"""
import sys

SCHEMA = 'chrome_libsecret_os_crypt_password_v2'


def carry_over(lookup, store):
    if lookup('chrome') is not None:
        return 'present'
    key = lookup('chromium')
    if key is None:
        return 'not-needed'
    store('chrome', 'Chrome Safe Storage', key)
    if lookup('chrome') != key:
        raise ValueError('the login keyring did not keep the Chrome item')
    return 'copied'


def main():
    try:
        import gi
        gi.require_version('Secret', '1')
        from gi.repository import Secret
    except (ImportError, ValueError):
        raise SystemExit('python3-gi and gir1.2-secret-1 are required to keep the browser sign-ins')
    schema = Secret.Schema.new(SCHEMA, Secret.SchemaFlags.NONE, {'application': Secret.SchemaAttributeType.STRING})
    print(carry_over(
        lambda name: Secret.password_lookup_sync(schema, {'application': name}, None),
        lambda name, label, key: Secret.password_store_sync(
            schema, {'application': name}, Secret.COLLECTION_DEFAULT, label, key, None)))


if __name__ == '__main__':
    sys.exit(main())
