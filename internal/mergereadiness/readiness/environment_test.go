package readiness

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The documentation of Run and of the package says that the command reads no environment variable and
// nothing else than the file named on its command line. TestRunDoesNotReadTheEnvironment shows it for one
// name; this test shows it for every name, by reading the sources of the command (this package and the
// main.go above it, never the test files) and refusing anything that could reach the environment or another
// file: every import must be one of the list below, and every use of package os must be one of the list of
// uses below, in the function that is named. A new import or a new use fails the test, and the person who
// adds it decides, here, whether the sentence of the documentation still holds, and changes one of the two.

// allowedImports are the packages the sources of the command import: none of them reads the environment
// (flag reads the command line it is given), and the standard streams and the file of the description come
// through os.
var allowedImports = []string{
	"errors", "flag", "fmt", "html", "io", "os", "slices", "strings", "unicode",
	"github.com/davidlukac/escp-go/internal/mergereadiness/readiness",
}

// allowedUses are the uses of package os, each as "function: os.Name": the description is opened by
// readBody, and main passes the command line and the standard output to Run and exits with its status.
var allowedUses = []string{
	"readBody: os.Open",
	"main: os.Args",
	"main: os.Exit",
	"main: os.Stdout",
}

// forbiddenReads names what a reader of the documentation expects to be impossible, for the messages.
const forbiddenReads = "the documentation says the command reads no environment variable and no file but the one named on its command line"

// sourceProblems parses one non-test source file and lists what it does that the documentation does not
// allow: an import that is not in imports, a dot import or a renamed import of os, and a use of package os
// that is not in uses.
func sourceProblems(name, source string, imports, uses []string) []string {
	file, err := parser.ParseFile(token.NewFileSet(), name, source, 0)
	if err != nil {
		return []string{fmt.Sprintf("%s does not parse: %v", name, err)}
	}
	var problems []string
	osName := "os"
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: an import path that cannot be read: %s", name, spec.Path.Value))
			continue
		}
		if !slices.Contains(imports, path) {
			problems = append(problems, fmt.Sprintf("%s: imports %q, which is not on the list (%s)", name, path, forbiddenReads))
		}
		if path != "os" || spec.Name == nil {
			continue
		}
		if spec.Name.Name == "." {
			problems = append(problems, fmt.Sprintf("%s: a dot import of os hides what it uses", name))
		}
		osName = spec.Name.Name
	}
	for _, decl := range file.Decls {
		function := "(outside a function)"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			function = fn.Name.Name
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == osName {
				if use := function + ": os." + selector.Sel.Name; !slices.Contains(uses, use) {
					problems = append(problems, fmt.Sprintf("%s: %s is not on the list of uses of os (%s)", name, use, forbiddenReads))
				}
			}
			return true
		})
	}
	return problems
}

// sourceFiles are the non-test Go files of the directory.
func sourceFiles(t *testing.T, dir string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var sources []string
	for _, file := range files {
		if !strings.HasSuffix(file, "_test.go") {
			sources = append(sources, file)
		}
	}
	if len(sources) == 0 {
		t.Fatalf("no source file in %s", dir)
	}
	return sources
}

// guarantee: Run
func TestTheCommandReadsNoEnvironmentVariableAndNoFileButTheDescription(t *testing.T) {
	// The command is this package and the main.go of the directory above it.
	if _, err := os.Stat(filepath.Join("..", "main.go")); err != nil {
		t.Fatalf("the main.go of the command is not one level above the package: %v", err)
	}
	var sources []string
	for _, dir := range []string{".", ".."} { // subtests: collects the files, each of which runs as a subtest below
		sources = append(sources, sourceFiles(t, dir)...)
	}
	for _, source := range sources {
		t.Run(filepath.ToSlash(source), func(t *testing.T) {
			text, err := os.ReadFile(source)
			if err != nil {
				t.Fatal(err)
			}
			for _, problem := range sourceProblems(source, string(text), allowedImports, allowedUses) {
				t.Error(problem)
			}
		})
	}
}

// The check above is a program of its own, and a check that nothing makes fail proves nothing: each of the
// ways to read the environment or a file is a source it must refuse, and the sources of the command it must
// accept.
func TestTheSourceCheckRefusesWhatReachesTheEnvironmentOrAFile(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		problem string // a fragment of the first problem; empty when the source is accepted
	}{
		{"the file of the description", "package p\nimport \"os\"\nfunc readBody() { os.Open(\"a\") }\n", ""},
		{"the standard output and the command line", "package p\nimport \"os\"\nfunc main() { os.Exit(f(os.Args, os.Stdout)) }\n", ""},
		{"a variable by another name", "package p\nimport \"os\"\nfunc Run() { os.Getenv(\"SOME_OTHER_NAME\") }\n", "Run: os.Getenv"},
		{"a variable that may be absent", "package p\nimport \"os\"\nfunc Run() { os.LookupEnv(\"A\") }\n", "Run: os.LookupEnv"},
		{"the whole environment", "package p\nimport \"os\"\nfunc Run() { _ = os.Environ() }\n", "Run: os.Environ"},
		{"the name of a variable as a value", "package p\nimport \"os\"\nvar get = os.Getenv\n", "(outside a function): os.Getenv"},
		{"expanding variables", "package p\nimport \"os\"\nfunc Run() { os.ExpandEnv(\"$A\") }\n", "Run: os.ExpandEnv"},
		{"another file", "package p\nimport \"os\"\nfunc Run() { os.ReadFile(\"/etc/hosts\") }\n", "Run: os.ReadFile"},
		{"the file opened where it is not meant to", "package p\nimport \"os\"\nfunc Run() { os.Open(\"a\") }\n", "Run: os.Open"},
		{"os under another name", "package p\nimport o \"os\"\nfunc Run() { o.Getenv(\"A\") }\n", "Run: os.Getenv"},
		{"every name of os", "package p\nimport . \"os\"\nfunc Run() { Getenv(\"A\") }\n", "a dot import of os"},
		{"the syscall package", "package p\nimport \"syscall\"\nfunc Run() { syscall.Getenv(\"A\") }\n", "imports \"syscall\""},
		{"a command", "package p\nimport \"os/exec\"\nfunc Run() { exec.Command(\"env\") }\n", "imports \"os/exec\""},
		{"the network", "package p\nimport _ \"net/http\"\n", "imports \"net/http\""},
		{"a source that does not parse", "package p\nfunc (", "does not parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems := sourceProblems("p.go", tt.source, allowedImports, allowedUses)
			switch {
			case tt.problem == "" && len(problems) > 0:
				t.Errorf("refused: %q", problems)
			case tt.problem != "" && (len(problems) == 0 || !strings.Contains(problems[0], tt.problem)):
				t.Errorf("problems %q, want one with %q", problems, tt.problem)
			}
		})
	}
}
