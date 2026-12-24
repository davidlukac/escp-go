package escp

import (
	"context"
	"fmt"
	"os"
	"runtime/pprof"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/davidlukac/escp-go/escptest"
)

// libraryGoroutines returns the stacks of the goroutines that are running code of this module and
// are not a test: what a client, a discovery or a gate left running. The fake switch is closed
// before this looks, so its serving goroutine is gone too.
func libraryGoroutines(tb testing.TB) []string {
	tb.Helper()
	var profile strings.Builder
	if err := pprof.Lookup("goroutine").WriteTo(&profile, 1); err != nil {
		tb.Fatal(err)
	}
	var left []string
	for stack := range strings.SplitSeq(profile.String(), "\n\n") {
		switch {
		case !strings.Contains(stack, "github.com/davidlukac/escp-go"):
		case strings.Contains(stack, "testing.tRunner"), strings.Contains(stack, "testing.(*T).Run"), strings.Contains(stack, "testing.runTests"):
			// a test, which is running this check, or a parent waiting for it
		default:
			left = append(left, stack)
		}
	}
	return left
}

// soakCycles is how many times the leak test dials, uses and closes a client: a few for every run of
// the suite, more when ESCP_SOAK says so (the weekly soak job sets it).
func soakCycles(t *testing.T) int {
	t.Helper()
	cycles := 20
	if v := os.Getenv("ESCP_SOAK"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			t.Fatalf("ESCP_SOAK=%q is not a positive number", v)
		}
		cycles = n
	}
	return cycles
}

