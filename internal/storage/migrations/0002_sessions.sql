-- Schema 2: debugging sessions as recorded (#81).
--
-- A session is one Execute (kind 'run') or one Execute with debugging (kind 'debug'). It keeps
-- its SQL (unless the "store SQL text" setting is off), and artifacts: the diagnosis (findings,
-- evidence, probes and their results) and the query structure with its row counts, exactly as
-- they were, so reopening a session recomputes nothing.

ALTER TABLE sessions ADD COLUMN kind TEXT NOT NULL DEFAULT 'run';
ALTER TABLE sessions ADD COLUMN note TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN sql_text TEXT;
ALTER TABLE sessions ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
-- How many findings the session's diagnosis has, for the history list.
ALTER TABLE sessions ADD COLUMN findings INTEGER NOT NULL DEFAULT 0;

-- The execution policy and limits the run used, its server messages and its result sets'
-- shapes (column names and row counts, never rows).
ALTER TABLE runs ADD COLUMN policy_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE runs ADD COLUMN messages_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE runs ADD COLUMN result_sets_json TEXT NOT NULL DEFAULT '[]';

-- The batch (0-based) each plan document came from, to link it to the SQL again.
ALTER TABLE plans ADD COLUMN batch INTEGER NOT NULL DEFAULT 0;

CREATE TABLE session_artifacts (
    session_id TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    json       TEXT NOT NULL,
    PRIMARY KEY (session_id, kind)
);
