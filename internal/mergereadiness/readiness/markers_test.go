package readiness

import (
	"fmt"
	"testing"
	"time"
)

// The renderer looks for the box of a task list item in the text it shows for the first line of the item:
// after the backslash escapes and the character references are applied, after one more list marker, and, for
// an item whose marker line holds nothing else, in the next line (the recorded renderings 86 to 118 of
// testdata/oracle and the generated ones show each form). These tests pin the two readings of the line.

func TestStrictBoxReadsTheTextTheRendererShows(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		box      bool
		unticked bool
		text     string
	}{
		{"an escaped opening bracket", `- \[ ] a`, true, true, "a"},
		{"an escaped closing bracket", `- [ \] a`, true, true, "a"},
		{"both brackets escaped", `- \[ \] a`, true, true, "a"},
		{"an escaped bracket and a space reference", `- \[&#32;] a`, true, true, "a"},
		{"a backslash before an x is text", `- [\x] a`, false, false, ""},
		{"a ticked box with both brackets escaped", `- \[x\] a`, true, false, "a"},
		{"an escaped backslash does not escape the bracket", `- \\[ ] a`, false, false, ""},
		{"a reference for a backslash is read as the escape it makes", `- &#92;[ ] a`, true, true, "a"},
		{"a backslash before a letter is text", `- [\y] a`, false, false, ""},
		{"a backslash at the end of the text", `- [ ] a\`, true, true, `a\`},
		{"a further marker is read by the naive reading", "- &#45; [ ] a", false, false, ""},
		{"a plain further marker is read by the naive reading", "- - [ ] a", false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strictBox(line(tt.line), false)
			if got.box != tt.box || got.unticked != tt.unticked || got.text != tt.text {
				t.Errorf("strictBox(%q) = box %v, unticked %v, %q; want %v, %v, %q", tt.line, got.box, got.unticked, got.text, tt.box, tt.unticked, tt.text)
			}
		})
	}
}

func TestStrictBoxFollowsAMarkerLine(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		continued  bool
		box        bool
		unticked   bool
		markerOnly bool
	}{
		{"a bullet alone", "-", false, false, false, true},
		{"a bullet and a space", "- ", false, false, false, true},
		{"a bullet and a tab", "-\t", false, false, false, true},
		{"a star alone", "*", false, false, false, true},
		{"a plus alone", "+", false, false, false, true},
		{"a bullet after three spaces", "   -", false, false, false, true},
		{"a bullet glued to text", "-a", false, false, false, false},
		{"a bullet and text", "- a", false, false, false, false},
		{"a number alone is read by the naive reading", "1.", false, false, false, false},
		{"a bullet and a reference that is a space", "-&#32;", false, false, false, false},
		{"a bullet, a blank and a reference that is a space", "- &#32;", false, false, false, true},
		{"the box in the line after a marker line", "  [ ] a", true, true, true, false},
		{"a ticked box in the line after a marker line", "  [x] a", true, true, false, false},
		{"an escaped box in the line after a marker line", `  \[ ] a`, true, true, true, false},
		{"a box that is not indented is a paragraph outside the item", "[ ] a", true, false, false, false},
		{"a box indented by one space is outside the item", " [ ] a", true, false, false, false},
		{"a box indented by a tab is not read as inside the item", "\t[ ] a", true, false, false, false},
		{"a box in a line after a line that is not a marker line", "  [ ] a", false, false, false, false},
		{"a further marker in the line after a marker line", "  - [ ] a", true, false, false, false},
		{"a blank line after a marker line", "", true, false, false, false},
		{"blanks after a marker line", "   ", true, false, false, false},
		{"a marker line after a marker line", "  -", true, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strictBox(line(tt.line), tt.continued)
			if got.box != tt.box || got.unticked != tt.unticked || got.markerOnly != tt.markerOnly {
				t.Errorf("strictBox(%q, %v) = box %v, unticked %v, markerOnly %v; want %v, %v, %v",
					tt.line, tt.continued, got.box, got.unticked, got.markerOnly, tt.box, tt.unticked, tt.markerOnly)
			}
		})
	}
}

func TestNaiveBoxReadsTheTextTheRendererShows(t *testing.T) {
	tests := []struct {
		name string
		line string
		text string
		box  bool
	}{
		{"an escaped opening bracket", `- \[ ] a`, "a", true},
		{"an escaped closing bracket", `- [ \] a`, "a", true},
		{"both brackets escaped", `- \[ \] a`, "a", true},
		{"an escaped bracket and a space reference", `- \[&#32;] a`, "a", true},
		{"a further marker as a reference", "- &#45; [ ] a", "a", true},
		{"a further marker as a hexadecimal reference", "- &#x2d; [ ] a", "a", true},
		{"a further star marker as a reference", "- &#42; [ ] a", "a", true},
		{"a further marker and a box as references", "- &#45;&#32;&#91;&#32;&#93; a", "a", true},
		{"a further marker that is escaped", `- \- [ ] a`, "a", true},
		{"a further number that is escaped", `- 1\. [ ] a`, "a", true},
		{"a further number as a reference", "- &#49;. [ ] a", "a", true},
		{"a star item and a further marker as a reference", "* &#x2d; [ ] a", "a", true},
		{"a quoted item and a further marker as a reference", "> - &#x2d; [ ] a", "a", true},
		{"a nested item and a further marker as a reference", "- - &#x2d; [ ] a", "a", true},
		{"a further marker glued to the box", "- &#45;[ ] a", "a", true},
		{"a plain further marker glued to the box", "- -[ ] a", "a", true},
		{"two further markers", "- &#45; &#45; [ ] a", "a", true},
		{"a further number with a parenthesis", "- &#49;) [ ] a", "a", true},
		{"a further marker and a reference that is a newline", "- &#45;&#10;[ ] a", "a", true},
		{"a reference that is a tab before the box", "- &Tab;[ ] a", "a", true},
		{"a reference that is a newline before the box", "- &NewLine;[ ] a", "a", true},
		{"an escaped backslash does not escape the bracket", `- \\[ ] a`, "", false},
		{"a reference for a backslash is read as the escape it makes", "- &#92;[ ] a", "a", true},
		{"a bullet glued to a further marker and a box is not an item", "-&#45; [ ] a", "", false},
		{"a marker glued to the box is not an item", "-[ ] a", "", false},
		{"text before the box", "- a [ ] b", "", false},
		{"a reference that is not a marker", "- &#65; [ ] a", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := naiveBox(line(tt.line), false)
			if got.box != tt.box || got.text != tt.text || got.unticked != tt.box {
				t.Errorf("naiveBox(%q) = box %v, unticked %v, %q; want %v, %q", tt.line, got.box, got.unticked, got.text, tt.box, tt.text)
			}
		})
	}
}

