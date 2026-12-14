-- A browser handoff records why it asks the owner (reason: login, captcha,
-- sensitive_field, irreversible_action, owner_decision) and which control or
-- question (detail, never a filled value). Without the columns the store
-- dropped both, so a reloaded handoff read as a sign-in: a re-asked approval
-- box said "请在浏览器中登录" for a payment button. Existing handoffs keep ''
-- (a sign-in), as before reasons existed.

ALTER TABLE browser_login_blocks ADD COLUMN IF NOT EXISTS reason text NOT NULL DEFAULT '';
ALTER TABLE browser_login_blocks ADD COLUMN IF NOT EXISTS detail text NOT NULL DEFAULT '';
