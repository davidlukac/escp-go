package escp

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/davidlukac/escp-go/escptest"
)

// contextKeeper is a log handler that keeps every context it is handed, as a handler that records
// the context of a record for later does.
type contextKeeper struct {
	mu   *sync.Mutex
	ctxs *[]context.Context
}

func newContextKeeper() contextKeeper {
	return contextKeeper{mu: new(sync.Mutex), ctxs: new([]context.Context)}
}

func (h contextKeeper) Enabled(context.Context, slog.Level) bool { return true }
func (h contextKeeper) Handle(ctx context.Context, _ slog.Record) error {
	h.mu.Lock()
	*h.ctxs = append(*h.ctxs, ctx)
	h.mu.Unlock()
	return nil
}
func (h contextKeeper) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h contextKeeper) WithGroup(string) slog.Handler      { return h }

// kept returns the contexts the handler was handed so far.
func (h contextKeeper) kept() []context.Context {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]context.Context(nil), *h.ctxs...)
}

// stopCauseOfAClosedClient closes a client whose logger keeps the contexts it is handed, in the middle of
// a call, and returns the cause that Close gave the context of that call, read the way a caller reads
// it: with context.Cause on a context the library handed to the logger.
func stopCauseOfAClosedClient(t *testing.T) error {
	t.Helper()
	f := escptest.Start(t)
	f.EnableModel(nil)
	keeper := newContextKeeper()
	a := dialLogged(t, f, "secret", slog.New(keeper), func(cfg *Config) { cfg.Timeout = 30 * time.Second })
	if _, err := a.LED(context.Background()); err != nil {
		t.Fatal(err)
	}
	conn := &gatedConn{signalingConn: newSignalingConn(a.conn)}
	a.conn = conn
	conn.drop.Store(true)
	res := make(chan error, 1)
	go func() { _, err := a.LED(context.Background()); res <- err }()
	select {
	case <-conn.waiting:
	case <-time.After(callBound):
		t.Fatalf("the call did not wait for the silent switch within %v", callBound)
	}
	closeWithin(t, a, callBound)
	if err := resultOf(t, res); !errors.Is(err, ErrClosed) {
		t.Fatalf("the call Close ended returned %v, want ErrClosed", err)
	}
	for _, ctx := range keeper.kept() {
		if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
			return cause
		}
	}
	t.Fatal("no context that the logger was handed carries the cause Close gave it: the test did not make the state it describes")
	return nil
}

// The cause Close gives the context of a call is a value the library hands out: every context a call
// passes to the logger carries it once Close ended that call, and a handler that keeps a context can
// read it with context.Cause. A program that then cancels a call of another client, one that was never
// closed, with that cause as its own must still get the context's error and not ErrClosed: ErrClosed
// means that Close of THAT client has begun, and the cause is a value one process shares and a caller
// can obtain, so closedBy asks closing() of the client as well. Fails against a closedBy that reads
// the cause alone (the call returns ErrClosed and the client is open).
//
// DC-L08 (a value the library gives to caller-owned code is one the caller can set), DC-C01 (the
// claim that nothing outside the package holds the cause), DC-C02 (closing() is the one source).
func TestAStopCauseTakenFromAnotherClientDoesNotCloseAnOpenClient(t *testing.T) {
	leaked := stopCauseOfAClosedClient(t)
	calls := []struct {
		name string
		call func(context.Context, *Client) error
	}{
		{"a read", func(ctx context.Context, c *Client) error { _, err := c.LED(ctx); return err }},
		{"a write", func(ctx context.Context, c *Client) error { return c.SetLED(ctx, true) }},
	}
	for _, tc := range calls {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			b, conn, res := parkedCall(t, ctx, tc.call)
			cancel(leaked)
			err := resultOf(t, res)
			if errors.Is(err, ErrClosed) {
				t.Fatalf("got %v: the client was never closed, the caller canceled with a cause it read from a context of another client", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("got %v, want the context's error (context.Canceled)", err)
			}
			if b.closing() {
				t.Fatal("the client is closing: a cancellation by the caller must leave it open")
			}
			conn.drop.Store(false)
			if _, err := b.LED(context.Background()); err != nil {
				t.Fatalf("the next call with a fresh context on the same client: %v, want it to work", err)
			}
		})
	}
}
