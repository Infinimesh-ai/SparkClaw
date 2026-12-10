-- Retire the ISCP onboarding receipts. Local ISCP pairing is removed (D7):
-- devices join through the console only, so nothing writes or reads
-- iscp_onboardings any more. The rows were non-secret receipts of issued
-- pairing tickets and are not migrated.

DROP INDEX IF EXISTS iscp_onboardings_owner_created_idx;
DROP TABLE IF EXISTS iscp_onboardings;
