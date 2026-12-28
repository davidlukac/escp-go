package readiness

import (
	"html"
	"slices"
	"strings"
	"unicode"
)

// Limits and markers of the Markdown the scans read.
const (
	// maxIndent is the most spaces a heading or a fence may have before it; four make an indented code block.
	maxIndent = 3
	// maxHeadingLevel is the deepest ATX heading.
	maxHeadingLevel = 6
	// minFence is the shortest run of backticks or tildes that opens a fence.
	minFence = 3
	// maxMarkerDigits is the longest number of an ordered list marker.
	maxMarkerDigits = 9
	// taskBoxLen is the length of "[ ]".
	taskBoxLen = 3

	commentOpen  = "<!--"
	commentClose = "-->"

	bullets    = "-*+"
	fenceChars = "`~"
	quote      = '>'
)

// line is one line of the description as runes: the structural characters are ASCII, but a no-break
// space or another space in a box is a character of its own.
type line []rune

// isBlank is a space, a tab or a no-break space.
func isBlank(r rune) bool { return r == ' ' || r == '\t' || r == '\u00a0' }

// isSpaceOrTab is a space or a tab: what separates a marker from its text in the strict reading.
func isSpaceOrTab(r rune) bool { return r == ' ' || r == '\t' }

// countIndent is the number of spaces at the start of l, counted up to limit. Whether the count stops at
// limit or one past it is not observable: every caller passes maxIndent+1 and tests for more than maxIndent,
// or passes maxIndent after fenceMarker has refused a line indented by four or more, so the mutant that
// counts one more is equivalent (no input tells the two apart).
func countIndent(l line, limit int) int {
	count := 0
	for count < limit && count < len(l) && l[count] == ' ' {
		count++
	}
	return count
}

// decodeReferences is l with each character reference (&#32;, &#x20;, &nbsp;) replaced by the character it
// stands for, which is how the renderer reads the text of a heading and of a task list item: a space or a
// bracket written as a reference is a space or a bracket there, though it is never a marker of the
// structure (a reference does not make a "#" of a heading or a "-" of a list item, and the callers apply it
// to the text after those). The decoder of the standard library also reads a reference that has no closing
// semicolon, which the renderer shows as text: the reading is stricter there, and a description whose
// reading differs from the renderer's in that direction is red.
func decodeReferences(l line) line {
	if !slices.Contains(l, '&') {
		return l
	}
	return line(html.UnescapeString(string(l)))
}

// asciiPunctuation is the characters that a backslash before them makes plain text.
const asciiPunctuation = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

// unescape is l with each backslash escape removed: a backslash before an ASCII punctuation character stands
// for that character, so an escaped bracket or an escaped marker is the bracket or the marker in the text
// the renderer shows.
func unescape(l line) line {
	if !slices.Contains(l, '\\') {
		return l
	}
	plain := make(line, 0, len(l))
	for i := 0; i < len(l); i++ {
		if l[i] == '\\' && i+1 < len(l) && strings.ContainsRune(asciiPunctuation, l[i+1]) {
			i++
		}
		plain = append(plain, l[i])
	}
	return plain
}

// renderedText is the text the renderer shows for l, which is where it looks for the box of a task list
// item: the character references decoded and the backslash escapes removed. Both are applied to the whole
// text, references first, so that a text where the two meet (a reference for a backslash before a bracket)
// reads as the box the renderer would not show: the reading is stricter there, and red.
func renderedText(l line) line { return unescape(decodeReferences(l)) }

// skip returns the position of the first rune at or after pos for which keep is false.
func skip(l line, pos int, keep func(rune) bool) int {
	for pos < len(l) && keep(l[pos]) {
		pos++
	}
	return pos
}

// hasAt reports whether l has the ASCII text s at pos.
func hasAt(l line, pos int, s string) bool {
	for i := range len(s) {
		if pos+i >= len(l) || l[pos+i] != rune(s[i]) {
			return false
		}
	}
	return true
}

// notFound is what indexFrom returns for a text that is not there.
const notFound = -1

// indexFrom is the position of the first occurrence of s in l at or after from, or notFound. The search stops
// at the end of l: a start at len(l) holds no text, so the mutant that also tries it is equivalent for the
// non-empty texts that every caller passes (an empty s is the input that would tell them apart, and none does).
func indexFrom(l line, from int, s string) int {
	for pos := from; pos < len(l); pos++ {
		if hasAt(l, pos, s) {
			return pos
		}
	}
	return notFound
}

