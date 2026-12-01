package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Policy is what the user allows to be stored (Settings > History).
type Policy struct {
	// StoreSQLText stores query text. Off, no SQL is stored anywhere: not the run's text, not
	// probe SQL, not plan XML (it contains the statements) and not finding details (their
	// evidence quotes the SQL).
	StoreSQLText bool
	// StoreResultSamples stores up to SampleMaxRows rows (and SampleMaxBytes) of each result
	// set. Off by default: results may contain sensitive data.
	StoreResultSamples bool
	SampleMaxRows      int
	SampleMaxBytes     int
}

// Session kinds.
const (
	KindRun   = "run"   // one Execute
	KindDebug = "debug" // one Execute with debugging (or diagnose)
)

// Session is a group of runs: one Execute, or one Execute with debugging.
type Session struct {
	ID             string
	StartedAt      time.Time
	Kind           string
	Title          string
	Note           string
	ConnectionID   string
	ConnectionName string
	Database       string
	// SQL is the session's query text; not stored when the policy forbids SQL text.
	SQL string
}

// Finding is a stored finding. Detail is the full finding as JSON.
type Finding struct {
	RuleID, Severity, Classification, Title string
	Detail                                  json.RawMessage
}

// Probe is a probe that ran: its SQL, and its single aggregate row (never table rows).
type Probe struct {
	ID, Kind, SQL, Summary, Error string
	Values                        map[string]string
}

// Plan is a captured showplan document, with the batch (0-based) that produced it.
type Plan struct {
	Mode  string
	Batch int
	XML   string
}

// ResultSet is a result's columns and rows, offered for a sample; only Policy decides whether,
// and how much of it, is stored.
type ResultSet struct {
	Columns []string
	Rows    [][]any
}

// Run is one execution in a session. Passwords and connection strings have no field here.
type Run struct {
	ID             string
	SessionID      string
	StartedAt      time.Time
	FinishedAt     time.Time
	ConnectionID   string
	ConnectionName string
	Database       string
	SQL            string
	Outcome        string
	Error          string
	ElapsedMs      int64
	Rows           int64
	Findings       []Finding
	Probes         []Probe
	Plans          []Plan
	Results        []ResultSet
	// Policy, Messages and ResultSets are JSON documents the caller defines: the execution
	// policy and limits, the server messages, and the result sets' shapes (never their rows).
	Policy     json.RawMessage
	Messages   json.RawMessage
	ResultSets json.RawMessage
}

// StoredRun is a run as read back.
type StoredRun struct {
	Run
	// HasSQL is false when the run was stored without its SQL text.
	HasSQL bool
	// Samples are the stored result samples (only with StoreResultSamples).
	Samples []Sample
}

// Sample is a stored result sample.
type Sample struct {
	Index     int
	Columns   []string
	Rows      [][]any
	Truncated bool
}

