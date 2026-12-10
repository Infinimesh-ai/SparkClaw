-- Ledger retention (docs/store.md, "Ledger retention") ages medicine
-- operation receipts out by the time they were recorded. Rows written before
-- this migration take the migration time, so they stay for a full window.
ALTER TABLE medicine_operation_receipts ADD COLUMN IF NOT EXISTS created_at timestamptz NOT NULL DEFAULT now();
CREATE INDEX IF NOT EXISTS medicine_operation_receipts_created_idx ON medicine_operation_receipts(created_at);
CREATE INDEX IF NOT EXISTS idx_message_receive_records_updated ON message_receive_records(updated_at);
CREATE INDEX IF NOT EXISTS idx_message_delivery_records_updated ON message_delivery_records(updated_at);
CREATE INDEX IF NOT EXISTS idx_channel_inbox_updates_updated ON channel_inbox_updates(updated_at);
