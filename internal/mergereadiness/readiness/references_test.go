package readiness

import (
	"reflect"
	"strings"
	"testing"
)

// The renderer shows a space, a bracket or a letter written as a character reference as that character, in
// a heading and in the text of a task list item (the recorded renderings 68 to 77 and 82 of testdata/oracle
// show it), and drops one byte-order mark at the start of a description (78, 79, 82). The verdict on a
// description written with them is the verdict on the same description written with the characters.

// spelling is the same description written twice: the literal one, and the one under test.
type spelling struct {
	name       string
	literal    string
	referenced string
}

func TestACharacterReferenceIsJudgedLikeTheCharacter(t *testing.T) {
	tests := []spelling{
		{"a decimal reference for the space of the title", heading + "- [ ] a\n", "## Merge&#32;readiness\n\n- [ ] a\n"},
		{"a hexadecimal reference for a letter of the title", heading + "- [ ] a\n", "## &#x4d;erge readiness\n\n- [ ] a\n"},
		{"a capital X in a hexadecimal reference", heading + "- [ ] a\n", "## Merge&#X20;readiness\n\n- [ ] a\n"},
		{"a named reference for the space of the title", heading + "- [ ] a\n", "## Merge&nbsp;readiness\n\n- [ ] a\n"},
		{"a reference inside emphasis", "## **Merge readiness**\n- [ ] a\n", "## **Merge&#32;readiness**\n- [ ] a\n"},
		{"a reference before a closing sequence", "## Merge readiness ##\n- [ ] a\n", "## Merge&#32;readiness ##\n- [ ] a\n"},
		{"a reference in the title of a quoted heading", "> ## Merge readiness\n> - [ ] a\n", "> ## Merge&#32;readiness\n> - [ ] a\n"},
		{"a reference in the title of a Setext heading", "Merge readiness\n---\n- [ ] a\n", "Merge&#32;readiness\n---\n- [ ] a\n"},
		{"a reference in the title of a heading in HTML", "<h2>Merge readiness</h2>\n\n- [ ] a\n", "<h2>Merge&#32;readiness</h2>\n\n- [ ] a\n"},
		{"references for both brackets of a box", heading + "- [ ] a\n", heading + "- &#91; &#93; a\n"},
		{"a reference for the space of a box", heading + "- [ ] a\n", heading + "- [&#32;] a\n"},
		{"a reference for the space of a box, in hexadecimal", heading + "- [ ] a\n", heading + "- [&#x20;] a\n"},
		{"a named reference for the brackets of a box", heading + "- [ ] a\n", heading + "- &lbrack; &rsqb; a\n"},
		{"a reference before the box", heading + "- [ ] a\n", heading + "- &#32;[ ] a\n"},
		{"a reference after the box", heading + "- [ ] a\n", heading + "- [ ]&#32;a\n"},
		{"a reference in the text of a box", heading + "- [ ] a b\n", heading + "- [ ] a&#32;b\n"},
		{"a reference for the x of a ticked box", ticked, strings.Replace(ticked, "[x] CI", "[&#x78;] CI", 1)},
		{"a reference for a capital X", ticked, strings.Replace(ticked, "[x] CI", "[&#88;] CI", 1)},
		{"a reference in an unticked box among ticked ones", strings.Replace(ticked, "[x] Local", "[ ] Local", 1),
			strings.Replace(ticked, "[x] Local", "[&#32;] Local", 1)},
		{"a reference in a box of an ordered list", heading + "1. [ ] a\n", heading + "1. [&#32;] a\n"},
		{"a reference in a box of a nested list", heading + "- - [ ] a\n", heading + "- - [&#32;] a\n"},
		{"a reference in a quoted box", heading + "> - [ ] a\n", heading + "> - [&#32;] a\n"},
		{"references and CRLF line endings", heading + "- [ ] a\n", "## Merge&#32;readiness\r\n\r\n- [&#32;] a\r\n"},
		{"references and CR line endings", heading + "- [ ] a\n", "## Merge&#32;readiness\r\r- [&#32;] a\r"},
		{"a reference in the template", section, strings.Replace(section, "- [ ] Local checks done", "- [&#32;] Local checks done", 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, got := Judge(tt.literal), Judge(tt.referenced)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Judge(%q) = %+v, but Judge(%q) = %+v", tt.referenced, got, tt.literal, want)
			}
		})
	}
}

func TestADescriptionWrittenWithReferencesIsRedWhereTheLiteralOneIs(t *testing.T) {
	tests := []struct {
		name string
		body string
		pass bool
	}{
		{"the heading by references, a box unticked", "## Merge&#32;readiness\n\n- [ ] a\n", false},
		{"the heading by references, every box ticked", "## Merge&#32;readiness\n\n- [x] a\n", true},
		{"the heading by references, a ticked box written by a reference", "## Merge&#32;readiness\n\n- [&#x78;] a\n", true},
		{"the box by references, after a section that is ticked", ticked + "\n- [&#32;] a\n", false},
		{"the box by references in a quote, after a section that is ticked", ticked + "\n> - &#32;[ ] a\n", false},
		{"the box by references after a reference that is a space, in a quote", ticked + "\n> - [&#32;] a\n", false},
		{"the heading and the box by references, a mark in front", "\uFEFF## Merge&#32;readiness\n\n- [&#32;] a\n", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Judge(tt.body); got.Pass != tt.pass {
				t.Errorf("Judge(%q) = pass %v, want %v: %q", tt.body, got.Pass, tt.pass, got.Lines)
			}
		})
	}
}

