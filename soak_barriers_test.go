package escp

import (
	"context"
	"errors"
	"net"
	"runtime"
	"sync"
	"testing"

	"github.com/davidlukac/escp-go/escptest"
)

// The fake switch is a goroutine of its own: it counts what it did with a datagram after it has read
// and handled it, and that can be after the call that sent the datagram returned. A test that reads
// such a count right after a call, with no reply that comes later, reads it too early on a loaded
// machine (DC-C06; the weekly soak found it, #286).

// afterTheFakeHandledEveryDatagram returns when the fake has handled every datagram that was sent to
// it so far, so that a count of what it did (DroppedSets, WriteCount) is final. It makes another
// client that uses the switch once and waits for its reply: the fake handles the datagrams of every
// client on its one socket in the order they arrived, so the reply of the later request comes after
// the handling of every earlier datagram. It is called after the call under test ended, because the
// key exchange of the new client would replace the session of a client that is still in use.
// Received is no substitute: it counts a datagram when it is read, before it is handled.
//
// The barrier rests on two assumptions. The fake serves one socket in one goroutine and finishes
// handling a datagram before it reads the next. And a datagram whose send has returned is already
// queued at the fake before the datagram of the barrier client, which holds on loopback because the
// delivery happens inside the send; UDP promises no order between two sockets, so on a platform that
// delivers later the count can still be read early, as before the barrier (rarely).
//
// The barrier client's wait is bounded by callBound, not by a short timeout: the bound is never waited
// out when nothing is wrong, and a starved runner must not fail the test for the barrier's own sake.
func afterTheFakeHandledEveryDatagram(t *testing.T, f *escptest.Switch) {
	t.Helper()
	usedClient(t, f, callBound)
}

// lateWrite is the client's socket that holds back the nth datagram written through it and hands it to
// the switch when land is called, from a socket of its own (the client's may be closed by then): a
// datagram that is still in flight when the call that sent it returns. The client sees a send that
// worked.
type lateWrite struct {
	datagramConn
	nth int // the datagram to hold back, 1-based; set by the runner

	mu     sync.Mutex
	writes int
	held   []byte
	heldTo *net.UDPAddr
}

func (l *lateWrite) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	l.mu.Lock()
	l.writes++
	hold := l.writes == l.nth
	if hold {
		l.held, l.heldTo = append([]byte(nil), b...), addr
	}
	l.mu.Unlock()
	if hold {
		return len(b), nil
	}
	return l.datagramConn.WriteToUDP(b, addr)
}

// land sends the held datagram to the switch, and fails the test when there is none.
func (l *lateWrite) land(t *testing.T) {
	t.Helper()
	l.mu.Lock()
	held, to := l.held, l.heldTo
	l.mu.Unlock()
	if held == nil {
		t.Fatalf("the client never wrote datagram %d, so there is none to land", l.nth)
	}
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	if _, err := u.WriteToUDP(held, to); err != nil {
		t.Fatal(err)
	}
}

// A write that was sent, and is still on its way to the switch when the call ends, is counted by the
// time the runner reports: the runner waits for the fake to have handled the datagram (read in
// advance, the count was 0 in the soak under load, 6 times in 3000 runs). The datagram lands after the
// call here, deterministically, and the count is read as soon as the runner returns.
func TestTheRunnerOfTheUnsentWindowsCountsAWriteThatLandsAfterTheCall(t *testing.T) {
	window := windowsAfterTheWrite[0] // the wait for the reply to the write
	for _, write := range managementWrites {
		t.Run(write.name, func(t *testing.T) {
			sent, _, err := runUnsentWindowIn(t, window, endByClose, write.do, &lateWrite{})
			if !errors.Is(err, ErrMoveUnconfirmed) || !errors.Is(err, ErrClosed) {
				t.Errorf("error = %v, want ErrMoveUnconfirmed and ErrClosed: the write was sent and the client closed", err)
			}
			if sent != 1 {
				t.Errorf("the switch counted the write %d time(s), want once: the count was read before the fake handled it", sent)
			}
		})
	}
}

// endedCall leaves behind what every call of the library leaves for a moment: the goroutine that
// withStop starts, readied when the call ends (the release function cancels its context) and not run
// yet. With one processor it cannot run before this returns, as on a loaded runner.
//
// This depends on a detail of the Go scheduler: under GOMAXPROCS=1 the goroutine that release readied
// does not run before the next go statement. If a future Go version runs it earlier, nothing is left
// on its way out when the check looks, and the test below passes against the old check too, without
// saying so: when it starts to pass against the old check, this setup no longer does its job.
func endedCall(t *testing.T) {
	t.Helper()
	previous := runtime.GOMAXPROCS(1)
	t.Cleanup(func() { runtime.GOMAXPROCS(previous) })
	c := &Client{stop: make(chan struct{})}
	_, release := c.withStop(context.Background())
	runtime.Gosched() // the goroutine runs to its select and parks
	release()         // readied, not run
}

// The leak check expects exactly the goroutine of its own, so it waits until the goroutines of the
// tests before it have ended: a call that ended just before it leaves one on its way out, which the
// check used to count (and failed with 2, leaving its own goroutine blocked for every later test).
func TestTheStrayGoroutineCheckIgnoresAGoroutineOfACallThatJustEnded(t *testing.T) {
	endedCall(t)
	t.Run("the check", TestTheLeakCheckSeesAStrayGoroutine)
}
