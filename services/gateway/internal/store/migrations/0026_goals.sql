-- 目标 (Goals): JingSi docs/goals-design.md 5.6. Goal tables keep session
-- and run ids as text only; nothing cascades from sessions or runs.
CREATE TABLE IF NOT EXISTS goals (
 id text PRIMARY KEY,
 owner_id text NOT NULL,
 workspace text NOT NULL DEFAULT '',
 created_device_id text NOT NULL DEFAULT '',
 device_id text NOT NULL DEFAULT '',
 kind text NOT NULL CHECK (kind IN ('track','plan')),
 category text NOT NULL CHECK (category IN ('health','sport','finance','news','study','life','other')),
 title text NOT NULL,
 brief text NOT NULL,
 state text NOT NULL CHECK (state IN ('setting_up','active','paused','done','deleted')),
 daily_time text NOT NULL,
 timezone text NOT NULL DEFAULT '',
 language text NOT NULL DEFAULT '',
 reminder_id text NOT NULL DEFAULT '',
 focus_rules jsonb NOT NULL DEFAULT '[]',
 status jsonb NOT NULL DEFAULT '{}',
 flags jsonb NOT NULL DEFAULT '{}',
 current_session_id text NOT NULL DEFAULT '',
 unread_record_id text NOT NULL DEFAULT '',
 parent_id text NOT NULL DEFAULT '',
 revision bigint NOT NULL CHECK (revision > 0),
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 completed_at timestamptz,
 deleted_at timestamptz
);
CREATE INDEX IF NOT EXISTS goals_owner_idx ON goals (owner_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS goal_records (
 id text PRIMARY KEY,
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 seq bigint NOT NULL CHECK (seq > 0),
 trigger text NOT NULL CHECK (trigger IN ('schedule','manual','discuss','edit','setup','main_chat')),
 outcome text NOT NULL CHECK (outcome IN ('changed','unchanged','focus','needs_input','adjusted','quota','failed','done')),
 headline text NOT NULL,
 summary text NOT NULL DEFAULT '',
 body text NOT NULL DEFAULT '',
 metrics jsonb NOT NULL DEFAULT '[]',
 object_ids jsonb NOT NULL DEFAULT '[]',
 session_id text NOT NULL DEFAULT '',
 run_id text NOT NULL DEFAULT '',
 error text NOT NULL DEFAULT '',
 started_at timestamptz NOT NULL,
 finished_at timestamptz NOT NULL,
 UNIQUE (goal_id, seq)
);

CREATE TABLE IF NOT EXISTS goal_notes (
 id text PRIMARY KEY,
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 text text NOT NULL,
 source text NOT NULL CHECK (source IN ('user','workflow')),
 session_id text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 deleted_at timestamptz
);
CREATE INDEX IF NOT EXISTS goal_notes_goal_idx ON goal_notes (goal_id, created_at);

CREATE TABLE IF NOT EXISTS goal_objects (
 id text PRIMARY KEY,
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 title text NOT NULL,
 kind text NOT NULL DEFAULT '',
 path text NOT NULL,
 source_object_id text NOT NULL DEFAULT '',
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL
);
CREATE INDEX IF NOT EXISTS goal_objects_goal_idx ON goal_objects (goal_id, created_at);

CREATE TABLE IF NOT EXISTS goal_sessions (
 goal_id text NOT NULL REFERENCES goals(id) ON DELETE CASCADE,
 session_id text NOT NULL,
 state text NOT NULL CHECK (state IN ('current','noting','archived','deleted')),
 noted_seq bigint NOT NULL DEFAULT 0,
 cards jsonb NOT NULL DEFAULT '[]',
 created_at timestamptz NOT NULL,
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (goal_id, session_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS goal_sessions_session_idx ON goal_sessions (session_id);
