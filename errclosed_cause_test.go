package escp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/davidlukac/escp-go/escptest"
)

// gatedConn is the client's socket with a gate: while drop is set, what the client sends is counted
// and thrown away, so the call waits for a reply that never comes, and the gate can be opened again
// afterwards, which the fake switch cannot do (Mute has no way back). Nothing is slept on: the call
// is parked when signalingConn says it waits.
type gatedConn struct {
	*signalingConn
	drop atomic.Bool
}

func (g *gatedConn) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	if g.drop.Load() {
		g.sent.Add(1)
		return len(b), nil
	}
	return g.signalingConn.WriteToUDP(b, addr)
}

// parkedCall starts call on a client that has used its switch once and waits until the call has sent
// its request and waits for the reply that the gate swallows. The row's arguments must reach the
// switch for that to happen (the same rule as in closeEndsACallWaitingForASilentSwitch).
func parkedCall(t *testing.T, ctx context.Context, call func(context.Context, *Client) error) (*Client, *gatedConn, <-chan error) {
	t.Helper()
	f := escptest.Start(t)
	f.EnableModel(nil)
	c := usedClient(t, f, 30*time.Second) // what the call would wait for without the cancellation: minutes
	conn := &gatedConn{signalingConn: newSignalingConn(c.conn)}
	c.conn = conn
	conn.drop.Store(true)
	res := make(chan error, 1)
	go func() { res <- call(ctx, c) }()
	select {
	case <-conn.waiting: // the call sent its request and waits for a reply that never comes
	case err := <-res:
		t.Fatalf("the call ended with %v before it waited for the silent switch: the row's arguments must reach the switch", err)
	case <-time.After(callBound):
		t.Fatalf("the call neither waited for the switch nor ended within %v", callBound)
	}
	return c, conn, res
}

// resultOf waits for the parked call's result, up to callBound.
func resultOf(t *testing.T, res <-chan error) error {
	t.Helper()
	select {
	case err := <-res:
		return err
	case <-time.After(callBound):
		t.Fatalf("the call was still waiting %v after it was canceled", callBound)
		return nil
	}
}

// errClosedImpliesClosing is the invariant that finishMove and finishDHCP rely on since they look at
// closing() alone: an error that matches ErrClosed means that Close has begun, with the one exception
// of a Client that Dial did not make (the zero value, no stop channel), which refuses before it sends.
func errClosedImpliesClosing(t *testing.T, c *Client, err error) {
	t.Helper()
	if errors.Is(err, ErrClosed) && !c.closing() && c.stop != nil {
		t.Fatalf("got %v, which says the client is closed, but Close has not begun", err)
	}
}

// A call that the caller cancels, with ErrClosed (or an error that wraps it) as the cause, returns the
// context's error and not ErrClosed: the client is open, nothing more is sent, and the next call with
// a fresh context works. It holds for every method of Client that takes a context (the rows of
// closeRows, found by reflection in TestEveryMethodEndsWithItsContextAndClose), parked while it waits
// for the switch: a management write (SetIPConfig, EnableDHCP) reads before it writes, so it is
// parked in the read, before anything is sent that would have to be settled; the cancellation after a
// sent write is TestACallerThatCancelsWithAnyCauseIsSettledLikeAnyCancellation. Every error that
// matches ErrClosed is also one of a client whose Close has begun (errClosedImpliesClosing, the
// invariant that makes closing() the only test in the finish functions).
//
// guarantee: ErrClosed
func TestACallCanceledWithErrClosedAsTheCauseIsNotAClosedClient(t *testing.T) {
	causes := []struct {
		name  string
		cause error
	}{
		{"ErrClosed", ErrClosed},
		{"an error that wraps ErrClosed", fmt.Errorf("shutting down: %w", ErrClosed)},
	}
	for _, row := range closeRows() {
		t.Run(row.name, func(t *testing.T) {
			t.Parallel() // each case has a fake switch and a client of its own
			for _, tc := range causes {
				t.Run(tc.name, func(t *testing.T) {
					ctx, cancel := context.WithCancelCause(context.Background())
					defer cancel(nil)
					c, conn, res := parkedCall(t, ctx, row.call)
					sentWhenCanceling := conn.sent.Load()
					cancel(tc.cause)
					err := resultOf(t, res)
					errClosedImpliesClosing(t, c, err)
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("got %v, want the context's error (context.Canceled)", err)
					}
					if errors.Is(err, ErrClosed) {
						t.Fatalf("got %v: the client was never closed, the caller canceled", err)
					}
					if c.closing() {
						t.Fatal("the client is closing: a cancellation by the caller must leave it open")
					}
					if sent := conn.sent.Load(); sent != sentWhenCanceling {
						t.Errorf("the client sent %d datagram(s) after the cancellation", sent-sentWhenCanceling)
					}
					conn.drop.Store(false)
					if _, err := c.LED(context.Background()); err != nil {
						t.Fatalf("the next call with a fresh context on the same client: %v, want it to work", err)
					}
				})
			}
		})
	}
}