// A reference makes the character it stands for in the text of a heading or of a box, and nothing else: it
// does not make the "#" of a heading or the marker that starts a list item, which the renderer shows as text
// (the recorded renderings 83 and 84). A further marker after the one that starts the item is part of the text
// the renderer looks at before the box, however it is written (the renderings 90 to 99).
func TestAReferenceIsNeverAMarkerOfTheStructure(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		pass     bool
		unticked int
		first    string
	}{
		{"the hashes of the heading", "&#35;&#35; Merge readiness\n\n- [ ] a\n", true, 0, msgNoSection},
		{"the space after the hashes", "##&#32;Merge readiness\n\n- [ ] a\n", true, 0, msgNoSection},
		{"the marker of an item", heading + "&#45; [ ] a\n", false, 0, msgNoBoxes},
		{"the space after the marker of an item", heading + "-&#32;[ ] a\n", false, 0, msgNoBoxes},
		{"a reference that spells another title", "## Merge&#32;readiness&#33;\n\n- [ ] a\n", true, 0, msgNoSection},
		{"a title with a reference that is not a space", "## Merge&#45;readiness\n\n- [ ] a\n", true, 0, msgNoSection},
		{"a reference that is no reference", "## Merge &amp;#32; readiness\n\n- [ ] a\n", true, 0, msgNoSection},
		{"a reference after the box that is not a blank", heading + "- [ ]&#33;a\n", false, 1, "merge readiness: ambiguous markup: 1 possible box(es) not ticked, 0 recognized:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Judge(tt.body)
			if got.Pass != tt.pass || got.Unticked != tt.unticked || got.Lines[0] != tt.first {
				t.Errorf("Judge(%q) = pass %v, unticked %d, lines %q; want pass %v, unticked %d, first line %q",
					tt.body, got.Pass, got.Unticked, got.Lines, tt.pass, tt.unticked, tt.first)
			}
		})
	}
}

func TestADecodedReferenceIsPrintedAsTheCharacter(t *testing.T) {
	got := Judge(heading + "- [&#32;] a&#32;&amp;&#32;b&#10;c\n")
	if len(got.Lines) < 2 || got.Lines[1] != boxPrefix+"line 3: a & b?c" {
		t.Errorf("lines %q", got.Lines)
	}
	checkOutput(t, got)
}

func TestOneByteOrderMarkAtTheStartIsDropped(t *testing.T) {
	const mark = "\uFEFF"
	tests := []spelling{
		{"before the heading", section, mark + section},
		{"before the heading of a ticked section", ticked, mark + ticked},
		{"before a quoted heading", "> ## Merge readiness\n> - [ ] a\n", mark + "> ## Merge readiness\n> - [ ] a\n"},
		{"before a heading with CRLF line endings", heading + "- [ ] a\n", mark + "## Merge readiness\r\n\r\n- [ ] a\r\n"},
		{"before a heading in HTML", "<h2>Merge readiness</h2>\n\n- [ ] a\n", mark + "<h2>Merge readiness</h2>\n\n- [ ] a\n"},
		{"before a Setext heading", "Merge readiness\n---\n- [ ] a\n", mark + "Merge readiness\n---\n- [ ] a\n"},
		{"alone", "", mark},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want, got := Judge(tt.literal), Judge(tt.referenced)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Judge(%q) = %+v, but Judge(%q) = %+v", tt.referenced, got, tt.literal, want)
			}
		})
	}
}

// The renderer drops the mark of the start of the description and no other (the recorded renderings 80 and
// 81): a mark anywhere else, or a second one, is text in front of the "#", so the line is no heading there.
func TestOnlyTheFirstByteOrderMarkIsDropped(t *testing.T) {
	const mark = "\uFEFF"
	tests := []struct {
		name string
		body string
	}{
		{"after a line", "x\n" + mark + "## Merge readiness\n\n- [ ] a\n"},
		{"a second one at the start", mark + mark + "## Merge readiness\n\n- [ ] a\n"},
		{"after a blank line", "\n" + mark + "## Merge readiness\n\n- [ ] a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Judge(tt.body); !got.Pass || got.Lines[0] != msgNoSection {
				t.Errorf("Judge(%q) = pass %v, %q; the renderer shows no section", tt.body, got.Pass, got.Lines)
			}
		})
	}
	t.Run("a mark before a box of the section is text", func(t *testing.T) {
		got := Judge(heading + mark + "- [ ] a\n")
		if got.Pass || got.Lines[0] != msgNoBoxes {
			t.Errorf("pass %v, %q; want the section with no box that is read", got.Pass, got.Lines)
		}
	})
}
