-- Retire the local pairing codes. POST /api/pairing/start and
-- POST /api/pairing/claim are removed (D7): devices join through the console
-- and the desktop client is provisioned at install time, so nothing writes or
-- reads pairing_codes any more. Codes lived five minutes and only their hashes
-- were stored; clients they created stay in clients and keep working.

DROP INDEX IF EXISTS idx_pairing_codes_status_expires;
DROP TABLE IF EXISTS pairing_codes;
