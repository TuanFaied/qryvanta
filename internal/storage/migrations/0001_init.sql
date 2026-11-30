-- Schema 1: debugging sessions and their runs (architecture D7).
--
-- Times are Unix milliseconds (UTC). Result rows are not stored, except result samples when
-- the user enables them (Settings > History). Passwords and connection strings never are.

CREATE TABLE sessions (
    id              TEXT PRIMARY KEY,
    started_at      INTEGER NOT NULL,
    title           TEXT NOT NULL DEFAULT '',
    connection_id   TEXT NOT NULL DEFAULT '',
    connection_name TEXT NOT NULL DEFAULT '',
    database_name   TEXT NOT NULL DEFAULT ''
);

CREATE INDEX sessions_started_at ON sessions (started_at);

CREATE TABLE runs (
    id              TEXT PRIMARY KEY,
    session_id      TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    started_at      INTEGER NOT NULL,
    finished_at     INTEGER NOT NULL,
    connection_id   TEXT NOT NULL DEFAULT '',
    connection_name TEXT NOT NULL DEFAULT '',
    database_name   TEXT NOT NULL DEFAULT '',
    -- NULL when the "store SQL text" setting is off.
    sql_text        TEXT,
    outcome         TEXT NOT NULL DEFAULT '',
    error           TEXT NOT NULL DEFAULT '',
    elapsed_ms      INTEGER NOT NULL DEFAULT 0,
    row_count       INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX runs_session ON runs (session_id, started_at);

CREATE TABLE findings (
    run_id         TEXT NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    seq            INTEGER NOT NULL,
    rule_id        TEXT NOT NULL,
    severity       TEXT NOT NULL,
    classification TEXT NOT NULL,
    title          TEXT NOT NULL,
    -- The finding as JSON (explanation, evidence, correction); NULL without SQL text.
    detail_json    TEXT,
    PRIMARY KEY (run_id, seq)
);

CREATE TABLE probes (
    run_id      TEXT NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    seq         INTEGER NOT NULL,
    probe_id    TEXT NOT NULL,
    kind        TEXT NOT NULL,
    -- The probe's generated SQL; NULL without SQL text.
    sql_text    TEXT,
    summary     TEXT NOT NULL DEFAULT '',
    -- The probe's single aggregate row (counts), never table rows.
    values_json TEXT NOT NULL DEFAULT '{}',
    error       TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (run_id, seq)
);

CREATE TABLE plans (
    run_id TEXT NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    seq    INTEGER NOT NULL,
    mode   TEXT NOT NULL,
    -- Showplan XML contains the statement text, so it is stored only with SQL text.
    xml    TEXT NOT NULL,
    PRIMARY KEY (run_id, seq)
);

CREATE TABLE result_samples (
    run_id       TEXT NOT NULL REFERENCES runs (id) ON DELETE CASCADE,
    set_index    INTEGER NOT NULL,
    columns_json TEXT NOT NULL,
    rows_json    TEXT NOT NULL,
    -- The result had more rows (or bytes) than the sample cap.
    truncated    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (run_id, set_index)
);