// headingOf returns the level and the normalized title of an ATX heading line, and whether l is one.
func headingOf(l line) (level int, title string, ok bool) {
	start := countIndent(l, maxIndent+1)
	if start > maxIndent {
		return 0, "", false
	}
	level = skip(l, start, func(r rune) bool { return r == '#' }) - start
	if level == 0 || level > maxHeadingLevel {
		return 0, "", false
	}
	rest := l[start+level:]
	if len(rest) > 0 && !isSpaceOrTab(rest[0]) {
		return 0, "", false
	}
	return level, titleOf(rest), true
}

// stripInline is the text without its inline markup: emphasis and code marks, the brackets and the target of
// a link, and the tags of HTML. What the renderer shows as a title is what remains.
func stripInline(text line) line {
	plain := make(line, 0, len(text))
	// A search that fails once fails for every later start too, so it is not repeated: the time stays linear.
	noTagEnd, noLinkEnd := false, false
	for i := 0; i < len(text); i++ {
		switch r := text[i]; r {
		case '*', '_', '`', '~', '[':
		case ']':
			if i+1 < len(text) && text[i+1] == '(' && !noLinkEnd {
				if end := indexFrom(text, i+2, ")"); end != notFound {
					i = end
				} else {
					noLinkEnd = true
				}
			}
		case '<':
			if !noTagEnd {
				if end := indexFrom(text, i+1, ">"); end != notFound {
					i = end
					continue
				}
				noTagEnd = true
			}
			plain = append(plain, r)
		default:
			plain = append(plain, r)
		}
	}
	return plain
}

// titleOf is the title of a heading from the text after its marker: its closing sequence of # cut, its
// inline markup removed, its character references decoded, its whitespace collapsed and its case folded.
func titleOf(rest line) string {
	title := strings.Trim(string(rest), " \t")
	if strings.HasSuffix(title, "#") {
		stripped := []rune(strings.TrimRight(title, "#"))
		switch {
		case len(stripped) == 0:
			title = ""
		case isSpaceOrTab(stripped[len(stripped)-1]):
			title = string(stripped)
		}
	}
	return strings.ToLower(strings.Join(strings.Fields(string(decodeReferences(stripInline(line(title))))), " "))
}

// fenceMarker is the opening fence of l (its run of backticks or tildes), or nil when l opens none.
func fenceMarker(l line) line {
	start := countIndent(l, maxIndent+1)
	if start > maxIndent || start >= len(l) || !strings.ContainsRune(fenceChars, l[start]) {
		return nil
	}
	char := l[start]
	end := skip(l, start, func(r rune) bool { return r == char })
	if end-start < minFence {
		return nil
	}
	// The info string of a backtick fence has no backtick.
	if char == '`' && slices.Contains(l[end:], '`') {
		return nil
	}
	return l[start:end]
}

// closesFence reports whether l closes the fence: the same character, at least as long, then only blanks.
func closesFence(l, fence line) bool {
	marker := fenceMarker(l)
	if marker == nil || marker[0] != fence[0] || len(marker) < len(fence) {
		return false
	}
	start := countIndent(l, maxIndent)
	rest := l[start+len(marker):]
	return skip(rest, 0, isSpaceOrTab) == len(rest)
}

// listMarkerEnd is the end of the list marker at pos (a bullet, or digits and a . or )), or pos when
// there is none.
func listMarkerEnd(l line, pos int) int {
	if pos < len(l) && strings.ContainsRune(bullets, l[pos]) {
		return pos + 1
	}
	end := pos
	for end < len(l) && end-pos < maxMarkerDigits && unicode.IsDigit(l[end]) {
		end++
	}
	if end > pos && end < len(l) && (l[end] == '.' || l[end] == ')') {
		return end + 1
	}
	return pos
}

// skipBlanksAndQuotes is the position after the blanks and the > of a quote at or after pos.
func skipBlanksAndQuotes(l line, pos int) int {
	return skip(l, pos, func(r rune) bool { return isBlank(r) || r == quote })
}

// skipFootnoteLabel is the position after the label of a footnote definition ("[^label]:", the label being
// any characters up to the closing bracket) and the blanks after it, when one starts at pos; otherwise pos.
// The renderer shows a task item in the text of a footnote at the end of the page.
func skipFootnoteLabel(l line, pos int) int {
	const labelOpen, labelClose = "[^", "]:"
	if !hasAt(l, pos, labelOpen) {
		return pos
	}
	end := indexFrom(l, pos+len(labelOpen), labelClose)
	if end == notFound {
		return pos
	}
	return skipBlanksAndQuotes(l, end+len(labelClose))
}

