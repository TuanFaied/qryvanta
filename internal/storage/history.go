package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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

// Session is a debugging session: a group of runs.
type Session struct {
	ID             string
	StartedAt      time.Time
	Title          string
	ConnectionID   string
	ConnectionName string
	Database       string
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

// Plan is a captured showplan document.
type Plan struct {
	Mode string
	XML  string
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

// SaveSession stores a session (or updates it).
func (s *Store) SaveSession(ctx context.Context, se Session) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err := s.db.ExecContext(ctx, `INSERT INTO sessions (id, started_at, title, connection_id, connection_name, database_name)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET title = excluded.title, connection_id = excluded.connection_id,
			connection_name = excluded.connection_name, database_name = excluded.database_name`,
		se.ID, millis(se.StartedAt), se.Title, se.ConnectionID, se.ConnectionName, se.Database)
	return classify(err)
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
	if _, err := tx.ExecContext(ctx, `INSERT INTO runs (id, session_id, started_at, finished_at, connection_id, connection_name,
			database_name, sql_text, outcome, error, elapsed_ms, row_count) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.SessionID, millis(r.StartedAt), millis(r.FinishedAt), r.ConnectionID, r.ConnectionName, r.Database,
		sqlText, r.Outcome, r.Error, r.ElapsedMs, r.Rows); err != nil {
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
			if _, err := tx.ExecContext(ctx, `INSERT INTO plans (run_id, seq, mode, xml) VALUES (?, ?, ?, ?)`, r.ID, i, pl.Mode, pl.XML); err != nil {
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
			sql_text, outcome, error, elapsed_ms, row_count FROM runs WHERE session_id = ? ORDER BY started_at, id`, sessionID)
	if err != nil {
		return nil, classify(err)
	}
	defer rows.Close()
	var out []StoredRun
	for rows.Next() {
		var r StoredRun
		var started, finished int64
		var sqlText sql.NullString
		if err := rows.Scan(&r.ID, &r.SessionID, &started, &finished, &r.ConnectionID, &r.ConnectionName, &r.Database,
			&sqlText, &r.Outcome, &r.Error, &r.ElapsedMs, &r.Rows); err != nil {
			return nil, classify(err)
		}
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

	plrows, err := s.db.QueryContext(ctx, `SELECT mode, xml FROM plans WHERE run_id = ? ORDER BY seq`, r.ID)
	if err != nil {
		return classify(err)
	}
	for plrows.Next() {
		var p Plan
		if err := plrows.Scan(&p.Mode, &p.XML); err != nil {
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
