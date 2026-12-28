package readiness

import (
	"strings"
	"testing"
	"unicode"
)

// checkOutput fails the test for a verdict whose output holds a control character or a line that
// would be read as a workflow command.
func checkOutput(t *testing.T, v Verdict) {
	t.Helper()
	for _, l := range v.Lines {
		if strings.HasPrefix(strings.TrimLeftFunc(l, unicode.IsSpace), "::") {
			t.Fatalf("a workflow command in the output: %q", l)
		}
		for _, r := range l {
			if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' {
				t.Fatalf("a control character %U in the output line %q", r, l)
			}
		}
	}
}

// The lines the fuzz target injects, and the forms of the template it injects them into. Each form is a way
// that the renderer shows the same unchecked box in the same section as the plain one: the characters of the
// heading and of the box written as character references (the renderer reads them as the characters), and a
// byte-order mark in front of the heading at the start of the description (it drops it).
const (
	plainBox      = "- [ ] injected"
	referencedBox = "- &#91;&#32;&#93; injected"
	plainHeading  = "## Merge readiness"
	// referencedHeading spells the space of the title as a character reference.
	referencedHeading = "## Merge&#32;readiness"
)

// fuzzSpellings are the spellings the fuzz target injects.
var fuzzSpellings = spellingForms()

// injected returns the ticked template with an unticked box inserted after the heading of its section, at
// the line chosen by at, preceded by whatever the fuzzer put before it (middle), and the whole between a
// prefix and a suffix that the fuzzer supplies. The box is a plain line of its own.
func injected(prefix, middle, suffix string, at uint) string {
	return injectedIn(ticked, prefix, middle, suffix, plainBox, at)
}

// injectedIn is injected for the template and the box line it is given.
func injectedIn(template, prefix, middle, suffix, box string, at uint) string {
	lines := strings.Split(strings.TrimSuffix(template, "\n"), "\n")
	at = 1 + at%uint(len(lines))
	withBox := append(append(append([]string{}, lines[:at]...), middle, box), lines[at:]...)
	return prefix + "\n" + strings.Join(withBox, "\n") + "\n" + suffix
}

// injectedFromStart is the template with the box inserted, as the whole description (no prefix), after a
// byte-order mark.
func injectedFromStart(template, middle, suffix, box string, at uint) string {
	return "\uFEFF" + strings.TrimPrefix(injectedIn(template, "", middle, suffix, box, at), "\n")
}

