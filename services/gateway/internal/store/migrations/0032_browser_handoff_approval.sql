-- A browser handoff that asks through the approval box records the approval
-- it waits on. Without the column the store dropped the link, so deciding the
-- box (已完成 / 取消) never reached the paused run. Existing handoffs keep ''
-- (no approval box) and behave as before.

ALTER TABLE browser_login_blocks ADD COLUMN IF NOT EXISTS approval_id text NOT NULL DEFAULT '';
