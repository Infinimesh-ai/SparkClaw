-- Clarifications are answered on an owner form card; messages no longer
-- carry a signed clarification record.
ALTER TABLE messages DROP COLUMN clarification;