// SaveSession stores a session, or updates it: a run and the diagnosis of the same Execute with
// debugging arrive separately, in either order. A session once "debug" stays "debug"; empty
// fields never overwrite stored ones; the title and note are kept (SetNote changes them).
func (s *Store) SaveSession(ctx context.Context, se Session, p Policy) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if se.Kind == "" {
		se.Kind = KindRun
	}
	var sqlText any
	if p.StoreSQLText && se.SQL != "" {
		sqlText = se.SQL
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, started_at, kind, title, note, connection_id, connection_name,
			database_name, sql_text, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET
			kind = CASE WHEN excluded.kind = 'debug' THEN 'debug' ELSE sessions.kind END,
			connection_id = CASE WHEN excluded.connection_id <> '' THEN excluded.connection_id ELSE sessions.connection_id END,
			connection_name = CASE WHEN excluded.connection_name <> '' THEN excluded.connection_name ELSE sessions.connection_name END,
			database_name = CASE WHEN excluded.database_name <> '' THEN excluded.database_name ELSE sessions.database_name END,
			sql_text = COALESCE(sessions.sql_text, excluded.sql_text),
			started_at = MIN(sessions.started_at, excluded.started_at),
			updated_at = excluded.updated_at`,
		se.ID, millis(se.StartedAt), se.Kind, se.Title, se.Note, se.ConnectionID, se.ConnectionName, se.Database, sqlText,
		millis(s.now()))
	return classify(err)
}

// SetNote sets a session's title and note.
func (s *Store) SetNote(ctx context.Context, id, title, note string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET title = ?, note = ?, updated_at = ? WHERE id = ?`, title, note, millis(s.now()), id)
	if err != nil {
		return classify(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ErrNotFound reports that no session has the ID.
var ErrNotFound = errors.New("no such session in the history")

// SetArtifact stores (or replaces) a session artifact: a JSON document the caller defines (the
// diagnosis, the query structure). findings, when not negative, is the session's finding count
// for the history list.
func (s *Store) SetArtifact(ctx context.Context, sessionID, kind string, data json.RawMessage, findings int) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_artifacts (session_id, kind, json) VALUES (?, ?, ?)
		ON CONFLICT (session_id, kind) DO UPDATE SET json = excluded.json`, sessionID, kind, string(data)); err != nil {
		return fmt.Errorf("store %s: %w", kind, classify(err))
	}
	if findings >= 0 {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET findings = ?, updated_at = ? WHERE id = ?`, findings, millis(s.now()), sessionID); err != nil {
			return classify(err)
		}
	}
	return classify(tx.Commit())
}

