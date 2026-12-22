package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// goldenLog reads a log of testdata. The three deadline logs are the real output of the weekly fuzz
// runs that failed (2026-11-18, 2026-12-03 and 2026-12-16), cut to the last progress lines and
// the failure block, with the timestamps of the CI log removed. The two crash logs are the real output
// of go1.27.3 for a target with a failing input and a target with a failing seed corpus entry.
func goldenLog(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// deadlineLog is the output of a run of target that ended at the deadline of the engine, after the
// given elapsed time as the engine prints it.
func deadlineLog(target, elapsed string) string {
	return "fuzz: elapsed: 2m0s, execs: 100 (0/sec), new interesting: 1 (total: 2)\n" +
		"--- FAIL: " + target + " (" + elapsed + "s)\n" +
		"    context deadline exceeded\n" +
		"FAIL\n" +
		"exit status 1\n" +
		"FAIL\tm\t" + elapsed + "s\n"
}

const limit120 = 120 * time.Second

func TestTheDeadlineOfTheEngineIsAPassAndAFailureWithAnInputIsNot(t *testing.T) {
	deadlineGolden := func(target string) string { return goldenLog(t, "deadline-"+target+".txt") }
	cases := []struct {
		name   string
		target string
		output string
		limit  time.Duration
		added  []string
		want   bool
	}{
		{"real log of 2026-12-16", "FuzzRSASessionTLVRoundTrip", deadlineGolden("FuzzRSASessionTLVRoundTrip"), limit120, nil, true},
		{"real log of 2026-12-03", "FuzzParseCompatibility", deadlineGolden("FuzzParseCompatibility"), limit120, nil, true},
		{"real log of 2026-11-18", "FuzzNumericDecoders", deadlineGolden("FuzzNumericDecoders"), limit120, nil, true},
		{"real log, an empty list of new files", "FuzzNumericDecoders", deadlineGolden("FuzzNumericDecoders"), limit120, []string{}, true},
		{"real crash with a failing input", "FuzzBoom", goldenLog(t, "crash-failing-input.txt"), limit120, []string{"b303025052753c0f"}, false},
		{"real crash with a failing input, no new file seen", "FuzzBoom", goldenLog(t, "crash-failing-input.txt"), limit120, nil, false},
		{"real crash, even at the time limit", "FuzzBoom", strings.Replace(goldenLog(t, "crash-failing-input.txt"), "(0.09s)", "(120.09s)", 1), limit120, nil, false},
		{"real seed corpus failure", "FuzzSeed", goldenLog(t, "crash-seed-corpus.txt"), limit120, nil, false},
		{"deadline and a new file", "FuzzNumericDecoders", deadlineGolden("FuzzNumericDecoders"), limit120, []string{"0a1b2c"}, false},
		{"deadline and a failing input line", "FuzzNumericDecoders", deadlineGolden("FuzzNumericDecoders") + "    Failing input written to testdata/fuzz/FuzzNumericDecoders/0a1b2c\n", limit120, nil, false},
		{"deadline and a seed corpus failure line", "FuzzNumericDecoders", "failure while testing seed corpus entry: FuzzNumericDecoders/seed#0\n" + deadlineGolden("FuzzNumericDecoders"), limit120, nil, false},
		{"deadline at 5 s of 120 s", "FuzzNumericDecoders", strings.Replace(deadlineGolden("FuzzNumericDecoders"), "(120.09s)", "(5.00s)", 1), limit120, nil, false},
		{"deadline at 5 s of a limit of 5 s", "T", deadlineLog("T", "5.01"), 5 * time.Second, nil, true},
		{"exactly the limit", "T", deadlineLog("T", "120.00"), limit120, nil, true},
		{"just inside the tolerance", "T", deadlineLog("T", "119.75"), limit120, nil, true},
		{"just outside the tolerance", "T", deadlineLog("T", "119.74"), limit120, nil, false},
		{"a second late", "T", deadlineLog("T", "121.00"), limit120, nil, true},
		{"the same figure for a limit that is longer", "T", deadlineLog("T", "119.75"), 121 * time.Second, nil, false},
		{"a figure too large for a duration", "T", deadlineLog("T", "99999999999999999999.00"), limit120, nil, false},
		{"empty output", "T", "", limit120, nil, false},
		{"the text alone", "T", "    context deadline exceeded\n", limit120, nil, false},
		{"no elapsed time on the failure line", "T", "--- FAIL: T\n    context deadline exceeded\nFAIL\n", limit120, nil, false},
		{"no deadline at all, with a limit below the tolerance", "T", "ok\n", 100 * time.Millisecond, nil, false},
		{"a failure line of another target", "T", deadlineLog("Other", "120.09"), limit120, nil, false},
		{"a target whose name starts with this one", "T", deadlineLog("TX", "120.09"), limit120, nil, false},
		{"a target whose name ends with this one", "T", strings.Replace(deadlineLog("T", "120.09"), "--- FAIL: T", "--- FAIL: XT", 1), limit120, nil, false},
		{"a name that only a pattern could match", "A.B", deadlineLog("A_B", "120.09"), limit120, nil, false},
		{"the name of the target with a dot", "A.B", deadlineLog("A.B", "120.09"), limit120, nil, true},
		{"text before the failure line", "T", strings.Replace(deadlineLog("T", "120.09"), "--- FAIL", "log: --- FAIL", 1), limit120, nil, false},
		{"an indented failure line of the target", "T", strings.Replace(deadlineLog("T", "120.09"), "--- FAIL", "    --- FAIL", 1), limit120, nil, false},
		{"text after the time on the failure line", "T", strings.Replace(deadlineLog("T", "120.09"), "s)\n", "s) extra\n", 1), limit120, nil, false},
		{"a test log line with the text before the failure", "T", "    context deadline exceeded\n--- FAIL: T (120.09s)\n    something else\nFAIL\n", limit120, nil, false},
		{"another failure text under the failure line", "T", "--- FAIL: T (120.09s)\n    something else\n    context deadline exceeded\nFAIL\n", limit120, nil, false},
		{"the text indented differently", "T", "--- FAIL: T (120.09s)\n\tcontext deadline exceeded\nFAIL\n", limit120, nil, false},
		{"the text with more after it on its line", "T", "--- FAIL: T (120.09s)\n    context deadline exceeded: boom\nFAIL\n", limit120, nil, false},
		{"a failure that does not end", "T", "--- FAIL: T (120.09s)\n    context deadline exceeded\nok\n", limit120, nil, false},
		{"a subtest failure besides", "T", "--- FAIL: T (120.09s)\n    --- FAIL: T (0.00s)\n        t_test.go:6: boom\n    context deadline exceeded\nFAIL\n", limit120, nil, false},
		{"an indented failure line of a subtest after the block", "T", deadlineLog("T", "120.09") + "    --- FAIL: T/sub (0.00s)\n", limit120, nil, false},
		{"a second failure line of the target", "T", deadlineLog("T", "120.09") + deadlineLog("T", "120.09"), limit120, nil, false},
		{"another test failed besides", "T", deadlineLog("T", "120.09") + "--- FAIL: TestOther (0.00s)\n    boom\nFAIL\n", limit120, nil, false},
		{"output cut after the failure line", "T", "--- FAIL: T (120.09s)", limit120, nil, false},
		{"output cut after the failure line and its new line", "T", "--- FAIL: T (120.09s)\n", limit120, nil, false},
		{"output cut after the text", "T", "--- FAIL: T (120.09s)\n    context deadline exceeded", limit120, nil, false},
		{"output cut after the text and its new line", "T", "--- FAIL: T (120.09s)\n    context deadline exceeded\n", limit120, nil, false},
		{"output that ends with the failure end and no new line", "T", "--- FAIL: T (120.09s)\n    context deadline exceeded\nFAIL", limit120, nil, true},
		{"output with carriage returns", "T", strings.ReplaceAll(deadlineLog("T", "120.09"), "\n", "\r\n"), limit120, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := deadlineOnly(tc.target, tc.output, tc.limit, tc.added); got != tc.want {
				t.Errorf("deadlineOnly = %v, want %v for:\n%s", got, tc.want, tc.output)
			}
		})
	}
}

