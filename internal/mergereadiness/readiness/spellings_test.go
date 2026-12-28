package readiness

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The spellings of one unticked box. The renderer looks for the box of a task list item in the text it
// shows, after the escapes and the references are applied, and in the first line of the text of the item,
// so a box can be written in many ways that nobody has to think of one by one: this file builds them from
// the positions where a form can vary and enumerates the combinations.
//
//   - the marker of the item (a bullet, a number with a dot or a parenthesis);
//   - the spelling of the brackets and of the space between them (plain, escaped, written as references);
//   - a further marker between the marker of the item and the box, in several spellings, or none;
//   - the marker alone in its line, the box in the line after it, or all in one line;
//   - the context of the lines: plain, in a quote, with CRLF line endings, or both.
//
// Every combination (spellingForms) is judged red by TestEverySpellingOfAnUntickedBoxIsRed. A smaller set of
// them, recordedSpellings, is written to testdata/oracle/gen-NNN.md and rendered by the real renderer
// (make oracle-refresh renders every description of the directory): TestJudgeIsRedForEveryRecordedSpelling
// compares the verdict with the boxes the renderer shows, so a position that the author did not think of
// and that the renderer reads is found by the enumeration. After a change of the lists, regenerate the
// descriptions with `go test -run TestTheRecordedSpellingsAreTheGeneratedOnes -regenerate-oracle` (it
// writes the .md files and fails), then `make oracle-refresh`, and commit both.
var regenerateOracle = flag.Bool("regenerate-oracle", false, "write the generated oracle descriptions")

// spellingPrefix is what comes before every generated item: the heading and a ticked box.
const spellingPrefix = "## Merge readiness\n\n- [x] done\n"

type namedText struct{ name, text string }

var (
	// outerMarkers are the markers of the item.
	outerMarkers = []namedText{{"hyphen", "-"}, {"star", "*"}, {"plus", "+"}, {"dot", "1."}, {"parenthesis", "1)"}}
	// bracketSpellings are the box "[ ]" written in different ways.
	bracketSpellings = []namedText{
		{"plain", "[ ]"}, {"escaped-open", `\[ ]`}, {"escaped-close", `[ \]`}, {"escaped-both", `\[ \]`},
		{"space-reference", "[&#32;]"}, {"all-references", "&#91;&#32;&#93;"}, {"all-hex-references", "&#x5b;&#x20;&#x5d;"},
	}
	// innerMarkers are what may stand between the marker of the item and the box, with its blank.
	innerMarkers = []namedText{
		{"none", ""}, {"hyphen", "- "}, {"star", "* "}, {"number", "1. "}, {"hyphen-reference", "&#45; "},
		{"star-hex-reference", "&#x2a; "}, {"number-reference", "&#49;. "}, {"hyphen-escaped", `\- `}, {"number-escaped", `1\. `},
		{"hyphen-reference-glued", "&#45;"},
	}
	// layouts say whether the box is in the line of the marker or in the next one.
	layouts = []namedText{{"same-line", "same"}, {"next-line", "next"}}
	// contexts are the ways the lines are carried: a quote prefix and CRLF line endings.
	contexts = []namedText{{"plain", ""}, {"quoted", "q"}, {"crlf", "c"}, {"quoted-crlf", "qc"}}
)

// spellingForm is one description with one box written in one of the spellings.
type spellingForm struct {
	name string
	// box is the lines of the item, LF ended, without the final newline and without the context.
	box string
	// body is the whole description.
	body string
	// crlf is true when the lines of the description end with CRLF.
	crlf bool
}

// newSpellingForm builds the form of the given positions.
func newSpellingForm(outer, bracket, inner, layout, context namedText) spellingForm {
	box := outer.text + " " + inner.text + bracket.text + " a"
	if layout.text == "next" {
		box = outer.text + "\n" + strings.Repeat(" ", len(outer.text)+1) + inner.text + bracket.text + " a"
	}
	text := box
	if strings.Contains(context.text, "q") {
		text = "> " + strings.ReplaceAll(box, "\n", "\n> ")
	}
	crlf := strings.Contains(context.text, "c")
	return spellingForm{
		name: strings.Join([]string{outer.name, inner.name, bracket.name, layout.name, context.name}, "-"),
		box:  text,
		body: lineEndings(spellingPrefix+text+"\n", crlf),
		crlf: crlf,
	}
}