// The other way round: when Close ends the parked call, the call says ErrClosed and Close has begun
// (errClosedImpliesClosing holds for every method), and a Client that Dial did not make (the zero
// value) says ErrClosed for every method without having sent anything: the one place where the
// error and closing() differ, a client with no stop channel that refuses before it sends.
func TestErrClosedImpliesThatCloseHasBegun(t *testing.T) {
	for _, row := range closeRows() {
		t.Run(row.name+" ended by Close", func(t *testing.T) {
			t.Parallel()
			c, conn, res := parkedCall(t, context.Background(), row.call)
			sentWhenClosing := conn.sent.Load()
			closeWithin(t, c, callBound)
			err := resultOf(t, res)
			if !errors.Is(err, ErrClosed) {
				t.Fatalf("got %v, want ErrClosed", err)
			}
			if !c.closing() {
				t.Fatalf("got %v, and Close has not begun", err)
			}
			if sent := conn.sent.Load(); sent != sentWhenClosing {
				t.Errorf("the client sent %d datagram(s) after Close began", sent-sentWhenClosing)
			}
		})
		t.Run(row.name+" on a client Dial did not make", func(t *testing.T) {
			t.Parallel()
			c := &Client{}
			err := row.call(context.Background(), c)
			// A call that checks its own arguments first (SetIPConfig refuses an address that a client
			// of no known network cannot use) says so; any other call says ErrClosed.
			if !errors.Is(err, ErrClosed) && !errors.Is(err, ErrInvalid) {
				t.Fatalf("got %v, want ErrClosed", err)
			}
			if c.stop != nil || c.conn != nil {
				t.Fatalf("a zero client has a stop channel (%v) or a socket (%v): it sent or could send", c.stop, c.conn)
			}
			errClosedImpliesClosing(t, c, err)
		})
	}
}

// The two orders of a caller's cancellation with ErrClosed as the cause and Close. The first cause
// wins, and a parent's cancellation reaches the context of the call before cancel returns, so no
// timing is involved. (a) the caller cancels first: a read returns the context's error, and a
// management write that was sent is cut short anyway, because Close has begun by the time the
// write is settled (closing(), not the cause). (b) Close first: ErrClosed, as before the change.
func TestACallerCancelWithErrClosedAndCloseInEitherOrder(t *testing.T) {
	t.Run("the caller cancels first, then Close: a read returns the context's error", func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		c, _, res := parkedCall(t, ctx, func(ctx context.Context, c *Client) error { _, err := c.Info(ctx); return err })
		cancel(ErrClosed)
		closeWithin(t, c, callBound)
		err := resultOf(t, res)
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrClosed) {
			t.Fatalf("got %v, want the context's error alone: the caller's cancellation came first", err)
		}
	})
	t.Run("Close first, then the caller cancels: ErrClosed", func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(context.Background())
		defer cancel(nil)
		c, _, res := parkedCall(t, ctx, func(ctx context.Context, c *Client) error { _, err := c.Info(ctx); return err })
		closeWithin(t, c, callBound)
		cancel(ErrClosed)
		if err := resultOf(t, res); !errors.Is(err, ErrClosed) {
			t.Fatalf("got %v, want ErrClosed: Close came first", err)
		}
	})
	for _, tc := range []struct {
		name string
		call func(context.Context, *Client) error
	}{
		{"SetIPConfig", func(ctx context.Context, c *Client) error { return c.SetIPConfig(ctx, lostReplyWanted) }},
		{"EnableDHCP", func(ctx context.Context, c *Client) error { return c.EnableDHCP(ctx) }},
	} {
		t.Run("the caller cancels first, then Close: "+tc.name+" that was sent is cut short", func(t *testing.T) {
			f := escptest.Start(t)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var c *Client
			closed := make(chan error, 1)
			f.Configure(func(faults *escptest.Faults) {
				faults.OnSystemSet = escptest.SystemSetLeaves
				faults.AfterSystemSet = func() { // the switch has applied the write
					cancel(ErrClosed)
					go func() { closed <- c.Close() }()
					<-c.stop // Close has begun (it closes the channel before it takes the lock the call holds)
				}
			})
			c, _ = dialLeasing(t, f)
			err := tc.call(ctx, c)
			if !errors.Is(err, ErrClosed) || !errors.Is(err, ErrMoveUnconfirmed) {
				t.Fatalf("got %v, want the cut-short error (ErrClosed and ErrMoveUnconfirmed): Close had begun", err)
			}
			errClosedImpliesClosing(t, c, err)
			if cerr := <-closed; cerr != nil {
				t.Fatalf("Close: %v", cerr)
			}
		})
	}
}