func TestOnlyTheNamesThatAreNewAreReported(t *testing.T) {
	cases := []struct {
		name          string
		before, after []string
		want          []string
	}{
		{"nothing before or after", nil, nil, nil},
		{"the same files", []string{"a", "b"}, []string{"a", "b"}, nil},
		{"a new file", []string{"a"}, []string{"a", "b"}, []string{"b"}},
		{"all new", nil, []string{"a", "b"}, []string{"a", "b"}},
		{"a file gone", []string{"a", "b"}, []string{"a"}, nil},
		{"one gone, one new", []string{"a"}, []string{"b"}, []string{"b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := newInputs(tc.before, tc.after); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("newInputs(%v, %v) = %v, want %v", tc.before, tc.after, got, tc.want)
			}
		})
	}
}

// scriptedTool is the go tool for the decision: fuzz prints output and fails with err, and the first
// listing of the corpus answers before and the second after. The listing of packages and targets is the
// embedded tool's.
type scriptedTool struct {
	goTool
	output        string
	err           error
	before, after []string
	beforeErr     error
	afterErr      error
	listings      int
	asked         []fuzzJob
}

func (s *scriptedTool) inputs(context.Context, string, string) ([]string, error) {
	s.listings++
	if s.listings == 1 {
		return s.before, s.beforeErr
	}
	return s.after, s.afterErr
}