func TestNaiveBoxFollowsAMarkerLine(t *testing.T) {
	tests := []struct {
		name       string
		line       string
		continued  bool
		box        bool
		markerOnly bool
	}{
		{"a bullet alone", "-", false, false, true},
		{"a bullet and a space", "- ", false, false, true},
		{"a bullet and a tab", "-\t", false, false, true},
		{"a star alone", "*", false, false, true},
		{"a number with a dot alone", "1.", false, false, true},
		{"a number with a parenthesis alone", "1)", false, false, true},
		{"a quoted bullet alone", "> -", false, false, true},
		{"a quoted bullet and a quote", "> - >", false, false, true},
		{"two markers alone", "- -", false, false, true},
		{"a bullet and a further marker as a reference", "- &#45;", false, false, true},
		{"a bullet and a reference that is a space", "- &#32;", false, false, true},
		{"a footnote label and a bullet", "[^1]: -", false, false, true},
		{"a bullet and text", "- a", false, false, false},
		{"a number alone is text", "1", false, false, false},
		{"an empty line", "", false, false, false},
		{"the box in the line after a marker line", "  [ ] a", true, true, false},
		{"the box with no indentation", "[ ] a", true, true, false},
		{"the box in a quote", ">   [ ] a", true, true, false},
		{"an escaped box", `  \[ ] a`, true, true, false},
		{"a further marker before the box", "  &#45; [ ] a", true, true, false},
		{"a plain further marker before the box", "  - [ ] a", true, true, false},
		{"a further marker glued to the box", "  -[ ] a", true, true, false},
		{"the box in a line that is not after a marker line", "  [ ] a", false, false, false},
		{"text", "  a", true, false, false},
		{"a blank line", "", true, false, false},
		{"blanks", "   ", true, false, false},
		{"a marker line after a marker line", "  -", true, false, true},
		{"a further marker as a reference after a marker line", "  &#45;", true, false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := naiveBox(line(tt.line), tt.continued)
			if got.box != tt.box || got.markerOnly != tt.markerOnly {
				t.Errorf("naiveBox(%q, %v) = box %v, markerOnly %v; want %v, %v", tt.line, tt.continued, got.box, got.markerOnly, tt.box, tt.markerOnly)
			}
		})
	}
}

