package mssql

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"testing"

	mssqldb "github.com/microsoft/go-mssqldb"

	"github.com/TuanFaied/qryvanta/internal/connection"
)

func TestIsLostConnection(t *testing.T) {
	lost := map[string]error{
		"bad conn":        driver.ErrBadConn,
		"EOF":             fmt.Errorf("read: %w", io.EOF),
		"unexpected EOF":  io.ErrUnexpectedEOF,
		"reset":           &net.OpError{Op: "read", Err: syscall.ECONNRESET},
		"closed":          net.ErrClosed,
		"fatal server":    mssqldb.Error{Number: 596, Class: 21, Message: "Cannot continue the execution because the session is in the kill state."},
		"fatal converted": &connection.ServerError{Number: 596, Class: 21},
		"text only":       errors.New("Read: EOF"),
		"forcibly closed": errors.New("wsarecv: An existing connection was forcibly closed by the remote host."), //nolint:revive // error-strings: the text Windows sends
	}
	for name, err := range lost {
		if !isLostConnection(err) {
			t.Errorf("%s: %v is a lost connection", name, err)
		}
	}
	kept := map[string]error{
		"nil":         nil,
		"cancelled":   context.Canceled,
		"timeout":     context.DeadlineExceeded,
		"wrapped":     fmt.Errorf("query: %w", context.DeadlineExceeded),
		"syntax":      mssqldb.Error{Number: 102, Class: 15, Message: "Incorrect syntax near 'FROM'."},
		"permission":  &connection.ServerError{Number: 229, Class: 14},
		"net timeout": &net.OpError{Op: "read", Err: timeoutErr{}},
		// A server that is down was never connected: not a lost session (#86 found this).
		"dial refused": fmt.Errorf("unable to open tcp connection with host 'localhost:14333': %w",
			&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}),
		"dial text": errors.New("unable to open tcp connection with host 'localhost:14333': dial tcp [::1]:14333: connectex: No connection could be made because the target machine actively refused it."), //nolint:revive // error-strings: the text Windows sends
		"plain":     errors.New("something else"),
	}
	for name, err := range kept {
		if isLostConnection(err) {
			t.Errorf("%s: %v is not a lost connection", name, err)
		}
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestLostConnectionErrorSaysWhatToDo(t *testing.T) {
	got := lostConnectionError(errors.New("read: EOF password=hunter2"))
	if !strings.HasPrefix(got, LostConnection+". Run the query again to reconnect.") || strings.Contains(got, "hunter2") {
		t.Errorf("lostConnectionError = %q", got)
	}
	if got := cleanupError(context.DeadlineExceeded); !strings.HasPrefix(got, ServerNotAnswering) {
		t.Errorf("cleanupError(timeout) = %q", got)
	}
	if got := cleanupError(io.EOF); !strings.HasPrefix(got, LostConnection) {
		t.Errorf("cleanupError(EOF) = %q", got)
	}
}

func TestRetryStopsAfterSuccessOrAnotherError(t *testing.T) {
	ctx := context.Background()
	calls := 0
	v, err := retry(ctx, func() (int, error) {
		calls++
		if calls < 3 {
			return 0, io.EOF
		}
		return 7, nil
	})
	if err != nil || v != 7 || calls != 3 {
		t.Fatalf("retry = %d, %v after %d calls", v, err, calls)
	}

	calls = 0
	_, err = retry(ctx, func() (int, error) { calls++; return 0, io.EOF })
	if !errors.Is(err, connection.ErrConnectionLost) || calls != maxConnAttempts {
		t.Fatalf("always lost: %v after %d calls", err, calls)
	}

	calls = 0
	_, err = retry(ctx, func() (int, error) { calls++; return 0, errors.New("permission denied") })
	if calls != 1 || errors.Is(err, connection.ErrConnectionLost) {
		t.Fatalf("another error must not be retried: %v after %d calls", err, calls)
	}
}
