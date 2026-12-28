package readiness

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The job reads the description of a pull request that was made from .github/pull_request_template.md, the
// only place that gives the section to the authors, and judges it with this package. The tests of the package
// work on texts of their own, so a change of the template that the package does not read (the heading
// renamed, its level changed, a box turned into a plain bullet) would leave every one of them green while the
// job said "no merge readiness section: nothing to check" for every pull request. These tests read the
// template of the repository and say what the job will find in it.

// moduleRoot is the root of the module, from the directory of this package.
var moduleRoot = filepath.Join("..", "..", "..")

// templatePath is the pull request template of the repository.
var templatePath = filepath.Join(moduleRoot, ".github", "pull_request_template.md")

// templateBoxes are the boxes of the section of the template, in order: the six of the checklist and the
// placeholder of the "Pending work" list. They are the text after each box, as the check prints it.
var templateBoxes = []string{
	"CI is green on the head commit",
	"Local checks done (format, vet, lint, tests with `-race`, coverage policy)",
	"Review done (light, deep or adversarial)",
	"Review findings fixed and pushed",
	"No agent is still working on this pull request",
	"**Ready for the maintainer to merge** (set last, by the assistant only)",
	"<task> (<agent role>)",
}

// sectionHeading is the line that starts the section of the template.
const sectionHeading = "## Merge readiness"

// readTemplate is the real template of the repository, as the checkout has it (LF or CRLF line endings).
func readTemplate(t *testing.T) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(moduleRoot, "go.mod")); err != nil {
		t.Fatalf("the module root is not three levels above the package: %v", err)
	}
	data, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatalf("the pull request template cannot be read: %v", err)
	}
	return string(data)
}

// checkout is the template as one kind of checkout of the repository gives it, and the same text with LF
// line endings.
type checkout struct {
	name string
	text string
	lf   string
}

// templateCheckouts are the template as a checkout of the repository can give it: with the line endings it
// has, with LF ones, and with CRLF ones (a clone on Windows with autocrlf). The package reads each one as it
// is: the guarantee that the job holds on a CRLF checkout is these cases.
func templateCheckouts(template string) []checkout {
	lf := strings.ReplaceAll(strings.ReplaceAll(template, "\r\n", "\n"), "\r", "\n")
	return []checkout{
		{"as checked out", template, lf},
		{"LF checkout", lf, lf},
		{"CRLF checkout", strings.ReplaceAll(lf, "\n", "\r\n"), lf},
		{"CR checkout", strings.ReplaceAll(lf, "\n", "\r"), lf},
	}
}

// templateProblems is what is wrong with the description as the job will read it, one line each; none when
// the template is the one the job is made for: one section that the structured reading reads, the last, with
// the six boxes and the placeholder, none ticked, none of the checklist above it counted, the verdict red
// as it is and green when every box of the section is ticked.
func templateProblems(template string) []string {
	var problems []string
	found := structuredPass(splitLines(template))
	if len(found.headings) != 1 {
		return append(problems, fmt.Sprintf("the template has %d merge readiness headings %v, want 1", len(found.headings), found.headings))
	}
	visibleLines(splitLines(template), func(index int, l line) {
		if level, _, ok := headingOf(l); ok && index+1 > found.headings[0] && level <= sectionLevel {
			problems = append(problems, fmt.Sprintf("a heading of level %d or shallower follows the section, at line %d", sectionLevel, index+1))
		}
	})
	if found.ticked != 0 {
		problems = append(problems, fmt.Sprintf("%d boxes of the section are ticked in the template", found.ticked))
	}
	for _, b := range found.unticked {
		if b.line < found.headings[0] {
			problems = append(problems, fmt.Sprintf("line %d (%q) is before the heading, and is read as a box of the section", b.line, b.text))
		}
	}
	if len(found.unticked) != len(templateBoxes) {
		return append(problems, fmt.Sprintf("the section has %d boxes the check reads, want %d: %v", len(found.unticked), len(templateBoxes), found.unticked))
	}
	for i, want := range templateBoxes {
		if got := found.unticked[i].text; got != want {
			problems = append(problems, fmt.Sprintf("box %d reads %q, want %q", i+1, got, want))
		}
	}
	return append(problems, verdictProblems(template)...)
}

// verdictProblems is what is wrong with the verdict on the template as it is, and on the template with every
// box of its section ticked: red with every box named, then green. The boxes of the checklist above the
// section stay as they are, because the job does not read them.
func verdictProblems(template string) []string {
	index := strings.Index(template, sectionHeading)
	if index < 0 || (index > 0 && !strings.ContainsRune("\r\n", rune(template[index-1]))) {
		return []string{"the template has no line " + sectionHeading}
	}
	head, section := template[:index], template[index:]
	var problems []string
	asIs := Judge(template)
	if first := fmt.Sprintf("merge readiness: %d box(es) not ticked:", len(templateBoxes)); asIs.Pass || asIs.Unticked != len(templateBoxes) || asIs.Lines[0] != first {
		problems = append(problems, fmt.Sprintf("the template as it is: pass %v, %d unticked, first line %q; want red, %d, %q",
			asIs.Pass, asIs.Unticked, asIs.Lines[0], len(templateBoxes), first))
	}
	allTicked := Judge(head + strings.ReplaceAll(section, "[ ]", "[x]"))
	if !allTicked.Pass || allTicked.Unticked != 0 || allTicked.Lines[0] != msgAllTicked {
		problems = append(problems, fmt.Sprintf("the template with every box of the section ticked: pass %v, %d unticked, first line %q; want green, 0, %q",
			allTicked.Pass, allTicked.Unticked, allTicked.Lines[0], msgAllTicked))
	}
	return problems
}

