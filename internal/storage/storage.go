// Package storage keeps Qryvanta's local history (architecture D7): debugging sessions and their
// runs, in one SQLite database next to config.json, through modernc.org/sqlite (pure Go, so the
// build stays CGO_ENABLED=0).
//
// The database is in WAL mode. Its schema is versioned with migrations embedded in the binary and
// applied at open, each in its own transaction; a database written by a newer Qryvanta is refused,
// never downgraded. Writes go through one mutex, reads run in parallel, and every query is
// parameterized.
//
// What is stored follows the user's settings (Policy): SQL text only when allowed, result rows
// only as capped samples when enabled, and never passwords or connection strings.
package storage

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	sqlite "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// FileName is the database file, next to config.json.
const FileName = "history.db"

var (
	// ErrNewerSchema reports that the database was written by a newer Qryvanta; it is left untouched.
	ErrNewerSchema = errors.New("the history database was written by a newer version of Qryvanta")
	// ErrCorrupt reports that the file is not a readable SQLite database, or fails its integrity check.
	ErrCorrupt = errors.New("the history database is damaged")
	// ErrLocked reports that another process holds the database.
	ErrLocked = errors.New("the history database is in use by another process")
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// migration is one schema step: Version is the schema it produces.
type migration struct {
	Version int
	Name    string
	SQL     string
}

// builtinMigrations reads migrations/NNNN_name.sql in version order.
func builtinMigrations() []migration {
	entries, err := fs.ReadDir(migrationFiles, "migrations")
	if err != nil {
		panic("storage: migrations: " + err.Error())
	}
	var out []migration
	for _, e := range entries {
		prefix, _, ok := strings.Cut(e.Name(), "_")
		v, err := strconv.Atoi(prefix)
		if !ok || err != nil {
			panic("storage: migration file " + e.Name() + " does not start with a version")
		}
		data, err := migrationFiles.ReadFile("migrations/" + e.Name())
		if err != nil {
			panic("storage: " + err.Error())
		}
		out = append(out, migration{Version: v, Name: e.Name(), SQL: string(data)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	for i, m := range out {
		if m.Version != i+1 {
			panic(fmt.Sprintf("storage: migrations must be numbered 1, 2, 3...; found %d at position %d", m.Version, i+1))
		}
	}
	return out
}

// SchemaVersion is the schema this binary writes.
var SchemaVersion = len(builtinMigrations())

// Store is an open history database.
type Store struct {
	db   *sql.DB
	path string
	// writeMu serializes writes; SQLite allows one writer, and WAL lets reads continue.
	writeMu sync.Mutex
	now     func() time.Time
}

// Open opens (or creates) the database at path and brings its schema up to date. It returns
// ErrNewerSchema, ErrCorrupt or ErrLocked (wrapped) when the file cannot be used; the file is
// then left as it is.
func Open(path string) (*Store, error) {
	return open(path, builtinMigrations(), time.Now)
}

func open(path string, migrations []migration, now func() time.Time) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create the history folder: %w", err)
	}
	q := url.Values{}
	for _, p := range []string{"busy_timeout(5000)", "foreign_keys(1)", "journal_mode(WAL)", "synchronous(NORMAL)"} {
		q.Add("_pragma", p)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?"+q.Encode())
	if err != nil {
		return nil, classify(err)
	}
	db.SetMaxOpenConns(4)
	s := &Store{db: db, path: path, now: now}
	if err := s.check(); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := migrate(db, migrations); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// classify maps SQLite errors to ErrCorrupt and ErrLocked.
func classify(err error) error {
	if err == nil {
		return nil
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & 0xff {
		case sqlite3.SQLITE_CORRUPT, sqlite3.SQLITE_NOTADB:
			return fmt.Errorf("%w: %v", ErrCorrupt, err)
		case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
			return fmt.Errorf("%w: %v", ErrLocked, err)
		}
	}
	return err
}

// check runs SQLite's quick integrity check.
func (s *Store) check() error {
	var result string
	if err := s.db.QueryRow("PRAGMA quick_check").Scan(&result); err != nil {
		return classify(err)
	}
	if result != "ok" {
		return fmt.Errorf("%w: %s", ErrCorrupt, result)
	}
	return nil
}

func migrate(db *sql.DB, migrations []migration) error {
	var current int
	if err := db.QueryRow("PRAGMA user_version").Scan(&current); err != nil {
		return classify(err)
	}
	latest := len(migrations)
	if current > latest {
		return fmt.Errorf("%w (schema %d; this version knows schema %d). Update Qryvanta, or move the file aside", ErrNewerSchema, current, latest)
	}
	for _, m := range migrations[current:] {
		tx, err := db.Begin()
		if err != nil {
			return classify(err)
		}
		if _, err := tx.Exec(m.SQL); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("history migration %s: %w", m.Name, classify(err))
		}
		// PRAGMA does not take parameters; the version is an integer from the binary.
		if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", m.Version)); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("history migration %s: %w", m.Name, classify(err))
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("history migration %s: %w", m.Name, classify(err))
		}
	}
	return nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Path is the database file.
func (s *Store) Path() string { return s.path }

// Version returns the database's schema version.
func (s *Store) Version(ctx context.Context) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&v)
	return v, classify(err)
}

// MoveAside renames a damaged (or newer) database and its WAL files out of the way, so the
// next Open starts an empty one. It returns the new name of the database file. The file is
// renamed, never deleted: the user decides what to do with it.
func MoveAside(path string, now time.Time) (string, error) {
	aside := fmt.Sprintf("%s.broken-%s", path, now.UTC().Format("20060102T150405"))
	if err := os.Rename(path, aside); err != nil {
		return "", fmt.Errorf("move the history database aside: %w", err)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil {
			if err := os.Rename(path+suffix, aside+suffix); err != nil {
				return aside, fmt.Errorf("move %s aside: %w", filepath.Base(path+suffix), err)
			}
		}
	}
	return aside, nil
}

func millis(t time.Time) int64 { return t.UnixMilli() }