func (s *scriptedTool) fuzz(_ context.Context, pkg, target string, d time.Duration, out io.Writer) error {
	s.asked = append(s.asked, fuzzJob{pkg: pkg, target: target, limit: d})
	_, _ = out.Write([]byte(s.output))
	return s.err
}

func TestARunThatOnlyReachedItsTimeLimitIsNotAFailure(t *testing.T) {
	failed := exitErrorOf(t, "exit-1")
	deadline := deadlineLog("FuzzA", "120.09")
	cases := []struct {
		name      string
		tool      scriptedTool
		wantErr   bool
		wantPass  bool // the line that says the run was counted as a pass
		wantLists int
	}{
		{"a clean run", scriptedTool{output: "ok\n"}, false, false, 1},
		{"a clean run when the corpus cannot be listed", scriptedTool{output: "ok\n", beforeErr: errors.New("no dir"), afterErr: errors.New("no dir")}, false, false, 1},
		{"the deadline and no new file", scriptedTool{output: deadline, err: failed, before: []string{"a"}, after: []string{"a"}}, false, true, 2},
		{"the deadline and no corpus at all", scriptedTool{output: deadline, err: failed}, false, true, 2},
		{"the deadline and a new file", scriptedTool{output: deadline, err: failed, before: []string{"a"}, after: []string{"a", "b"}}, true, false, 2},
		{"the deadline before the limit", scriptedTool{output: deadlineLog("FuzzA", "5.00"), err: failed}, true, false, 2},
		{"the deadline when the corpus could not be listed first", scriptedTool{output: deadline, err: failed, beforeErr: errors.New("no dir")}, true, false, 1},
		{"the deadline when the corpus could not be listed after", scriptedTool{output: deadline, err: failed, afterErr: errors.New("no dir")}, true, false, 2},
		{"a crash", scriptedTool{output: goldenLog(t, "crash-failing-input.txt"), err: failed}, true, false, 2},
		{"a failure without any text", scriptedTool{err: failed}, true, false, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := tc.tool
			var out bytes.Buffer
			job := fuzzJob{pkg: "m", target: "FuzzA", limit: limit120}
			err := runJob(context.Background(), &tool, job, &out)
			if (err != nil) != tc.wantErr || (tc.wantErr && !errors.Is(err, failed)) {
				t.Errorf("error = %v, want an error: %v", err, tc.wantErr)
			}
			if got := strings.Contains(out.String(), "not a failure"); got != tc.wantPass {
				t.Errorf("the run was counted as a pass: %v, want %v; output:\n%s", got, tc.wantPass, out.String())
			}
			if !strings.HasPrefix(out.String(), tc.tool.output) {
				t.Errorf("the output of the tool is not passed on unchanged first:\n%s", out.String())
			}
			if tool.listings != tc.wantLists {
				t.Errorf("the corpus was listed %d times, want %d", tool.listings, tc.wantLists)
			}
			if want := []fuzzJob{job}; !reflect.DeepEqual(tool.asked, want) {
				t.Errorf("the tool was asked for %v, want %v", tool.asked, want)
			}
		})
	}
}

