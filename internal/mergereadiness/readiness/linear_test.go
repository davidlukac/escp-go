package readiness

import (
	"strings"
	"testing"
	"time"
)

// The time of a judgment is linear in the size of the description. A stopwatch against a fixed bound cannot
// show it (a quadratic scan of 1 MiB takes about half a second, well inside any bound that a slow machine
// allows), so the test compares two sizes: a body 16 times larger takes about 16 times as long when the time
// is linear and about 256 times as long when it is quadratic, whatever the speed of the machine. The least of
// a few runs is taken, so that a pause of the machine (a collection of garbage, another process) does not
// count, and the limit is three times the linear ratio.
const (
	// smallBody and largeBody are the sizes of the two descriptions, in bytes (each is a little larger, by
	// the text that a case puts before the part that grows): largeBody is the limit of the command.
	smallBody = 1 << 16
	largeBody = 1 << 20
	// slack is how many times the linear growth of the time the test accepts.
	slack = 3
	// runs is how many times each description is judged; the least time counts.
	runs = 5
)

// fill returns the text repeated up to about size bytes.
func fill(text string, size int) string { return strings.Repeat(text, size/len(text)+1)[:size] }

// leastTime is the least time of runs judgments of the description.
func leastTime(body string) time.Duration {
	least := time.Duration(1<<63 - 1)
	for range runs {
		started := time.Now()
		Judge(body)
		least = min(least, time.Since(started))
	}
	return least
}

func TestTheTimeOfAJudgmentIsLinearInTheSizeOfTheDescription(t *testing.T) {
	tests := []struct {
		name string
		body func(size int) string
	}{
		// Every line is the heading of a section: the notes look each of them up in the list of headings.
		{"lines that are headings of the title", func(size int) string { return fill("## merge readiness\n", size) }},
		{"lines that are headings of the title, with a trailing sequence", func(size int) string { return fill("## Merge readiness ##\n", size) }},
		{"lines that are headings of the title, with references", func(size int) string { return fill("## Merge&#32;readiness\n", size) }},
		{"lines that are quoted headings of the title", func(size int) string { return fill("> ## Merge readiness\n", size) }},
		{"lines that hold the title and are not headings", func(size int) string { return fill("Merge readiness\n", size) }},
		{"headings of the title, each with a box", func(size int) string { return fill("## Merge readiness\n- [ ] a\n", size) }},
		{"boxes written with references", func(size int) string { return heading + fill("- &#91;&#32;&#93; a\n", size) }},
		{"ampersands in a box", func(size int) string { return heading + "- " + fill("&", size) + "[ ] x\n" }},
		{"ampersands and numeric openers in a box", func(size int) string { return heading + "- " + fill("&#", size) + "[ ] x\n" }},
		{"ampersands and names in a box", func(size int) string { return heading + "- " + fill("&amp", size) + "[ ] x\n" }},
		{"ampersands and names in a title", func(size int) string { return "## " + fill("&amp", size) + "\n" + heading + "- [ ] x\n" }},
		{"a long name after an ampersand", func(size int) string { return heading + "- &" + fill("a", size) + "[ ] x\n" }},
		{"lines of ampersands", func(size int) string { return heading + fill("- &&&&&&&&&&&&&&&&&&&&\n", size) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			small, large := tt.body(smallBody), tt.body(largeBody)
			sizes := float64(len(large)) / float64(len(small))
			quick, slow := leastTime(small), leastTime(large)
			if ratio := float64(slow) / float64(max(quick, 1)); ratio > slack*sizes {
				t.Errorf("%d bytes took %v and %d bytes took %v: %.0f times as long for %.0f times the size (limit %.0f times)",
					len(small), quick, len(large), slow, ratio, sizes, slack*sizes)
			}
		})
	}
}
