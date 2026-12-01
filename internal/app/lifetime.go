package app

import (
	"context"
	"sync"
	"time"
)

// ShutdownTimeout bounds how long Close waits for running operations (queries, probes,
// metadata reads) to stop after cancelling them, and then for the connection pool to close.
const ShutdownTimeout = 5 * time.Second

// lifetime ties operations to the core: Close cancels them all and waits, for a bounded time,
// until they have returned, so connections go back to the pool before it is closed.
type lifetime struct {
	ctx  context.Context
	stop context.CancelFunc

	mu      sync.Mutex
	running int
	closed  bool
	idle    chan struct{} // closed when closed and running reaches zero
}

func newLifetime() *lifetime {
	ctx, stop := context.WithCancel(context.Background())
	return &lifetime{ctx: ctx, stop: stop, idle: make(chan struct{})}
}

// begin starts an operation. Its context ends with ctx or when the core closes; done must be
// called when the operation returns. After Close, the context is already cancelled.
func (l *lifetime) begin(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		cancel()
		return ctx, func() {}
	}
	l.running++
	l.mu.Unlock()
	stopAfter := context.AfterFunc(l.ctx, cancel)
	var once sync.Once
	return ctx, func() {
		once.Do(func() {
			stopAfter()
			cancel()
			l.mu.Lock()
			l.running--
			if l.closed && l.running == 0 {
				close(l.idle)
			}
			l.mu.Unlock()
		})
	}
}

// close cancels every operation and waits until they have returned or timeout passes. It
// returns how many were still running.
func (l *lifetime) close(timeout time.Duration) int {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		if l.running == 0 {
			close(l.idle)
		}
	}
	l.mu.Unlock()
	l.stop()
	select {
	case <-l.idle:
		return 0
	case <-time.After(timeout):
		l.mu.Lock()
		defer l.mu.Unlock()
		return l.running
	}
}

// Begin ties an operation that talks to a server to the core's lifetime: the returned context is
// cancelled when ctx ends or the core closes, and Close waits (up to ShutdownTimeout) for done.
// Adapters use it for server calls that do not go through Execute, Diagnose or RunProbes
// (metadata reads, connection tests).
func (c *Core) Begin(ctx context.Context) (context.Context, func()) {
	return c.life.begin(ctx)
}
