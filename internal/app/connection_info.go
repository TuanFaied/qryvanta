package app

import (
	"context"
	"sync"
	"time"

	"github.com/TuanFaied/qryvanta/internal/connection"
	"github.com/TuanFaied/qryvanta/internal/session"
)

// accessTTL is how long a write-access check is reused for the sessions recorded on a database.
// Permissions rarely change while debugging; the status bar rechecks on its own.
const accessTTL = 5 * time.Minute

// accessCache keeps recent write-access checks, so recording a run does not check permissions
// on every execution.
type accessCache struct {
	mu      sync.Mutex
	entries map[string]accessEntry
}

type accessEntry struct {
	access  *connection.WriteAccess
	checked time.Time
}

func (a *accessCache) get(key string, now time.Time) (*connection.WriteAccess, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	e, ok := a.entries[key]
	if !ok || now.Sub(e.checked) > accessTTL {
		return nil, false
	}
	return e.access, true
}

func (a *accessCache) put(key string, access *connection.WriteAccess, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.entries == nil {
		a.entries = map[string]accessEntry{}
	}
	a.entries[key] = accessEntry{access: access, checked: now}
}

// connectionInfo is what a session records about where it ran: the server as it reported itself
// when the profile connected, and the login's write access in the database (D5). Nil when the
// profile is not connected. A failed access check is recorded as "unknown", never as an error.
func (c *Core) connectionInfo(ctx context.Context, connectionID, database string) *session.Connection {
	ctx, endOp := c.Begin(ctx)
	defer endOp()
	if connectionID == "" {
		return nil
	}
	info, ok := c.pool.Server(connectionID)
	if !ok {
		return nil
	}
	if database == "" {
		database = info.Database
	}
	out := &session.Connection{Server: session.ServerOf(info)}
	key := connectionID + "\x00" + database
	now := time.Now()
	if access, ok := c.access.get(key, now); ok {
		out.Access = access
		return out
	}
	actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	access, err := c.pool.CheckAccessFor(actx, connectionID, database)
	if err != nil {
		return out
	}
	c.access.put(key, access, now)
	out.Access = access
	return out
}
