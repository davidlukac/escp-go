package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

// deadlineTolerance is how far before the time limit the engine's own figure may fall and still count
// as the limit: the engine reports the elapsed time of the target with two decimals, and its clock
// starts a moment after the one that gave the limit. The three failures this rule was written for
// reported 120.08 s, 120.09 s and 120.10 s for a limit of 120 s.
const deadlineTolerance = 250 * time.Millisecond

// deadlineText is the line the fuzz engine prints under the name of a target whose run ended at its
// time limit in the middle of an iteration, and nothing else (the engine's error, indented by the
// test framework).
const deadlineText = "    context deadline exceeded"

// goTestFailure is the exit code of `go test` for a test, a fuzz target included, that failed. A run
// that ended any other way (a signal, a failed start or write) is not the engine reaching its time limit.
const goTestFailure = 1

// failEnd is the line the test framework prints after the failure text of a target.
const failEnd = "FAIL"

// failMarker starts the line that names a failed test, a subtest of the target included.
const failMarker = "--- FAIL"

// crashMarkers are the texts the fuzz engine prints for a real failure: a failing input that it wrote
// under testdata/fuzz, and a failure of a seed corpus entry. Either one means the run found a defect
// whatever else the output says.
var crashMarkers = []string{"Failing input written", "failure while testing seed corpus"}

// fuzzJob names one fuzz run: the package, the target and the time limit it was given.
type fuzzJob struct {
	pkg    string
	target string
	limit  time.Duration
}

// runJob fuzzes one target and decides what its exit means: nil for a clean run, and also for a run
// that exited with the failure status of the go tool and only reached its own time limit
// (deadlineOnly), the error of the go tool for everything else, any other kind of error (a signal, a
// failed write) included. The output of the tool is passed on to out as it comes and kept to be read
// by the decision.
func runJob(ctx context.Context, tool goTool, job fuzzJob, out io.Writer) error {
	// A corpus that cannot be listed leaves the decision without its evidence: the run fails as before.
	before, beforeErr := tool.inputs(ctx, job.pkg, job.target)
	var kept strings.Builder
	err := tool.fuzz(ctx, job.pkg, job.target, job.limit, io.MultiWriter(out, &kept))
	if err == nil || beforeErr != nil || !exitedWithFailure(err) {
		return err
	}
	after, afterErr := tool.inputs(ctx, job.pkg, job.target)
	if afterErr != nil || !deadlineOnly(job.target, kept.String(), job.limit, newInputs(before, after)) {
		return err
	}
	_, _ = fmt.Fprintf(out, "fuzzrun: %s %s reached its time limit without a failing input: not a failure\n", job.pkg, job.target)
	return nil
}

// exitedWithFailure reports whether err says the go tool ran to its end and exited with the status of a
// failed test.
func exitedWithFailure(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == goTestFailure
}

// newInputs returns the names in after that are not in before.
func newInputs(before, after []string) []string {
	var added []string
	for _, name := range after {
		if !slices.Contains(before, name) {
			added = append(added, name)
		}
	}
	return added
}

// deadlineOnly reports whether a failed run of target was only the engine reaching the time limit:
// the one failure in the output is the deadline text of the target, at or after the limit (less the
// tolerance), no failing input or seed corpus failure is mentioned, and no new file (added) appeared in
// the corpus of the target. It is a pure function of its arguments and fails closed: an output it
// cannot read completely is a failure.
func deadlineOnly(target, output string, limit time.Duration, added []string) bool {
	if len(added) > 0 || mentionsACrash(output) {
		return false
	}
	elapsed, ok := deadlineElapsed(target, output)
	return ok && elapsed >= limit-deadlineTolerance
}

// mentionsACrash reports whether the output carries a text of a real failure.
func mentionsACrash(output string) bool {
	for _, marker := range crashMarkers {
		if strings.Contains(output, marker) {
			return true
		}
	}
	return false
}

// deadlineElapsed reads the elapsed time the engine reports for target when the only failure in the
// output is the deadline: exactly one line that names a failed test, it is the line of target with its
// time, the next line is the deadline text and the one after it ends the failure. A deadline text
// anywhere else (a line the test itself logged, a subtest's failure) is not read.
func deadlineElapsed(target, output string) (time.Duration, bool) {
	line := regexp.MustCompile(`^` + failMarker + `: ` + regexp.QuoteMeta(target) + ` \(([0-9]+\.[0-9]+)s\)$`)
	lines := strings.Split(strings.ReplaceAll(output, "\r\n", "\n"), "\n")
	var elapsed time.Duration
	found := false
	for i, text := range lines {
		if !strings.Contains(text, failMarker) {
			continue
		}
		m := line.FindStringSubmatch(text)
		if found || m == nil || i+2 >= len(lines) || lines[i+1] != deadlineText || lines[i+2] != failEnd {
			return 0, false
		}
		d, err := time.ParseDuration(m[1] + "s")
		if err != nil {
			return 0, false
		}
		elapsed, found = d, true
	}
	return elapsed, found
}
