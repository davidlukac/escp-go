// Command fuzzrun runs every fuzz target of the module for a number of seconds each (default 30).
// The seed corpora (testdata/fuzz) already run as ordinary tests in `make test`; this explores
// beyond them. A failure leaves its input under the package's testdata/fuzz: commit it with the fix.
// A run that ends only because the fuzz engine reached the time limit it was given (its own
// "context deadline exceeded", no failing input, no new file under testdata/fuzz) is not a failure.
// It is a build tool of this repository, not part of the API.
//
//	go run ./internal/fuzzrun [SECONDS]
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Exit codes of the command.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

// defaultSeconds is how long each target is fuzzed when the command line names no number.
const defaultSeconds = 30

// fuzzPrefix starts the name of every fuzz target (the go tool's rule).
const fuzzPrefix = "Fuzz"

// corpusDir is where the go tool keeps the inputs of a fuzz target, relative to its package.
const corpusDir = "testdata/fuzz"

// goTool is what the command needs from the go tool; tests replace it.
type goTool interface {
	// packages lists the import paths of the module.
	packages(ctx context.Context) ([]string, error)
	// targets lists the names of the fuzz targets of one package.
	targets(ctx context.Context, pkg string) ([]string, error)
	// inputs lists the names of the files under the testdata/fuzz directory of target in pkg (none when
	// the directory does not exist): a run that finds a failure writes its input there.
	inputs(ctx context.Context, pkg, target string) ([]string, error)
	// fuzz runs one target for d, writing the tool's output to out.
	fuzz(ctx context.Context, pkg, target string, d time.Duration, out io.Writer) error
}

// main is the process entry point.
//
// coverage: ignore - process entry point; run holds all the logic and is tested.
func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, execTool{command: exec.CommandContext, readDir: os.ReadDir}))
}

// run is the whole command: args are the command line without the program name.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, tool goTool) int {
	secs := defaultSeconds
	switch len(args) {
	case 0:
	case 1:
		n, err := strconv.Atoi(args[0])
		if err != nil || n < 1 {
			_, _ = fmt.Fprintf(stderr, "fuzzrun: %q is not a number of seconds\n", args[0])
			return exitUsage
		}
		secs = n
	default:
		_, _ = fmt.Fprintln(stderr, "usage: fuzzrun [SECONDS]")
		return exitUsage
	}
	pkgs, err := tool.packages(ctx)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "fuzzrun: listing the packages: %v\n", err)
		return exitFailure
	}
	status := exitOK
	for _, pkg := range pkgs {
		targets, err := tool.targets(ctx, pkg)
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "fuzzrun: listing the tests of %s: %v\n", pkg, err)
			status = exitFailure
			continue
		}
		for _, target := range targets {
			_, _ = fmt.Fprintf(stdout, "== %s %s (%ds)\n", pkg, target, secs)
			job := fuzzJob{pkg: pkg, target: target, limit: time.Duration(secs) * time.Second}
			if err := runJob(ctx, tool, job, stdout); err != nil {
				_, _ = fmt.Fprintf(stderr, "fuzzrun: %s %s failed: %v\n", pkg, target, err)
				status = exitFailure
			}
		}
	}
	return status
}

// fuzzTargets picks the fuzz targets out of the output of `go test -list`.
func fuzzTargets(listing string) []string {
	var out []string
	for line := range strings.SplitSeq(listing, "\n") {
		if name := strings.TrimSpace(line); strings.HasPrefix(name, fuzzPrefix) {
			out = append(out, name)
		}
	}
	return out
}

// execTool is the go tool of this machine; command builds the processes it starts and readDir reads a
// directory (tests replace both).
type execTool struct {
	command func(ctx context.Context, name string, args ...string) *exec.Cmd
	readDir func(name string) ([]os.DirEntry, error)
}

func (t execTool) packages(ctx context.Context) ([]string, error) {
	out, err := t.command(ctx, "go", "list", "./...").Output()
	if err != nil {
		return nil, err
	}
	return strings.Fields(string(out)), nil
}

func (t execTool) targets(ctx context.Context, pkg string) ([]string, error) {
	out, err := t.command(ctx, "go", "test", "-list", "^"+fuzzPrefix, pkg).Output()
	if err != nil {
		return nil, err
	}
	return fuzzTargets(string(out)), nil
}

func (t execTool) inputs(ctx context.Context, pkg, target string) ([]string, error) {
	out, err := t.command(ctx, "go", "list", "-f", "{{.Dir}}", pkg).Output()
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return nil, fmt.Errorf("go list gave no directory for %s", pkg)
	}
	entries, err := t.readDir(filepath.Join(dir, filepath.FromSlash(corpusDir), target))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, nil
}

func (t execTool) fuzz(ctx context.Context, pkg, target string, d time.Duration, out io.Writer) error {
	cmd := t.command(ctx, "go", "test", pkg, "-run", "^$", "-fuzz", "^"+target+"$", "-fuzztime", d.String())
	cmd.Stdout, cmd.Stderr = out, out
	return cmd.Run()
}