// Artifacts returns a session's artifacts by kind.
func (s *Store) Artifacts(ctx context.Context, sessionID string) (map[string]json.RawMessage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, json FROM session_artifacts WHERE session_id = ?`, sessionID)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := map[string]json.RawMessage{}
	for rows.Next() {
		var kind, data string
		if err := rows.Scan(&kind, &data); err != nil {
			return nil, classify(err)
		}
		out[kind] = json.RawMessage(data)
	}
	return out, classify(rows.Err())
}

// StoredSession is a session as read back.
type StoredSession struct {
	Session
	UpdatedAt time.Time
	// HasSQL is false when the session was stored without its SQL text.
	HasSQL   bool
	Findings int
	// Runs, Outcome, Rows and ElapsedMs summarize the session's runs (the latest run's outcome).
	Runs      int
	Outcome   string
	Rows      int64
	ElapsedMs int64
}

const sessionColumns = `s.id, s.started_at, s.kind, s.title, s.note, s.connection_id, s.connection_name, s.database_name,
	s.sql_text, s.updated_at, s.findings,
	(SELECT COUNT(*) FROM runs r WHERE r.session_id = s.id),
	COALESCE((SELECT r.outcome FROM runs r WHERE r.session_id = s.id ORDER BY r.started_at DESC, r.id DESC LIMIT 1), ''),
	COALESCE((SELECT r.row_count FROM runs r WHERE r.session_id = s.id ORDER BY r.started_at DESC, r.id DESC LIMIT 1), 0),
	COALESCE((SELECT SUM(r.elapsed_ms) FROM runs r WHERE r.session_id = s.id), 0)`

func scanSession(sc interface{ Scan(...any) error }) (StoredSession, error) {
	var se StoredSession
	var started, updated int64
	var sqlText sql.NullString
	err := sc.Scan(&se.ID, &started, &se.Kind, &se.Title, &se.Note, &se.ConnectionID, &se.ConnectionName, &se.Database,
		&sqlText, &updated, &se.Findings, &se.Runs, &se.Outcome, &se.Rows, &se.ElapsedMs)
	se.StartedAt, se.UpdatedAt = time.UnixMilli(started), time.UnixMilli(updated)
	se.SQL, se.HasSQL = sqlText.String, sqlText.Valid
	return se, err
}

// Session returns one session, or ErrNotFound.
func (s *Store) Session(ctx context.Context, id string) (StoredSession, error) {
	se, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions s WHERE s.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return StoredSession{}, ErrNotFound
	}
	return se, classify(err)
}

// Filter selects sessions for the history list. Empty fields match everything.
type Filter struct {
	// Text matches the SQL text (of the session or any of its runs), the title or the note,
	// as a substring, ignoring case.
	Text string
	// Connection matches the connection's name (substring, ignoring case) or its exact ID.
	Connection string
	// From and To bound the start time (To is exclusive).
	From, To time.Time
	// Outcome matches the outcome of any run of the session (succeeded, failed, ...).
	Outcome string
	// Kind is KindRun or KindDebug.
	Kind string
	// Limit caps the result (default 100, at most 1000); Offset skips sessions.
	Limit, Offset int
}

// escapeLike escapes a LIKE pattern's wildcards (the queries use ESCAPE '\').
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// ListSessions returns the sessions matching f, newest first.
func (s *Store) ListSessions(ctx context.Context, f Filter) ([]StoredSession, error) {
	var where []string
	var args []any
	if f.Text != "" {
		p := escapeLike(f.Text)
		where = append(where, `(s.sql_text LIKE ? ESCAPE '\' OR s.title LIKE ? ESCAPE '\' OR s.note LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM runs r WHERE r.session_id = s.id AND r.sql_text LIKE ? ESCAPE '\'))`)
		args = append(args, p, p, p, p)
	}
	if f.Connection != "" {
		where = append(where, `(s.connection_name LIKE ? ESCAPE '\' OR s.connection_id = ?)`)
		args = append(args, escapeLike(f.Connection), f.Connection)
	}
	if !f.From.IsZero() {
		where = append(where, `s.started_at >= ?`)
		args = append(args, millis(f.From))
	}
	if !f.To.IsZero() {
		where = append(where, `s.started_at < ?`)
		args = append(args, millis(f.To))
	}
	if f.Outcome != "" {
		where = append(where, `EXISTS (SELECT 1 FROM runs r WHERE r.session_id = s.id AND r.outcome = ?)`)
		args = append(args, f.Outcome)
	}
	if f.Kind != "" {
		where = append(where, `s.kind = ?`)
		args = append(args, f.Kind)
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = min(limit, 1000)
	q := `SELECT ` + sessionColumns + ` FROM sessions s`
	if len(where) > 0 {
		//nolint:gosec // G202: where holds constant SQL fragments; every value is a ? parameter.
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY s.started_at DESC, s.id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, max(f.Offset, 0))
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	out := []StoredSession{}
	for rows.Next() {
		se, err := scanSession(rows)
		if err != nil {
			return nil, classify(err)
		}
		out = append(out, se)
	}
	return out, classify(rows.Err())
}

// DeleteSession deletes a session with everything it holds.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
	if err != nil {
		return classify(err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SaveRun stores a run of an existing session, with its findings, probes, plans and, if the
// policy allows, result samples; what the policy does not allow is dropped here.
func (s *Store) SaveRun(ctx context.Context, r Run, p Policy) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return classify(err)
	}
	defer func() { _ = tx.Rollback() }()

	var sqlText any
	if p.StoreSQLText {
		sqlText = r.SQL
	}
	doc := func(d json.RawMessage, empty string) string {
		if len(d) == 0 {
			return empty
		}
		return string(d)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO runs (id, session_id, started_at, finished_at, connection_id, connection_name,
			database_name, sql_text, outcome, error, elapsed_ms, row_count, policy_json, messages_json, result_sets_json)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.SessionID, millis(r.StartedAt), millis(r.FinishedAt), r.ConnectionID, r.ConnectionName, r.Database,
		sqlText, r.Outcome, r.Error, r.ElapsedMs, r.Rows, doc(r.Policy, "{}"), doc(r.Messages, "[]"), doc(r.ResultSets, "[]")); err != nil {
		return fmt.Errorf("store run: %w", classify(err))
	}
	for i, f := range r.Findings {
		var detail any
		if p.StoreSQLText && len(f.Detail) > 0 {
			detail = string(f.Detail)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO findings (run_id, seq, rule_id, severity, classification, title, detail_json)
				VALUES (?, ?, ?, ?, ?, ?, ?)`, r.ID, i, f.RuleID, f.Severity, f.Classification, f.Title, detail); err != nil {
			return fmt.Errorf("store finding: %w", classify(err))
		}
	}
	for i, pr := range r.Probes {
		var probeSQL any
		if p.StoreSQLText {
			probeSQL = pr.SQL
		}
		values, err := json.Marshal(nonNilMap(pr.Values))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO probes (run_id, seq, probe_id, kind, sql_text, summary, values_json, error)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, r.ID, i, pr.ID, pr.Kind, probeSQL, pr.Summary, string(values), pr.Error); err != nil {
			return fmt.Errorf("store probe: %w", classify(err))
		}
	}
	if p.StoreSQLText {
		for i, pl := range r.Plans {
			if _, err := tx.ExecContext(ctx, `INSERT INTO plans (run_id, seq, mode, batch, xml) VALUES (?, ?, ?, ?, ?)`, r.ID, i, pl.Mode, pl.Batch, pl.XML); err != nil {
				return fmt.Errorf("store plan: %w", classify(err))
			}
		}
	}
	if p.StoreResultSamples {
		for i, rs := range r.Results {
			rows, truncated := sample(rs.Rows, p.SampleMaxRows, p.SampleMaxBytes)
			cols, err := json.Marshal(rs.Columns)
			if err != nil {
				return err
			}
			data, err := json.Marshal(rows)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO result_samples (run_id, set_index, columns_json, rows_json, truncated)
					VALUES (?, ?, ?, ?, ?)`, r.ID, i, string(cols), string(data), truncated); err != nil {
				return fmt.Errorf("store result sample: %w", classify(err))
			}
		}
	}
	return classify(tx.Commit())
}

func nonNilMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

// sample keeps the first rows within maxRows and maxBytes (of their JSON).
func sample(rows [][]any, maxRows, maxBytes int) ([][]any, bool) {
	out := [][]any{}
	size := 0
	for i, r := range rows {
		if i >= maxRows {
			return out, true
		}
		b, err := json.Marshal(r)
		if err != nil || size+len(b) > maxBytes {
			return out, true
		}
		size += len(b)
		out = append(out, r)
	}
	return out, false
}

// Runs returns a session's runs, oldest first.
func (s *Store) Runs(ctx context.Context, sessionID string) ([]StoredRun, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, session_id, started_at, finished_at, connection_id, connection_name, database_name,
			sql_text, outcome, error, elapsed_ms, row_count, policy_json, messages_json, result_sets_json
			FROM runs WHERE session_id = ? ORDER BY started_at, id`, sessionID)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	var out []StoredRun
	for rows.Next() {
		var r StoredRun
		var started, finished int64
		var sqlText sql.NullString
		var policy, messages, sets string
		if err := rows.Scan(&r.ID, &r.SessionID, &started, &finished, &r.ConnectionID, &r.ConnectionName, &r.Database,
			&sqlText, &r.Outcome, &r.Error, &r.ElapsedMs, &r.Rows, &policy, &messages, &sets); err != nil {
			return nil, classify(err)
		}
		r.Policy, r.Messages, r.ResultSets = json.RawMessage(policy), json.RawMessage(messages), json.RawMessage(sets)
		r.StartedAt, r.FinishedAt = time.UnixMilli(started), time.UnixMilli(finished)
		r.SQL, r.HasSQL = sqlText.String, sqlText.Valid
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, classify(err)
	}
	for i := range out {
		if err := s.loadChildren(ctx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Store) loadChildren(ctx context.Context, r *StoredRun) error {
	frows, err := s.db.QueryContext(ctx, `SELECT rule_id, severity, classification, title, detail_json FROM findings WHERE run_id = ? ORDER BY seq`, r.ID)
	if err != nil {
		return classify(err)
	}
	for frows.Next() {
		var f Finding
		var detail sql.NullString
		if err := frows.Scan(&f.RuleID, &f.Severity, &f.Classification, &f.Title, &detail); err != nil {
			frows.Close()
			return classify(err)
		}
		if detail.Valid {
			f.Detail = json.RawMessage(detail.String)
		}
		r.Findings = append(r.Findings, f)
	}
	frows.Close()

	prows, err := s.db.QueryContext(ctx, `SELECT probe_id, kind, sql_text, summary, values_json, error FROM probes WHERE run_id = ? ORDER BY seq`, r.ID)
	if err != nil {
		return classify(err)
	}
	for prows.Next() {
		var p Probe
		var probeSQL sql.NullString
		var values string
		if err := prows.Scan(&p.ID, &p.Kind, &probeSQL, &p.Summary, &values, &p.Error); err != nil {
			prows.Close()
			return classify(err)
		}
		p.SQL = probeSQL.String
		_ = json.Unmarshal([]byte(values), &p.Values)
		r.Probes = append(r.Probes, p)
	}
	prows.Close()

	plrows, err := s.db.QueryContext(ctx, `SELECT mode, batch, xml FROM plans WHERE run_id = ? ORDER BY seq`, r.ID)
	if err != nil {
		return classify(err)
	}
	for plrows.Next() {
		var p Plan
		if err := plrows.Scan(&p.Mode, &p.Batch, &p.XML); err != nil {
			plrows.Close()
			return classify(err)
		}
		r.Plans = append(r.Plans, p)
	}
	plrows.Close()

	srows, err := s.db.QueryContext(ctx, `SELECT set_index, columns_json, rows_json, truncated FROM result_samples WHERE run_id = ? ORDER BY set_index`, r.ID)
	if err != nil {
		return classify(err)
	}
	defer srows.Close()
	for srows.Next() {
		var sm Sample
		var cols, data string
		if err := srows.Scan(&sm.Index, &cols, &data, &sm.Truncated); err != nil {
			return classify(err)
		}
		_ = json.Unmarshal([]byte(cols), &sm.Columns)
		_ = json.Unmarshal([]byte(data), &sm.Rows)
		r.Samples = append(r.Samples, sm)
	}
	return classify(srows.Err())
}

// Counts returns how many sessions and runs are stored.
func (s *Store) Counts(ctx context.Context) (sessions, runs int, err error) {
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil {
		return 0, 0, classify(err)
	}
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs`).Scan(&runs); err != nil {
		return 0, 0, classify(err)
	}
	return sessions, runs, nil
}