func TestUnescapeAndRenderedText(t *testing.T) {
	tests := []struct {
		name string
		text string
		want string
	}{
		{"no backslash", "[ ] a", "[ ] a"},
		{"an escaped bracket", `\[ \]`, "[ ]"},
		{"every ASCII punctuation character", `\!\"\#\$\%\&\'\(\)\*\+\,\-\.\/\:\;\<\=\>\?\@\[\\\]\^\_` + "\\`" + `\{\|\}\~`, "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"},
		{"an escaped backslash", `\\[`, `\[`},
		{"a backslash before a letter", `\a`, `\a`},
		{"a backslash before a space", `\ `, `\ `},
		{"a backslash before a non-ASCII character", "\\\u00e9", "\\\u00e9"},
		{"a backslash at the end", `a\`, `a\`},
		{"three backslashes", `\\\[`, `\[`},
		{"a reference and an escape", `&#91;\]`, "[]"},
		{"a reference for a backslash escapes the next character", `&#92;[`, "["},
		{"an escaped ampersand: the reference is decoded and its backslash read", `\&#91;`, "["},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(renderedText(line(tt.text))); got != tt.want {
				t.Errorf("renderedText(%q) = %q, want %q", tt.text, got, tt.want)
			}
		})
	}
}

func TestJudgeReadsAMarkerLineAndTheLineAfterIt(t *testing.T) {
	const (
		redAt     = "merge readiness: 1 box(es) not ticked:"
		ambiguous = "merge readiness: ambiguous markup: 1 possible box(es) not ticked, 1 recognized:"
	)
	tests := []struct {
		name  string
		body  string
		pass  bool
		first string
		line  string // the line of the verdict that names the box
	}{
		{"an escaped bracket is read as a box", heading + "- [x] a\n- \\[ ] b\n", false, redAt, "  - [ ] line 4: b"},
		{"the box after a marker line is read as a box", heading + "- [x] a\n-\n  [ ] b\n", false, redAt, "  - [ ] line 5: b"},
		{"the box after a marker line in CRLF", heading + "- [x] a\r\n-\r\n  [ ] b\r\n", false, redAt, "  - [ ] line 5: b"},
		{"the box after a marker line in CR", heading + "- [x] a\r-\r  [ ] b\r", false, redAt, "  - [ ] line 5: b"},
		{"the box after two marker lines is ambiguous", heading + "- [x] a\n-\n-\n  [ ] b\n", false, ambiguous, "  - [ ] line 6: b"},
		{"a ticked box after a marker line", heading + "-\n  [x] a\n", true, msgAllTicked, ""},
		{"a ticked box and an escaped one", heading + "- [x] a\n-\n  [x] b\n- \\[x\\] c\n", true, msgAllTicked, ""},
		{"a text line after a marker line, then a box line", heading + "- [x] a\n-\n  text\n  [ ] b\n", true, msgAllTicked, ""},
		{"a blank line after a marker line, then a box line", heading + "- [x] a\n-\n\n  [ ] b\n", true, msgAllTicked, ""},
		{"a title line after a marker line ends it", heading + "- [x] a\n-\n## Merge readiness\n  [ ] b\n", true, msgAllTicked, ""},
		{"a further marker as a reference is ambiguous", heading + "- [x] a\n- &#45; [ ] b\n", false, ambiguous, "  - [ ] line 4: b"},
		{"a further marker after a marker line is ambiguous", heading + "- [x] a\n-\n  &#45; [ ] b\n", false, ambiguous, "  - [ ] line 5: b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Judge(tt.body)
			if got.Pass != tt.pass || got.Lines[0] != tt.first {
				t.Fatalf("Judge(%q) = pass %v, %q; want %v, %q", tt.body, got.Pass, got.Lines, tt.pass, tt.first)
			}
			if tt.line != "" && (len(got.Lines) < 2 || got.Lines[1] != tt.line) {
				t.Errorf("Judge(%q) lines = %q, want the second to be %q", tt.body, got.Lines, tt.line)
			}
		})
	}
}

// A heading whose title only looks like the title is another title: the description has no section, which
// is the verdict of a description with the section deleted.
func TestAHeadingThatOnlyLooksLikeTheTitleIsNoSection(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"a zero-width space inside the title", "## Merge\u200b readiness\n\n- [ ] a\n"},
		{"a zero-width space written as a reference", "## Merge&#8203; readiness\n\n- [ ] a\n"},
		{"a soft hyphen written as a named reference", "## Merge&shy;readiness\n\n- [ ] a\n"},
		{"a no-break space written as a reference where there is none", "##&nbsp;Merge readiness\n\n- [ ] a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Judge(tt.body); !got.Pass || got.Lines[0] != msgNoSection {
				t.Errorf("Judge(%q) = pass %v, %q; want no section", tt.body, got.Pass, got.Lines)
			}
		})
	}
}

// endsBound is how long the reading of one short line may take before the test says it does not end. A line
// of a few characters takes microseconds, so the bound is never near: it exists so that a loop that stops
// advancing is reported by a test that names the line, and not by the timeout of the whole package.
const endsBound = 2 * time.Second

func TestTheReadingsOfALineEnd(t *testing.T) {
	lines := []string{
		"", "text", "-", "- ", "- [ ] a", `- \[ \] a`, `\`, `a\`, "- &#45; &#45; [ ] a", "> -", "1) &#49;. [ ] a",
		"  [ ] a", "&", "&#", "[^1]: -", "- > > [ ] a", "- [", "-\u00a0[\u00a0] a",
	}
	for _, text := range lines { // subtests: each line runs behind a watchdog that names it, a failure stops the test
		for _, continued := range []bool{false, true} {
			done := make(chan struct{})
			go func() {
				defer close(done)
				l := line(text)
				strictBox(l, continued)
				naiveBox(l, continued)
				renderedText(l)
			}()
			select {
			case <-done:
			case <-time.After(endsBound):
				// A panic and not t.Fatalf: a reading that loops keeps running (and may allocate without end),
				// and the tests after this one would run beside it, so the whole test program stops, naming the line.
				panic(fmt.Sprintf("TestTheReadingsOfALineEnd: the reading of %q (continued %v) does not end within %v", text, continued, endsBound))
			}
		}
	}
}