// lineEndings is text with its lines ended with CRLF when crlf is true, with LF otherwise.
func lineEndings(text string, crlf bool) string {
	if crlf {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}

// spellingForms is every combination of the positions.
func spellingForms() []spellingForm {
	var forms []spellingForm
	for _, outer := range outerMarkers {
		for _, inner := range innerMarkers {
			for _, bracket := range bracketSpellings {
				for _, layout := range layouts {
					for _, context := range contexts {
						forms = append(forms, newSpellingForm(outer, bracket, inner, layout, context))
					}
				}
			}
		}
	}
	return forms
}

// named returns the entries of list called by names.
func named(list []namedText, names ...string) []namedText {
	var found []namedText
	for _, entry := range list {
		for _, name := range names {
			if entry.name == name {
				found = append(found, entry)
			}
		}
	}
	return found
}

// recordedSpellings is the part of the combinations that is rendered by the renderer and recorded: every
// marker with every bracket spelling and layout; every inner marker with three bracket spellings and both
// layouts after a hyphen; every context with two markers, three bracket spellings and both layouts; and
// every context with four inner markers and both layouts.
func recordedSpellings() []spellingForm {
	plain := named(contexts, "plain")
	none := named(innerMarkers, "none")
	hyphen := named(outerMarkers, "hyphen")
	threeBrackets := named(bracketSpellings, "plain", "escaped-both", "all-references")
	var forms []spellingForm
	add := func(outers, inners, brackets, contextList []namedText) {
		for _, outer := range outers {
			for _, inner := range inners {
				for _, bracket := range brackets {
					for _, layout := range layouts {
						for _, context := range contextList {
							forms = append(forms, newSpellingForm(outer, bracket, inner, layout, context))
						}
					}
				}
			}
		}
	}
	add(outerMarkers, none, bracketSpellings, plain)
	add(hyphen, innerMarkers[1:], threeBrackets, plain)
	add(named(outerMarkers, "hyphen", "dot"), none, threeBrackets, contexts[1:])
	add(hyphen, named(innerMarkers, "hyphen", "hyphen-reference", "hyphen-escaped", "hyphen-reference-glued"), named(bracketSpellings, "plain"), contexts[1:])
	return forms
}

// recordedName is the name of the description of the n-th recorded spelling.
func recordedName(n int, form spellingForm) string {
	return fmt.Sprintf("%s%03d-%s", generatedPrefix, n, form.name)
}

func TestEverySpellingOfAnUntickedBoxIsRed(t *testing.T) {
	forms := spellingForms()
	if want := len(outerMarkers) * len(innerMarkers) * len(bracketSpellings) * len(layouts) * len(contexts); len(forms) != want {
		t.Fatalf("%d forms, want %d", len(forms), want)
	}
	for _, form := range forms { // subtests: a generated product of 2800 forms, a failure names its form
		if v := Judge(form.body); v.Pass {
			t.Errorf("green with an unticked box written as %s: %q", form.name, form.body)
		}
	}
}

func TestTheRecordedSpellingsAreTheGeneratedOnes(t *testing.T) {
	dir := filepath.Join("testdata", "oracle")
	recorded := recordedSpellings()
	want := make(map[string]string, len(recorded))
	for n, form := range recorded {
		want[recordedName(n+1, form)+".md"] = form.body
	}
	if *regenerateOracle {
		old, _ := filepath.Glob(filepath.Join(dir, generatedPrefix+"*"))
		for _, file := range old {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}
		for name, body := range want {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatal("the descriptions are written: run make oracle-refresh, then the tests again")
	}
	files, err := filepath.Glob(filepath.Join(dir, generatedPrefix+"*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(want) {
		t.Errorf("%d generated descriptions in %s, %d generated by the lists", len(files), dir, len(want))
	}
	for name, body := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != body {
			t.Errorf("%s is not the description the lists generate (regenerate it, see the top of the file): %v", name, err)
		}
	}
}

// minShown is the fewest recorded spellings of which the renderer must show an unchecked box: the check
// that the recordings are of descriptions the renderer reads as a task list, and not of text.
const minShown = 180

func TestJudgeIsRedForEveryRecordedSpelling(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "oracle", generatedPrefix+"*.md"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no generated oracle descriptions: %v", err)
	}
	shown := 0
	for _, file := range files { // subtests: a recorded set of a few hundred descriptions, a failure names its file
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		html, err := os.ReadFile(strings.TrimSuffix(file, ".md") + ".html")
		if err != nil {
			t.Fatalf("the rendering is not recorded (make oracle-refresh): %v", err)
		}
		_, unchecked := rendered(string(html))
		got := Judge(string(body))
		name := filepath.Base(file)
		if got.Pass {
			t.Errorf("%s: green, the renderer shows %d unchecked box(es)", name, unchecked)
		}
		if got.Unticked < unchecked {
			t.Errorf("%s: reports %d unticked, the renderer shows %d", name, got.Unticked, unchecked)
		}
		if unchecked > 0 {
			shown++
		}
	}
	if shown < minShown {
		t.Errorf("the renderer shows an unchecked box for %d of %d recorded spellings, want at least %d", shown, len(files), minShown)
	}
}