// item is what a line shows of a list item that may be a task.
type item struct {
	// box is true when the line has the shape of a box: "[", one character and "]" after the markers.
	box bool
	// unticked is true for a box that is not ticked.
	unticked bool
	// text is what follows the box.
	text string
	// markerOnly is true when the line holds list markers and nothing after them: the item goes on in the
	// next line, which the renderer reads as the first line of its text, so a box there is the box of the item.
	markerOnly bool
}

// continuedIndent is the indentation that the next line of a marker line needs for the strict reading to
// take it as the text of the item: the width of a bullet and its blank.
const continuedIndent = 2

// boxChars reads the character between the brackets of rest, which starts with a box shape "[", one
// character and "]": whether the box is unticked, and whether the character is one of a box at all.
func boxChars(rest line) (unticked, ok bool) {
	switch rest[1] {
	case ' ':
		return true, true
	case 'x', 'X':
		return false, true
	default:
		return false, false
	}
}

// strictBox reads l as a list item that starts with a box, and says which: ticked or not, and its text.
// The marker is -, * or + followed by a space or a tab; the box is [ ] (unticked) or [x] or [X] (ticked),
// followed by the end of the line or a space or a tab. What follows the marker is read as the renderer
// shows it (renderedText), so "[&#32;]" and "\[ ]" are the box "[ ]". A line that is only a marker is a
// markerOnly item, and when continued is true (the line before it was one) l is the text of that item and
// needs the indentation of its content. A further marker before the box ("- - [ ] a", "- &#45; [ ] a") is
// not read: the naive reading finds that box, and the markup is ambiguous.
func strictBox(l line, continued bool) item {
	pos := skip(l, 0, isSpaceOrTab)
	if continued {
		if pos < continuedIndent {
			return item{}
		}
		return strictTail(l[pos:], false)
	}
	if pos >= len(l) || !strings.ContainsRune(bullets, l[pos]) {
		return item{}
	}
	pos++
	if pos < len(l) && !isSpaceOrTab(l[pos]) {
		return item{}
	}
	return strictTail(l[pos:], true)
}

// strictTail reads the text of an item, from after its marker: marked tells that the marker is in front of it.
func strictTail(text line, marked bool) item {
	rest := renderedText(text)
	rest = rest[skip(rest, 0, isSpaceOrTab):]
	if len(rest) == 0 {
		return item{markerOnly: marked}
	}
	if len(rest) < taskBoxLen || rest[0] != '[' || rest[2] != ']' {
		return item{}
	}
	tail := rest[taskBoxLen:]
	if len(tail) > 0 && !isSpaceOrTab(tail[0]) {
		return item{}
	}
	unticked, ok := boxChars(rest)
	if !ok {
		return item{}
	}
	return item{box: true, unticked: unticked, text: strings.Trim(string(tail), " \t")}
}

// naiveBox reads l as an unticked task list item, whatever is in front of it: a quote prefix, any list
// marker (bullets, numbers), nested markers, tabs and no-break spaces, after a footnote label as well. At
// least one marker and a blank after it (or the end of the line), then, in the text as the renderer shows
// it (renderedText), any number of further markers with or without a blank, "[", one whitespace character
// and "]". A line that is only markers is a markerOnly item, and when continued is true (the line before it
// was one) l is the text of that item, whatever its indentation.
func naiveBox(l line, continued bool) item {
	pos := skipFootnoteLabel(l, skipBlanksAndQuotes(l, 0))
	if continued {
		return naiveTail(l[pos:], false)
	}
	after := listMarkerEnd(l, pos)
	if after == pos || (after < len(l) && !isBlank(l[after])) {
		return item{}
	}
	return naiveTail(l[after:], true)
}

// naiveTail reads the text of an item, from after its marker: marked tells that the marker is in front of it.
func naiveTail(text line, marked bool) item {
	rest := renderedText(text)
	pos, inner := 0, false
	for {
		pos = skip(rest, pos, func(r rune) bool { return unicode.IsSpace(r) || r == quote })
		end := listMarkerEnd(rest, pos)
		if end == pos {
			break
		}
		pos, inner = end, true
	}
	if pos >= len(rest) {
		return item{markerOnly: marked || inner}
	}
	rest = rest[pos:]
	if len(rest) < taskBoxLen || rest[0] != '[' || rest[2] != ']' || !unicode.IsSpace(rest[1]) {
		return item{}
	}
	return item{box: true, unticked: true, text: strings.Trim(string(rest[taskBoxLen:]), " \t")}
}