// FuzzJudge: whatever the description holds, the judgment ends, its output holds no control character and no
// line that starts a workflow command, and an unticked box inserted inside the section of an otherwise
// ticked template is never green, whatever stands before and after the section and whatever stands between
// the heading and the box (heading-like lines of every kind, fences, comments, HTML blocks, quotes).
//
// The box is also injected in the forms of the renderer that are not the plain line (see referencedBox): with
// character references for its brackets and its space, in a template whose heading is written with one, and
// after a byte-order mark; the naive reading decodes them as the renderer does, so none is green either.
// The last argument chooses one of the spellings of spellingForms (the marker of the item, a further marker,
// the brackets escaped or written as references, the marker alone in its line, a quote, CRLF), and the seeds
// are all of them, so the fuzzer starts from every combination and mutates around it.
//
// What this proves, and what it does not: the naive reading knows no structure and never ends the section,
// so it counts the injected line whatever stands around it, and that is what the target exercises (a
// weakening of it, such as an end-of-section rule, is found at once). A regression of the structured
// reading is masked by the naive one: it is covered by the unit tests and by the oracle, not by this target.
func FuzzJudge(f *testing.F) {
	for _, seed := range []string{
		"", section, ticked, heading + "- [ ] a\n", "```\n" + section + "```\n", "<!--\n" + section, "- a\n  ```\n" + section,
		"> ## Merge readiness\n> - [ ] a\n", "## Merge readiness\n1. [ ] a\n", "<!-- c --> ```\n" + heading,
		// Two odd features of one description: a character reference with a CRLF ending, a byte-order mark with a
		// quoted heading, with a heading written with a reference, with a box written with references, with
		// a second mark.
		"## Merge&#32;readiness\r\n\r\n- [&#32;] a\r\n", "\uFEFF> ## Merge readiness\r\n> - [ ] a\r\n",
		"\uFEFF## Merge&#32;readiness\n- &#91;&#32;&#93; a\n", "\uFEFF\uFEFF## Merge readiness\n- [ ] a\n",
		"&#35;&#35; Merge readiness\n&#45; [ ] a\n", "\uFEFF```\n" + section, "## Merge&#32\n- [&#32] a\n",
		"## a" + strings.Repeat(" ", 100) + "b", "::error::x\n" + heading + "- [ ] ::error::y\n", "\r\n\r\r\n", "\xff\xfe",
	} {
		f.Add(seed, "", "", uint(0), uint(0))
	}
	for _, middle := range []string{
		"```sh\n# run this\n```", "<!--\n# c\n-->", "<div>\n## Other\n</div>", "<pre>\n# Other\n</pre>", "<div>\n```\n# x\n</div>",
		"<!-->\n\n    # x", "    # x", "# x", "Notes\n---", "<!-- c --> ## Other", "> ## Other", "### x", "<details>\n## x\n</details>",
		"1. [x] a", "~~~\n## x\n~~~", "<h2>Other</h2>", "##", "\u00a0## x", "| a | b |\n|---|---|\n| - [ ] x | y |",
		"text[^1]\n\n[^1]: a note", "[^1]: - [x] done", "&#45; [ ] x", "- &#32;[ ] x", "\uFEFF- [ ] x", "- [&#x78;] x", "- [&#32;]&#33;x",
	} {
		f.Add("", middle, "", uint(2), uint(0))
	}
	f.Add("<!--", "", "-->", uint(3), uint(0))
	f.Add("```", "", "```", uint(5), uint(0))
	f.Add("<div>\n```", "", "</div>", uint(1), uint(0))
	f.Add("[ ]: x\n", "", "\n## Merge readiness\n", uint(2), uint(0))
	for form := range fuzzSpellings {
		f.Add("", "", "", uint(2), uint(form))
	}
	f.Fuzz(func(t *testing.T, body, middle, suffix string, at, form uint) {
		checkOutput(t, Judge(body))
		if v := Judge(injected(body, middle, suffix, at)); v.Pass {
			t.Fatalf("green with an unticked box injected (prefix %q, middle %q, suffix %q, line %d): %q", body, middle, suffix, at, v.Lines)
		}
		referencedTicked := strings.Replace(ticked, plainHeading, referencedHeading, 1)
		spelled := fuzzSpellings[form%uint(len(fuzzSpellings))]
		forms := []struct{ name, description string }{
			{"a box spelled as " + spelled.name, lineEndings(injectedIn(ticked, body, middle, suffix, spelled.box, at), spelled.crlf)},
			{"a box written with references", injectedIn(ticked, body, middle, suffix, referencedBox, at)},
			{"a heading written with a reference", injectedIn(referencedTicked, body, middle, suffix, plainBox, at)},
			{"a heading and a box written with references", injectedIn(referencedTicked, body, middle, suffix, referencedBox, at)},
			{"a byte-order mark before the heading", injectedFromStart(ticked, middle, suffix, plainBox, at)},
			{"a byte-order mark, a reference in the heading and in the box", injectedFromStart(referencedTicked, middle, suffix, referencedBox, at)},
		}
		for _, form := range forms { // subtests: a fuzz iteration reports the form that was green, there is no case to run alone
			if v := Judge(form.description); v.Pass {
				t.Fatalf("green with an unticked box injected as %s (prefix %q, middle %q, suffix %q, line %d): %q", form.name, body, middle, suffix, at, v.Lines)
			}
		}
	})
}