// closedBy tells the cancellation that Close made from every other end of a call. It takes both
// conditions: the unexported cause withStop sets (a caller's own cause never turns into ErrClosed,
// ErrClosed and an error that wraps it included) and closing() of the client (the stop cause is a
// value any logger handler is handed, so a caller can name it: on an open client it is the caller's
// too, TestAStopCauseTakenFromAnotherClientDoesNotCloseAnOpenClient). Only an error turns into
// ErrClosed: a call that succeeded stays a success. The table needs the unexported cause (it does
// not compile against the code that read ErrClosed from the cause; the behavior on a caller's cause
// is pinned by the tests above, which fail against it), and it pins the `err != nil` operand
// against `err == nil` and `true`, and each of the other two operands against `true`.
func TestClosedByTurnsOnlyTheStopOfCloseIntoErrClosed(t *testing.T) {
	failure := errors.New("the call failed")
	tests := []struct {
		name    string
		err     error
		cause   error // nil: the context is not canceled
		closing bool  // Close of the client has begun
		want    error
	}{
		{"the stop of Close turns an error into ErrClosed", failure, errStopped, true, ErrClosed},
		{"the stop of Close leaves a success a success", nil, errStopped, true, nil},
		{"the stop cause on a client that is open is the caller's", failure, errStopped, false, failure},
		{"a caller's cause of ErrClosed is the caller's", failure, ErrClosed, false, failure},
		{"a caller's cause of ErrClosed is the caller's, Close having begun since", failure, ErrClosed, true, failure},
		{"a caller's cause that wraps ErrClosed is the caller's", failure, fmt.Errorf("shutting down: %w", ErrClosed), false, failure},
		{"a caller's own cause is the caller's", failure, errors.New("the caller's marker"), false, failure},
		{"a caller's own cause is the caller's, Close having begun since", failure, errors.New("the caller's marker"), true, failure},
		{"a plain cancellation is the caller's", failure, context.Canceled, false, failure},
		{"a context that is not canceled", failure, nil, false, failure},
		{"a context that is not canceled, Close having begun", failure, nil, true, failure},
		{"a context that is not canceled, a success", nil, nil, false, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{stop: make(chan struct{})}
			if tc.closing {
				close(c.stop)
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			if tc.cause != nil {
				cancel(tc.cause)
			}
			if got := c.closedBy(ctx, tc.err); got != tc.want { //nolint:errorlint // the identity of the value is what is pinned
				t.Fatalf("closedBy = %v, want %v", got, tc.want)
			}
		})
	}
}

// A write that was answered is settled even when Close began before finishMove took the lock: the
// switch took the move, so the client is pointed at the new address, as finishDHCP follows the lease
// of an answered write (TestFinishDHCPFollowsTheLeaseOfAnAnsweredWriteThatCloseOvertook). It pins the
// `err != nil` operand of the condition on closing() (ip.go): without it an answered write on a
// closing client is cut short and the client stays at the old address. The new address differs from
// the old one so that the move is visible.
func TestFinishMovePointsTheClientAtTheNewAddressOfAnAnsweredWriteThatCloseOvertook(t *testing.T) {
	f := escptest.Start(t)
	c := dialFake(t, f, "secret")
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	moved := cfgOf("127.0.0.2", "255.255.0.0", "127.0.0.254")

	err := c.finishMove(context.Background(), moveOutcome{wrote: nil, sent: true, mac: escptest.DefaultMAC(), before: lostReplyBefore, want: moved})

	if !errors.Is(err, ErrClosed) || !errors.Is(err, ErrMoveUnconfirmed) {
		t.Fatalf("finishMove = %v, want the cut-short error (the client is closed and nothing is awaited)", err)
	}
	if want := net.IP(moved.IP.AsSlice()); !c.dest.IP.Equal(want) {
		t.Fatalf("the client is at %v, want the new address %v: the write was answered, so the switch has moved", c.dest.IP, want)
	}
}
