-- 目标 version 4 (JingSi docs/goals-design.md 5.8): no kinds; requirements
-- confirmed at setup; watch items, asks and decisions, digests. Like 0026,
-- nothing here references sessions or runs.

-- kind is kept for old phones but no longer written: new goals store ''.
ALTER TABLE goals DROP CONSTRAINT IF EXISTS goals_kind_check;
ALTER TABLE goals ADD CONSTRAINT goals_kind_check CHECK (kind IN ('', 'track', 'plan'));

ALTER TABLE goals ADD COLUMN IF NOT EXISTS done_criteria text NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN IF NOT EXISTS boundaries jsonb NOT NULL DEFAULT '[]';
ALTER TABLE goals ADD COLUMN IF NOT EXISTS cadence jsonb NOT NULL DEFAULT '{}';
ALTER TABLE goals ADD COLUMN IF NOT EXISTS report_style text NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN IF NOT EXISTS plan jsonb NOT NULL DEFAULT '{"stages":[],"current_actions":[]}';
ALTER TABLE goals ADD COLUMN IF NOT EXISTS unread_digest_id text NOT NULL DEFAULT '';
ALTER TABLE goals ADD COLUMN IF NOT EXISTS last_review_seq bigint NOT NULL DEFAULT 0;

-- The rule part of the old-goal migration: the daily time becomes a daily
-- cadence. Watch items, done criteria and boundaries are split by the goal
-- workflow at the goal's next run (flags.v4_migrated).
UPDATE goals SET cadence = jsonb_build_object('kind', 'daily', 'time', daily_time)
 WHERE cadence = '{}'::jsonb AND daily_time ~ '^([01][0-9]|2[0-3]):[0-5][0-9]$';

ALTER TABLE goal_records DROP CONSTRAINT IF EXISTS goal_records_trigger_check;
ALTER TABLE goal_records ADD CONSTRAINT goal_records_trigger_check
 CHECK (trigger IN ('schedule','manual','discuss','edit','setup','main_chat','review','answer'));
ALTER TABLE goal_records DROP CONSTRAINT IF EXISTS goal_records_outcome_check;
ALTER TABLE goal_records ADD CONSTRAINT goal_records_outcome_check
 CHECK (outcome IN ('changed','unchanged','focus','needs_input','adjusted','quota','failed','done','digest','awaiting','missed'));
ALTER TABLE goal_records ADD COLUMN IF NOT EXISTS provenance jsonb NOT NULL DEFAULT '[]';
ALTER TABLE goal_records ADD COLUMN IF NOT EXISTS completed_at timestamptz;

ALTER TABLE goal_notes ADD COLUMN IF NOT EXISTS kind text NOT NULL DEFAULT 'fact';
ALTER TABLE goal_notes DROP CONSTRAINT IF EXISTS goal_notes_kind_check;
ALTER TABLE goal_notes ADD CONSTRAINT goal_notes_kind_check CHECK (kind IN ('fact','preference','decision','unverified'));
ALTER TABLE goal_notes ADD COLUMN IF NOT EXISTS superseded_by text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS goal_watch_items (
 id text PRIMARY KEY,
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 position integer NOT NULL DEFAULT 0,
 name text NOT NULL,
 need text NOT NULL DEFAULT '',
 source text NOT NULL CHECK (source IN ('external','user','derived')),
 source_id text NOT NULL DEFAULT '',
 freshness text NOT NULL DEFAULT '',
 value jsonb NOT NULL DEFAULT '""',
 value_at timestamptz,
 provenance jsonb NOT NULL DEFAULT '[]',
 target jsonb,
 focus_rule text NOT NULL DEFAULT '',
 removed_at timestamptz
);
CREATE INDEX IF NOT EXISTS goal_watch_items_goal_idx ON goal_watch_items (goal_id, position);

CREATE TABLE IF NOT EXISTS goal_questions (
 id text PRIMARY KEY,
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK (kind IN ('ask','decide')),
 text text NOT NULL,
 options jsonb NOT NULL DEFAULT '[]',
 item_id text NOT NULL DEFAULT '',
 record_id text NOT NULL DEFAULT '',
 origin text NOT NULL DEFAULT 'update' CHECK (origin IN ('update','review')),
 proposal jsonb,
 state text NOT NULL CHECK (state IN ('open','answered','expired','dismissed')),
 answer text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,
 closed_at timestamptz
);
CREATE INDEX IF NOT EXISTS goal_questions_goal_idx ON goal_questions (goal_id, state, created_at);
-- At most one open ask per user watch item (design 4.13).
CREATE UNIQUE INDEX IF NOT EXISTS goal_questions_open_ask_idx ON goal_questions (item_id) WHERE kind = 'ask' AND state = 'open';

CREATE TABLE IF NOT EXISTS goal_digests (
 id text PRIMARY KEY,
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 record_id text NOT NULL,
 from_seq bigint NOT NULL,
 to_seq bigint NOT NULL,
 period_from text NOT NULL DEFAULT '',
 period_to text NOT NULL DEFAULT '',
 summary text NOT NULL,
 progress text NOT NULL DEFAULT '',
 patterns jsonb NOT NULL DEFAULT '[]',
 body text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS goal_digests_goal_idx ON goal_digests (goal_id, to_seq DESC);
