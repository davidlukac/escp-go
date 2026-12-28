// Package readiness judges the "Merge readiness" section of a pull request description: it lists the
// boxes of the section that are not ticked and says whether the pull request may pass the check. It is
// the library part of the command internal/mergereadiness, a build tool of this repository.
//
// The description is untrusted input and is read as text: no regular expression is applied to it,
// every scan is a loop over the characters, so the time is linear in its size whatever it contains (a test
// compares the time of two sizes of descriptions of a dozen kinds, among them descriptions made of titled
// headings, which the notes of a verdict look up in a set). The command reads it from the file named by
// -body-file, at most 1 MiB, and reads nothing else, no environment variable and no other file: a test
// reads the sources of the command and fails on an import or a use of package os that is not on its list,
// and on a call of os.Open whose argument is not the parameter that names the file, so a read of the
// environment by any name, or of another file by a literal path, is noticed. The description of a pull
// request is at most 65536 characters, which is at most 256 KiB, and an environment value of that size does
// not fit the limit of an argument on Linux.
//
// # What counts
//
// The section starts at the heading "## Merge readiness" (the title is compared without regard to case,
// without its inline markup such as emphasis, code marks and link brackets, and with its whitespace
// collapsed; up to three spaces may precede the heading) and ends at the next heading of level 1 or 2, so
// a "### Pending work" subsection belongs to it. A box is a list item, with the marker -, * or +, whose
// text starts with [ ] (unticked) or [x] or [X] (ticked). Lines end with LF, CRLF or CR. The text of a
// heading and the text of a box are read as the renderer shows them: the character references decoded (a
// space, a bracket or a letter written as "&#32;", "&#x5b;" or "&nbsp;" is that character, and it makes
// neither the "#" of a heading nor the marker that starts a list item) and the backslash escapes
// removed. The box of a list item is matched on the rendered text of the first paragraph of the item: one
// more list marker may stand before the bracket, however it is written, and an item whose marker line holds
// nothing else has its text in the next line. One byte-order mark at the start of the description is
// dropped. A heading whose title only looks like the title (a zero-width character or a soft hyphen inside
// it, for example) is another title, and a description with no heading of the title has no section.
//
// # Stricter than the renderer, and cross-checked
//
// The renderer of the hosting service is the only judge of what a reader sees and this package is not
// it, so the description is read twice, and a disagreement in the direction of more unticked boxes is
// red. The structured reading follows headings, fenced code blocks and HTML comments: a fence is opened by
// a line that starts with it, a comment hides text only when it starts a line and is closed later (the
// forms "<!-->" and "<!--->" are complete comments), and neither combines with the other on one line. The
// naive reading knows no structure and does not end: from the first line titled "Merge readiness" in any
// form (an ATX heading at any level, a quoted heading, a Setext heading, a heading in HTML, a title in bold
// type) to the end of the description it counts every line that has the shape of an unticked task list
// item, with any list marker, nested markers, further markers before the bracket, a quote prefix, a footnote
// label in front of it, a numbered item, a tab or a no-break space, an escaped bracket, the text of an item
// in the line after its marker, in code, comments, HTML blocks and later sections as well. When the naive
// reading finds more unticked boxes than the structured one, the markup is ambiguous and the verdict is red:
// a box that this package does not read must not turn the check green. A section with no box that it reads is red too, because it
// is the template's section with its markup damaged, or a heading it does not read. What backs the promise
// is the renderer's own output for the descriptions recorded in testdata/oracle (the test compares the
// verdict with the boxes the renderer shows unchecked; the recordings are made with the endpoint of the
// service that renders Markdown, which stands for the page of a pull request and has no repository
// context), a set of descriptions generated from every combination of the positions where a box can be
// written differently (the marker, the spelling of the brackets, a further marker, a marker alone in its
// line, a quote, the line endings), all of which are judged red and part of which is recorded, and a fuzz
// target that injects an unticked box in those spellings and in others (plain, written with references,
// after a byte-order mark): a form of markup that nobody recorded or generated may still be read
// differently by the renderer, so the promise is held to those forms and is not a proof.
//
// The consequences are the price of failing closed, and the output says what to do about each:
//
//   - The section must be the last one of the description: a box in a section after it is reported.
//   - A copy of the section in a code block, in a comment or in an HTML block is reported, with the line
//     that holds its title; remove the checkboxes of the copy, or the copy.
//   - A box in an indented code block, in an HTML block, in a fence or a comment inside the section, an
//     empty "- [ ]" item, or a Setext heading that ends the section in the renderer, is reported where the
//     renderer shows none.
//
// A description without a line titled "Merge readiness", an empty one and an empty file pass with a
// message. A description with the section twice is judged section by section and is red when any box of
// any of them is unticked. Only ATX headings are read as the heading of the section by the structured
// reading; a section with another form of heading is judged by the naive reading, which is red unless
// every box is ticked and then reports a section with no boxes it reads.
//
// # Output
//
// A verdict is a few lines. A box is printed after the fixed prefix "  - [ ] line N: ", so a line of the
// output never starts with the text of a box; the runner of the hosting service trims leading blanks
// before it looks for a workflow command, so the fixed prefix is what protects, together with the
// sanitizing: every control character in a box's text is replaced with "?" and a text is cut at 200
// characters. At most 50 boxes are listed, then a line "... and N more". A file that cannot be read, or
// is larger than 1 MiB, is a red verdict with a message.
package readiness