func TestTheTemplateHoldsOneSectionThatTheCheckReads(t *testing.T) {
	template := readTemplate(t)
	for _, c := range templateCheckouts(template) {
		t.Run(c.name, func(t *testing.T) {
			for _, problem := range templateProblems(c.text) {
				t.Error(problem)
			}
			// The verdict does not depend on the line endings: the same lines come out of every checkout.
			if got, want := Judge(c.text), Judge(c.lf); !reflect.DeepEqual(got, want) {
				t.Errorf("the verdict on this checkout is %+v, on its LF form %+v", got, want)
			}
		})
	}
}

// The program reads the file the way the job gives it, and exits with the status the job turns into red.
func TestRunOnTheTemplateFileIsRed(t *testing.T) {
	readTemplate(t)
	var out strings.Builder
	if code := Run([]string{"-body-file", templatePath}, &out); code != exitRed {
		t.Errorf("exit code %d, want %d; output %q", code, exitRed, out.String())
	}
	if !strings.HasPrefix(out.String(), fmt.Sprintf("merge readiness: %d box(es) not ticked:\n", len(templateBoxes))) {
		t.Errorf("output %q", out.String())
	}
}

// A check that nothing makes fail proves nothing: each change of the template that would turn the job green
// for every pull request, or red for a reason an author cannot see, is a template the test must refuse.
func TestTheTemplateCheckRefusesADamagedTemplate(t *testing.T) {
	template := strings.ReplaceAll(readTemplate(t), "\r\n", "\n")
	if got := templateProblems(template); len(got) != 0 {
		t.Fatalf("the template itself is refused: %q", got)
	}
	const box = "- [ ] CI is green on the head commit"
	const placeholder = "\n- [ ] <task> (<agent role>)"
	for _, text := range []string{box, placeholder, sectionHeading + "\n", "### Pending work"} { // subtests: a precondition of the cases below
		if !strings.Contains(template, text) {
			t.Fatalf("the template has no %q, which the cases below change", text)
		}
	}
	above, _, _ := strings.Cut(template, sectionHeading)
	tests := []struct {
		name     string
		template string
		problem  string // a fragment of the first problem
	}{
		{"the heading renamed", strings.Replace(template, sectionHeading+"\n", sectionHeading+" checklist\n", 1), "0 merge readiness headings"},
		{"the heading at level 1", strings.Replace(template, sectionHeading+"\n", "# Merge readiness\n", 1), "0 merge readiness headings"},
		{"the heading at level 3", strings.Replace(template, sectionHeading+"\n", "### Merge readiness\n", 1), "0 merge readiness headings"},
		{"the heading without the space", strings.Replace(template, sectionHeading+"\n", "##Merge readiness\n", 1), "0 merge readiness headings"},
		{"the heading indented as code", strings.Replace(template, sectionHeading+"\n", "    "+sectionHeading+"\n", 1), "0 merge readiness headings"},
		{"the heading in a code block", strings.Replace(template, sectionHeading+"\n", "```\n"+sectionHeading+"\n```\n", 1), "0 merge readiness headings"},
		{"the heading twice", template + "\n" + sectionHeading + "\n\n- [ ] one more\n", "2 merge readiness headings"},
		{"a section after it", template + "\n## Notes\n", "follows the section"},
		{"a box turned into a plain bullet", strings.Replace(template, box, "- CI is green on the head commit", 1), "the section has 6 boxes"},
		{"a box turned into a number", strings.Replace(template, box, "1. [ ] CI is green on the head commit", 1), "the section has 6 boxes"},
		{"a box without its space", strings.Replace(template, box, "-[ ] CI is green on the head commit", 1), "the section has 6 boxes"},
		{"a box ticked", strings.Replace(template, box, "- [x] CI is green on the head commit", 1), "1 boxes of the section are ticked"},
		{"a box with other text", strings.Replace(template, box, "- [ ] CI passes", 1), `box 1 reads "CI passes"`},
		{"the placeholder removed", strings.Replace(template, placeholder, "", 1), "the section has 6 boxes"},
		{"the placeholder turned into a plain item", strings.Replace(template, placeholder, "\n- <task> (<agent role>)", 1), "the section has 6 boxes"},
		{"the pending list turned into text", strings.Replace(template, placeholder, "\n<task> (<agent role>)", 1), "the section has 6 boxes"},
		{"a box added", strings.Replace(template, placeholder, placeholder+"\n- [ ] another", 1), "the section has 8 boxes"},
		{"the section emptied", above + sectionHeading + "\n", "the section has 0 boxes"},
		{"the section deleted", above, "0 merge readiness headings"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.template == template {
				t.Fatal("the change did not change the template")
			}
			problems := templateProblems(tt.template)
			if !strings.Contains(strings.Join(problems, "\n"), tt.problem) {
				t.Errorf("problems %q, want one with %q", problems, tt.problem)
			}
		})
	}
}
