//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
)

// TestARunKilledBySignalIsNoDeadlineEvenWithTheWholeBlock needs a Unix system: a process killed by a
// signal has the exit code -1 there, while Windows reports 1 for a terminated process.
func TestARunKilledBySignalIsNoDeadlineEvenWithTheWholeBlock(t *testing.T) {
	killed := exitErrorOf(t, "kill")
	if exit, _ := errors.AsType[*exec.ExitError](killed); exit.ExitCode() != -1 {
		t.Fatalf("the killed helper has the exit code %d, want -1", exit.ExitCode())
	}
	tool := &scriptedTool{output: deadlineLog("FuzzA", "120.09"), err: killed}
	var out bytes.Buffer
	err := runJob(context.Background(), tool, fuzzJob{pkg: "m", target: "FuzzA", limit: limit120}, &out)
	if !errors.Is(err, killed) {
		t.Errorf("error = %v, want the error of the tool: %v", err, killed)
	}
	if strings.Contains(out.String(), "not a failure") {
		t.Errorf("a run killed by a signal was counted as a pass; output:\n%s", out.String())
	}
}