func TestTheDeadlineOfOneTargetDoesNotFailTheRunAndACrashStillDoes(t *testing.T) {
	cases := []struct {
		name     string
		output   string
		err      error
		wantCode int
	}{
		{"deadline", deadlineLog("FuzzA", "120.05"), exitErrorOf(t, "exit-1"), exitOK},
		{"crash", goldenLog(t, "crash-failing-input.txt"), exitErrorOf(t, "exit-1"), exitFailure},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := &scriptedTool{
				goTool: &fakeTool{pkgs: []string{"m"}, targetsOf: map[string][]string{"m": {"FuzzA"}}},
				output: tc.output, err: tc.err,
			}
			var o, e bytes.Buffer
			code := run(context.Background(), []string{"120"}, &o, &e, tool)
			errOut := e.String()
			if code != tc.wantCode {
				t.Errorf("exit code %d, want %d (stderr %q)", code, tc.wantCode, errOut)
			}
		})
	}
}

// directoryCommand is execTool.command for the tests of inputs: the "go list" it starts prints dir.
func directoryCommand(dir string, asked *[]string) func(context.Context, string, ...string) *exec.Cmd {
	return func(ctx context.Context, name string, args ...string) *exec.Cmd {
		*asked = append([]string{name}, args...)
		cmd := exec.CommandContext(ctx, os.Args[0], dir)
		cmd.Env = append(os.Environ(), helperEnv+"=echo")
		return cmd
	}
}

func TestTheGoToolListsTheInputsOfATargetFromItsPackageDirectory(t *testing.T) {
	pkgDir := t.TempDir()
	corpus := filepath.Join(pkgDir, "testdata", "fuzz", "FuzzA")
	if err := os.MkdirAll(corpus, 0o750); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"b", "a"} { // subtests: the files of the fixture, not cases
		if err := os.WriteFile(filepath.Join(corpus, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(pkgDir, "testdata", "fuzz", "FuzzOther"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pkgDir, "testdata", "fuzz", "FuzzOther", "z"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name    string
		target  string
		want    []string
		wantErr bool
	}{
		{"the files of the target", "FuzzA", []string{"a", "b"}, false},
		{"a target without a directory", "FuzzNone", nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			got, err := execTool{command: directoryCommand(pkgDir+"\n", &asked), readDir: os.ReadDir}.inputs(context.Background(), "m/p", tc.target)
			if (err != nil) != tc.wantErr || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("inputs = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
			if want := []string{"go", "list", "-f", "{{.Dir}}", "m/p"}; !reflect.DeepEqual(asked, want) {
				t.Errorf("the go tool was asked %v, want %v", asked, want)
			}
		})
	}
}

func TestTheGoToolReportsADirectoryItCannotRead(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		want    []string
		wantErr bool
	}{
		{"no such directory", fs.ErrNotExist, nil, false},
		{"permission denied", fs.ErrPermission, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var asked []string
			var read string
			tool := execTool{
				command: directoryCommand(filepath.Join("pkg", "dir"), &asked),
				readDir: func(name string) ([]os.DirEntry, error) { read = name; return nil, tc.err },
			}
			got, err := tool.inputs(context.Background(), "m", "FuzzA")
			if (err != nil) != tc.wantErr || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("inputs = %v, %v; want %v, error %v", got, err, tc.want, tc.wantErr)
			}
			if want := filepath.Join("pkg", "dir", "testdata", "fuzz", "FuzzA"); read != want {
				t.Errorf("the directory read was %q, want %q", read, want)
			}
		})
	}
}

func TestTheGoToolRefusesAnInputsListingWhoseCommandFailed(t *testing.T) {
	dir := t.TempDir()
	var asked []string
	cmd := directoryCommand(dir, &asked)
	failing := func(ctx context.Context, name string, args ...string) *exec.Cmd {
		c := cmd(ctx, name, args...)
		c.Env = append(c.Env, helperEnv+"=echo-fail") // the last entry of a name wins
		return c
	}
	if got, err := (execTool{command: failing, readDir: os.ReadDir}).inputs(context.Background(), "m", "FuzzA"); err == nil || got != nil {
		t.Errorf("inputs = %v, %v; want an error: go list failed after it printed a directory", got, err)
	}
}

func TestTheGoToolRefusesAnInputsListingWithoutADirectory(t *testing.T) {
	cases := []struct {
		name string
		mode string
	}{
		{"go list fails", "fail"},
		{"go list prints nothing", "silent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := execTool{command: helperCommand(tc.mode), readDir: os.ReadDir}.inputs(context.Background(), "m", "FuzzA")
			if err == nil || got != nil {
				t.Errorf("inputs = %v, %v; want an error", got, err)
			}
		})
	}
}