// Prune applies the retention settings: it deletes sessions that started more than
// retentionDays ago, then the oldest sessions beyond maxSessions, with everything they hold.
// It returns the number of sessions deleted.
func (s *Store) Prune(ctx context.Context, retentionDays, maxSessions int) (int, error) {
	if retentionDays < 1 || maxSessions < 1 {
		return 0, errors.New("retention needs at least 1 day and 1 session")
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	cutoff := millis(s.now().Add(-time.Duration(retentionDays) * 24 * time.Hour))
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE started_at < ?`, cutoff)
	if err != nil {
		return 0, classify(err)
	}
	old, _ := res.RowsAffected()
	res, err = s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id NOT IN
			(SELECT id FROM sessions ORDER BY started_at DESC, id DESC LIMIT ?)`, maxSessions)
	if err != nil {
		return int(old), classify(err)
	}
	extra, _ := res.RowsAffected()
	return int(old + extra), nil
}

// Clear deletes all history and compacts the file (VACUUM), so deleted SQL text does not
// linger in free pages.
func (s *Store) Clear(ctx context.Context) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return classify(err)
	}
	if _, err := s.db.ExecContext(ctx, `VACUUM`); err != nil {
		return classify(err)
	}
	// Truncate the WAL too: it may still hold the deleted pages.
	_, err := s.db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return classify(err)
}
