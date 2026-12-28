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

// parameterOnly marks a use that is allowed only as a call whose first argument is a parameter of the
// function that makes it, which the function does not assign: the name of the file is then the one the
// caller gives, and no literal path or computed one can reach the environment of the process (/proc/self/environ)
// or another file through the one call that opens a file.
const parameterOnly = "(parameter)"

// allowedUses are the uses of package os, each as "function: os.Name": the description is opened by
// readBody, with the name of the file it is given, and main passes the command line and the standard
// output to Run and exits with its status.
var allowedUses = []string{
	"readBody: os.Open" + parameterOnly,
	"main: os.Args",
	"main: os.Exit",
	"main: os.Stdout",
}

// forbiddenReads names what a reader of the documentation expects to be impossible, for the messages.
const forbiddenReads = "the documentation says the command reads no environment variable and no file but the one named on its command line"

// sourceProblems parses one non-test source file and lists what it does that the documentation does not
// allow: an import that is not in imports, a dot import or a renamed import of os, a use of package os
// that is not in uses, and a use marked parameterOnly that is not a call with a parameter of the function.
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
		problems = append(problems, declProblems(name, decl, osName, uses)...)
	}
	return problems
}

// declProblems lists the uses of package os (imported as osName) in one declaration that the uses do not allow.
func declProblems(name string, decl ast.Decl, osName string, uses []string) []string {
	function, params := "(outside a function)", map[string]bool{}
	if fn, ok := decl.(*ast.FuncDecl); ok {
		function = fn.Name.Name
		for _, field := range fn.Type.Params.List {
			for _, param := range field.Names {
				params[param.Name] = true
			}
		}
	}
	var problems []string
	called := map[*ast.SelectorExpr]bool{}
	assigned, passed := map[string]bool{}, map[string]bool{}
	ast.Inspect(decl, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, target := range node.Lhs {
				if ident, ok := target.(*ast.Ident); ok {
					assigned[ident.Name] = true
				}
			}
		case *ast.CallExpr:
			if selector, ok := node.Fun.(*ast.SelectorExpr); ok && isPackage(selector.X, osName) {
				called[selector] = true
				problems = append(problems, callProblems(name, function, selector.Sel.Name, node, params, uses)...)
				if len(node.Args) > 0 {
					if ident, ok := node.Args[0].(*ast.Ident); ok && params[ident.Name] {
						passed[ident.Name] = true
					}
				}
			}
		case *ast.SelectorExpr:
			if !called[node] && isPackage(node.X, osName) {
				problems = append(problems, useProblems(name, function, node.Sel.Name, uses, false)...)
			}
		}
		return true
	})
	for param := range passed {
		if assigned[param] {
			problems = append(problems, fmt.Sprintf("%s: %s assigns its parameter %s, so the file of the call is no longer the one it was given", name, function, param))
		}
	}
	return problems
}

// isPackage reports whether the expression names the package imported as pkg.
func isPackage(expr ast.Expr, pkg string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == pkg
}

// useProblems says whether the use "function: os.sel" is on the list; a use marked parameterOnly is allowed
// only as a call (isCall) that callProblems has checked.
func useProblems(name, function, sel string, uses []string, isCall bool) []string {
	use := function + ": os." + sel
	switch {
	case slices.Contains(uses, use):
		return nil
	case slices.Contains(uses, use+parameterOnly):
		if isCall {
			return nil
		}
		return []string{fmt.Sprintf("%s: %s is used other than as a call (%s)", name, use, forbiddenReads)}
	default:
		return []string{fmt.Sprintf("%s: %s is not on the list of uses of os (%s)", name, use, forbiddenReads)}
	}
}

// callProblems checks the call of os.sel in function: it is on the list, and when it is marked parameterOnly,
// its first argument is a parameter of the function.
func callProblems(name, function, sel string, call *ast.CallExpr, params map[string]bool, uses []string) []string {
	problems := useProblems(name, function, sel, uses, true)
	if len(problems) > 0 || !slices.Contains(uses, function+": os."+sel+parameterOnly) {
		return problems
	}
	if len(call.Args) > 0 {
		if ident, ok := call.Args[0].(*ast.Ident); ok && params[ident.Name] {
			return nil
		}
	}
	return []string{fmt.Sprintf("%s: %s: os.%s is not called with a parameter of the function (%s)", name, function, sel, forbiddenReads)}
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
		{"the file of the description", "package p\nimport \"os\"\nfunc readBody(path string) { os.Open(path) }\n", ""},
		{"a literal path in the one function that opens a file", "package p\nimport \"os\"\nfunc readBody() { os.Open(\"/proc/self/environ\") }\n", "not called with a parameter"},
		{"a literal path next to a parameter", "package p\nimport \"os\"\nfunc readBody(path string) { os.Open(\"/proc/self/environ\") }\n", "not called with a parameter"},
		{"a computed path", "package p\nimport \"os\"\nfunc readBody(path string) { os.Open(path + \"x\") }\n", "not called with a parameter"},
		{"a variable that is not a parameter", "package p\nimport \"os\"\nfunc readBody(path string) { other := \"a\"; os.Open(other) }\n", "not called with a parameter"},
		{"a call with no argument", "package p\nimport \"os\"\nfunc readBody() { os.Open() }\n", "not called with a parameter"},
		{"a parameter that is assigned", "package p\nimport \"os\"\nfunc readBody(path string) { path = \"/proc/self/environ\"; os.Open(path) }\n", "assigns its parameter path"},
		{"a parameter that is redeclared", "package p\nimport \"os\"\nfunc readBody(path string) { path := \"/proc/self/environ\"; os.Open(path) }\n", "assigns its parameter path"},
		{"the function os.Open as a value", "package p\nimport \"os\"\nfunc readBody(path string) { open := os.Open; open(\"/proc/self/environ\") }\n", "used other than as a call"},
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