// A client that is used and closed leaves nothing running: not after a read, not after a write whose
// context ends, not against a switch that never answers and a call that is canceled. The goroutines
// are looked at by what they run (code of this module), not counted, so other tests cannot disturb it.
func TestUsedAndClosedClientsLeaveNoGoroutinesBehind(t *testing.T) {
	f := escptest.Start(t)
	f.EnableModel(nil)
	dial := func() *Client {
		return newBoundClient(t, Config{Host: "127.0.0.1", Username: escptest.Username, Password: escptest.Password,
			Timeout: 200 * time.Millisecond, Retries: NoRetries, SwitchPort: f.UDPPort(), BroadcastAddr: escptest.Loopback()})
	}
	ctx := context.Background()
	cycles := soakCycles(t)
	for i := range cycles {
		c := dial()
		if _, err := c.Ports(ctx); err != nil {
			t.Fatal(err)
		}
		short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
		_ = c.SetLED(short, i%2 == 0) // may finish or run out of time: either is fine here
		cancel()
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	f.Mute() // a switch that is gone: every call waits and is canceled
	for range cycles {
		c := dial()
		canceled, cancel := context.WithTimeout(ctx, 30*time.Millisecond)
		_, _ = c.Ports(canceled)
		cancel()
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// a goroutine that is on its way out has no handle to wait for: look until none is left, or give up
	var left []string
	if !awaitUntil(func() bool {
		left = libraryGoroutines(t)
		return len(left) == 0
	}) {
		t.Fatalf("%d goroutine(s) of the library are still running after %d cycles:\n%s", len(left), cycles, strings.Join(left, "\n\n"))
	}
}

// The check itself sees a goroutine that runs code of this module and is not a test, and sees it go.
func TestTheLeakCheckSeesAStrayGoroutine(t *testing.T) {
	checkAStrayGoroutineIsSeen(t, 1)
}

// checkAStrayGoroutineIsSeen starts a goroutine that runs code of this module, expects the leak check
// to find want goroutines (one: its own), and releases it. It takes a testing.TB so that a test can
// run it with a recording one and make it fail (TestAFailedStrayGoroutineCheckReleasesItsGoroutine).
func checkAStrayGoroutineIsSeen(tb testing.TB, want int) {
	tb.Helper()
	// A test that ran before this one leaves goroutines that are on their way out (the one that
	// withStop starts is readied when the call ends and runs when the scheduler gets to it, which on a
	// loaded machine is later than the next test starts). They are not this goroutine: wait for none.
	awaitCondition(tb, "the goroutines of earlier tests to end", func() bool { return len(libraryGoroutines(tb)) == 0 })
	release := make(chan struct{})
	done := make(chan struct{})
	var once sync.Once
	// A failed check must not leave its own goroutine blocked for every later test of the process
	// (TestUsedAndClosedClientsLeaveNoGoroutinesBehind counts it as a leak of its own).
	tb.Cleanup(func() { once.Do(func() { close(release) }) })
	go func() {
		defer close(done)
		<-release
	}()
	if got := libraryGoroutines(tb); len(got) != want {
		tb.Fatalf("a goroutine of this module is blocked, the check found %d, want %d:\n%s", len(got), want, strings.Join(got, "\n\n"))
	}
	once.Do(func() { close(release) })
	<-done
	awaitCondition(tb, "the check to stop seeing the goroutine that ended", func() bool { return len(libraryGoroutines(tb)) == 0 })
}

// recordingTB is the testing.TB that checkAStrayGoroutineIsSeen is run with when it is made to fail: it
// keeps the cleanups and the failure instead of acting on them, and a failure stops the check as
// t.Fatalf does (with a panic that the test recovers, on the same goroutine, so that the stack of the
// check still has the test runner in it, as the leak check expects). Any other method of the embedded
// nil interface panics, which tells that the check began to use something this does not model.
type recordingTB struct {
	testing.TB
	cleanups []func()
	failure  string
}

// stopped is what recordingTB.Fatalf panics with.
type stopped struct{}

func (r *recordingTB) Helper()                   {}
func (r *recordingTB) Cleanup(f func())          { r.cleanups = append(r.cleanups, f) }
func (r *recordingTB) Fatal(args ...any)         { r.Fatalf("%s", fmt.Sprint(args...)) }
func (r *recordingTB) Fatalf(f string, a ...any) { r.failure = fmt.Sprintf(f, a...); panic(stopped{}) }

// runCleanups runs the recorded cleanups, last first, as the testing package does.
func (r *recordingTB) runCleanups() {
	for _, cleanup := range slices.Backward(r.cleanups) {
		cleanup()
	}
}

// A check that fails releases its goroutine through t.Cleanup. Without the release the goroutine stays
// blocked for the rest of the process and TestUsedAndClosedClientsLeaveNoGoroutinesBehind counts it as
// a leak of its own: one failure became a cascade of them (#286). The check is made to fail (it expects
// two goroutines and has one), and the test shows that its goroutine is still there when it has failed,
// and gone once the cleanups ran.
func TestAFailedStrayGoroutineCheckReleasesItsGoroutine(t *testing.T) {
	rec := &recordingTB{}
	t.Cleanup(rec.runCleanups) // a release that is missing leaves the goroutine blocked; this cannot help it, the test fails below
	func() {
		defer func() {
			if r := recover(); r != nil && r != (stopped{}) {
				panic(r)
			}
		}()
		checkAStrayGoroutineIsSeen(rec, 2)
	}()
	if rec.failure == "" {
		t.Fatal("the check did not fail, so this proves nothing about what a failed check leaves behind")
	}
	if got := libraryGoroutines(t); len(got) != 1 {
		t.Fatalf("a failed check should leave its goroutine blocked until its cleanup, found %d goroutine(s)", len(got))
	}
	if len(rec.cleanups) == 0 {
		t.Fatal("the check registered no cleanup, so nothing releases its goroutine") // fail now, not after the wait below
	}
	rec.runCleanups()
	awaitCondition(t, "the goroutine of the failed check to be released by its cleanup", func() bool { return len(libraryGoroutines(t)) == 0 })
	rec.runCleanups() // and again: the release is idempotent (a double close would panic)
}
