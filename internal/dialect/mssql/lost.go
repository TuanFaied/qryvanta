package mssql

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"

	mssqldb "github.com/microsoft/go-mssqldb"

	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/schema"
)

// LostConnection starts the error of a run whose connection to the server was lost: the server
// restarted or ended the session, or the network failed. The pool replaces the connection, so
// running the query again reconnects.
const LostConnection = "The connection to the server was lost"

// lostConnectionError is the run error for a lost connection: what happened, what to do, and the
// driver's own words last.
func lostConnectionError(err error) string {
	return LostConnection + ". Run the query again to reconnect. (" + clean(err) + ")"
}

// maxConnAttempts bounds how many pooled connections are tried when they turn out to be dead.
// The pool keeps at most 2 idle connections, so the third attempt opens a new one.
const maxConnAttempts = 3

// isLostConnection reports whether err means the session is gone, rather than that a statement
// failed: the socket closed or reset, the driver marked the connection bad, or the server sent a
// fatal error (severity 20 and above ends the session).
func isLostConnection(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, net.ErrClosed) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	var me mssqldb.Error
	if errors.As(err, &me) {
		return me.Class >= 20
	}
	var se *connection.ServerError
	if errors.As(err, &se) {
		return se.Class >= 20
	}
	var ne *net.OpError
	if errors.As(err, &ne) {
		// A connection that could not be opened was never a session: the server is down or
		// unreachable, which the caller reports as such.
		return ne.Op != "dial" && !ne.Timeout()
	}
	// go-mssqldb wraps some network errors as text.
	msg := strings.ToLower(err.Error())
	for _, s := range []string{"read: eof", "connection reset", "broken pipe", "forcibly closed", "use of closed network connection", "bad connection"} {
		if strings.Contains(msg, s) {
			return true
		}
	}
	return false
}

// discardConn makes database/sql close conn instead of returning it to the pool.
func discardConn(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
	_ = conn.Close()
}

// acquire takes a connection from db and checks it is alive by reading its current database,
// which the run needs anyway. Pooled connections the server ended while they were idle (a
// restart, a failover, a firewall's idle timeout) are discarded and the next one tried, so the
// first run after an outage does not fail.
func acquire(ctx context.Context, db *sql.DB) (*sql.Conn, string, error) {
	var lastErr error
	for range maxConnAttempts {
		conn, err := db.Conn(ctx)
		if err != nil {
			return nil, "", err
		}
		name, err := currentDatabase(ctx, conn)
		if err == nil {
			return conn, name, nil
		}
		discardConn(conn)
		if !isLostConnection(err) || ctx.Err() != nil {
			return nil, "", err
		}
		lastErr = err
	}
	return nil, "", lastErr
}

// retry runs a read-only metadata query again when the pooled connection it got was dead. The
// queries only read catalog views, so running them again is safe.
func retry[T any](ctx context.Context, f func() (T, error)) (T, error) {
	var (
		v   T
		err error
	)
	for range maxConnAttempts {
		v, err = f()
		if !isLostConnection(err) || ctx.Err() != nil {
			return v, err
		}
	}
	return v, fmt.Errorf("%w: %w", connection.ErrConnectionLost, err)
}

// Databases lists the databases on the server, user databases first.
func (m Metadata) Databases(ctx context.Context, db *sql.DB) ([]schema.Database, error) {
	return retry(ctx, func() ([]schema.Database, error) { return m.databases(ctx, db) })
}

// Objects lists user tables, views, stored procedures and functions in a database.
func (m Metadata) Objects(ctx context.Context, db *sql.DB, database string) ([]schema.Object, error) {
	return retry(ctx, func() ([]schema.Object, error) { return m.objects(ctx, db, database) })
}

// Columns lists the columns of a table or view with key information.
func (m Metadata) Columns(ctx context.Context, db *sql.DB, database, schemaName, object string) ([]schema.Column, error) {
	return retry(ctx, func() ([]schema.Column, error) { return m.columns(ctx, db, database, schemaName, object) })
}

// Table resolves a table or view as a query run from database would (see table).
func (m Metadata) Table(ctx context.Context, db *sql.DB, database, schemaName, name string) (schema.Table, error) {
	return retry(ctx, func() (schema.Table, error) { return m.table(ctx, db, database, schemaName, name) })
}

// WriteAccess reports what the login could change in database.
func (a Access) WriteAccess(ctx context.Context, db *sql.DB, database string) (connection.WriteAccess, error) {
	return retry(ctx, func() (connection.WriteAccess, error) { return a.writeAccess(ctx, db, database) })
}

// ServerInfo runs a small metadata query, which also verifies that login succeeded.
func (d Driver) ServerInfo(ctx context.Context, db *sql.DB) (connection.ServerInfo, error) {
	return retry(ctx, func() (connection.ServerInfo, error) { return d.serverInfo(ctx, db) })
}
