package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// exitErrorOf runs the test binary as the helper in mode and returns the error that cmd.Run gives for
// its exit: a real *exec.ExitError, the kind the go tool's run gives, which cannot be built by hand.
func exitErrorOf(t *testing.T, mode string) error {
	t.Helper()
	err := helperCommand(mode)(context.Background(), "x").Run()
	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		t.Fatalf("the helper %q ended with %v, want an exit error", mode, err)
	}
	return err
}

func TestOnlyAnExitWithTheFailureStatusCanBeTheDeadlineOfTheEngine(t *testing.T) {
	deadline := deadlineLog("FuzzA", "120.09")
	cases := []struct {
		name     string
		err      error
		wantPass bool
	}{
		{"exit status 1", exitErrorOf(t, "exit-1"), true},
		{"exit status 1, wrapped", fmt.Errorf("go test: %w", exitErrorOf(t, "exit-1")), true},
		{"exit status 2", exitErrorOf(t, "exit-2"), false},
		{"exit status 3", exitErrorOf(t, "fail"), false},
		{"an error that is no exit at all", errors.New("signal: killed"), false},
		{"a failed write to the output", fmt.Errorf("write: %w", errors.New("broken pipe")), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := &scriptedTool{output: deadline, err: tc.err}
			var out bytes.Buffer
			err := runJob(context.Background(), tool, fuzzJob{pkg: "m", target: "FuzzA", limit: limit120}, &out)
			if tc.wantPass && err != nil {
				t.Errorf("error = %v, want the deadline counted as a pass", err)
			}
			if !tc.wantPass && !errors.Is(err, tc.err) {
				t.Errorf("error = %v, want the error of the tool: %v", err, tc.err)
			}
			if got := strings.Contains(out.String(), "not a failure"); got != tc.wantPass {
				t.Errorf("the run was counted as a pass: %v, want %v; output:\n%s", got, tc.wantPass, out.String())
			}
		})
	}
}
