package readiness

import "strings"

const (
	// sectionTitle is the normalized title of the section's heading.
	sectionTitle = "merge readiness"
	// sectionLevel is the level of the section's heading; a heading of this level or a shallower one ends it.
	sectionLevel = 2
)

// byteOrderMark is the character U+FEFF that a text file may start with: the renderer drops one at the start
// of a description, and reads it as text anywhere else.
const byteOrderMark = "\uFEFF"

// splitLines is the description as lines, whatever its line endings, without the byte-order mark it may
// start with (one: a second one is text, as in the renderer).
func splitLines(body string) []line {
	text := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(body, byteOrderMark), "\r\n", "\n"), "\r", "\n")
	parts := strings.Split(text, "\n")
	lines := make([]line, len(parts))
	for i, part := range parts {
		lines[i] = line(part)
	}
	return lines
}

// box is a line that holds an unticked box: its number (counted from 1) and the text after the box.
type box struct {
	line int
	text string
}

// structure is what the structured reading found.
type structure struct {
	headings []int // the line of each heading of a merge readiness section
	unticked []box // the unticked boxes in those sections
	ticked   int   // the number of ticked boxes in them
}

// commentState follows the HTML comments across lines.
type commentState struct {
	// closesLater[i] tells whether a line after line i holds the end of a comment.
	closesLater []bool
	open        bool
}

// newCommentState prepares the look-ahead for the lines.
func newCommentState(lines []line) *commentState {
	state := &commentState{closesLater: make([]bool, len(lines))}
	seen := false
	for i := len(lines) - 1; i >= 0; i-- {
		state.closesLater[i] = seen
		seen = seen || indexFrom(lines[i], 0, commentClose) >= 0
	}
	return state
}

// visibleLines calls visit with the index and the text of each line that the structured reading looks
// at: a line in a fenced code block, or in a comment that is closed later, is not looked at.
func visibleLines(lines []line, visit func(int, line)) {
	comments := newCommentState(lines)
	var fence line
	for i, l := range lines {
		if fence != nil {
			if closesFence(l, fence) {
				fence = nil
			}
			continue
		}
		pos := 0
		if comments.open {
			end := indexFrom(l, 0, commentClose)
			if end == notFound {
				continue
			}
			pos = end + len(commentClose)
			comments.open = false
		} else if fence = fenceMarker(l); fence != nil {
			continue
		}
		var open bool
		pos, open = skipLeadingComments(l, pos, comments.closesLater[i])
		comments.open = open
		if !open {
			visit(i, l[pos:])
		}
	}
}

// skipLeadingComments skips the comments that start at pos, after up to three spaces. It returns the
// position after them and whether the last one stays open on the following lines. A comment that is
// never closed is text: it hides nothing.
func skipLeadingComments(l line, pos int, closesLater bool) (next int, open bool) {
	for {
		indent := countIndent(l[pos:], maxIndent+1)
		start := pos + indent
		if indent > maxIndent || !hasAt(l, start, commentOpen) {
			return pos, false
		}
		end := commentEnd(l, start+len(commentOpen))
		if end == notFound {
			if closesLater {
				return len(l), true
			}
			return pos, false
		}
		pos = end
	}
}

// commentEnd is the position after the end of the comment whose text starts at from, or notFound. The
// renderer reads "<!-->" and "<!--->" as comments that are complete.
func commentEnd(l line, from int) int {
	switch {
	case hasAt(l, from, ">"):
		return from + len(">")
	case hasAt(l, from, "->"):
		return from + len("->")
	}
	if end := indexFrom(l, from, commentClose); end != notFound {
		return end + len(commentClose)
	}
	return notFound
}

// structuredPass reads the headings, fences and comments, and the boxes of the sections.
func structuredPass(lines []line) structure {
	var found structure
	inside := false
	// markerLine is the index of the last line that was only list markers: the next line is the text of its
	// item. None yet is -1, so that the first line, which is never inside a section, is not taken for one.
	markerLine := -1
	visibleLines(lines, func(index int, l line) {
		if level, title, ok := headingOf(l); ok && level <= sectionLevel {
			inside = level == sectionLevel && title == sectionTitle
			if inside {
				found.headings = append(found.headings, index+1)
			}
			return
		}
		if !inside {
			return
		}
		read := strictBox(l, index == markerLine+1)
		if read.markerOnly {
			markerLine = index
		}
		switch {
		case !read.box:
		case read.unticked:
			found.unticked = append(found.unticked, box{line: index + 1, text: read.text})
		default:
			found.ticked++
		}
	})
	return found
}

// naiveTitle is the normalized title a line would have as a heading, whatever its form: the title of an
// ATX heading, also in a quote, and otherwise the whole line without its markup, so that a Setext heading,
// a heading in HTML or a title in bold type is found as well.
func naiveTitle(l line) string {
	rest := l[skipBlanksAndQuotes(l, 0):]
	if _, title, ok := headingOf(rest); ok {
		return title
	}
	return titleOf(rest)
}

// naivePass reads no structure and never ends the section: it returns the line of every line titled
// "merge readiness" in any form, and every line after the first of them that has the shape of an
// unticked box, in code, comments and later sections too.
func naivePass(lines []line) (starts []int, boxes []box) {
	// continued tells that the line before was only list markers: this one is the text of its item.
	continued := false
	for i, l := range lines {
		if naiveTitle(l) == sectionTitle {
			starts = append(starts, i+1)
			continued = false
			continue
		}
		if len(starts) == 0 {
			continue
		}
		read := naiveBox(l, continued)
		continued = read.markerOnly
		if read.box {
			boxes = append(boxes, box{line: i + 1, text: read.text})
		}
	}
	return starts, boxes
}
