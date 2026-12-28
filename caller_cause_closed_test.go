package escp

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/davidlukac/escp-go/escptest"
)

// The cause a caller gives its own context is the caller's: ErrClosed means that Close has begun and
// nothing else (#270). A caller that cancels with context.WithCancelCause and escp.ErrClosed (or an
// error that wraps it) as the cause used to be told ErrClosed by closedBy although the client was
// open, and a management write that was already sent was cut short and not settled (no probe, no
// lease wait, the client left at its old address). Now every cause behaves like a plain cancellation:
// the write is settled like in TestSetIPConfigSettlesWhenTheCallIsCanceledAfterTheWrite and
// TestEnableDHCPSettlesWhenTheCallIsCanceledAfterTheWrite, which is the same moment: the caller ends
// the call right after the switch applied the write. The first two causes fail against the code of
// v0.11.0; the other two are controls.
//
// DC-L08 (the library's own signal is unexported, the exported one is only what the caller is told),
// DC-L02 (the write was sent, so it is settled), DC-C05 (a first argument can be wrong).
func TestACallerThatCancelsWithAnyCauseIsSettledLikeAnyCancellation(t *testing.T) {
	causes := []struct {
		name  string
		cause error
	}{
		{"ErrClosed", ErrClosed},
		{"an error that wraps ErrClosed", fmt.Errorf("shutting down: %w", ErrClosed)},
		{"an error of the caller", errors.New("the caller's own marker")},
		{"no cause (a plain cancellation)", nil},
	}
	for _, tc := range causes {
		t.Run("SetIPConfig, cause: "+tc.name, func(t *testing.T) {
			f := escptest.Start(t)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			var receivedAtWrite atomic.Int64
			f.Configure(func(faults *escptest.Faults) {
				faults.OnSystemSet = escptest.SystemSetLeaves
				faults.AfterSystemSet = func() {
					receivedAtWrite.Store(int64(f.Received()))
					cancel(tc.cause)
				}
			})
			c := dialFake(t, f, "secret")
			if err := c.SetIPConfig(ctx, lostReplyWanted); err != nil {
				t.Fatalf("the switch has the new settings, so the call must succeed (the write is settled like after any cancellation): %v", err)
			}
			if c.closing() {
				t.Fatal("the client was never closed: the test did not make the state it describes")
			}
			if got := int64(f.Received()); got <= receivedAtWrite.Load() {
				t.Fatal("the switch received nothing after the write: the probe that settles the write did not run")
			}
			if n := f.WriteCount(); n != 1 {
				t.Fatalf("the write must be sent once, got %d", n)
			}
			if want := lostReplyWanted.IP.String(); c.dest.IP.String() != want {
				t.Fatalf("the client is at %v, want the new address %v", c.dest.IP, want)
			}
			if c.alsoFrom != nil {
				t.Fatalf("alsoFrom = %v after the settle, want nil", c.alsoFrom)
			}
		})
		t.Run("EnableDHCP, cause: "+tc.name, func(t *testing.T) {
			f := escptest.Start(t)
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			f.Configure(func(f *escptest.Faults) {
				f.OnSystemSet = escptest.SystemSetLeaves
				f.AfterSystemSet = func() { cancel(tc.cause) }
			})
			c, lookups := dialLeasing(t, f)
			if err := c.EnableDHCP(ctx); err != nil {
				t.Fatalf("the switch leases, so the call must succeed (the lease is awaited like after any cancellation): %v", err)
			}
			if c.closing() {
				t.Fatal("the client was never closed: the test did not make the state it describes")
			}
			if *lookups != 1 {
				t.Fatalf("EnableDHCP looked the switch up %d time(s) for a lease, want 1", *lookups)
			}
		})
	}
}
