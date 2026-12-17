-- An external goal watch item can be fetched from the owner's synchronized
-- mail (by keywords) or from the JD and Taobao product search scripts (a
-- product's price), not only from Info search. source_spec holds the channel
-- and those details; NULL means search, as every existing item.

ALTER TABLE goal_watch_items ADD COLUMN IF NOT EXISTS source_spec jsonb;
