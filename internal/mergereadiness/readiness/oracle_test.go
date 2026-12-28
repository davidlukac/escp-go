package readiness

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The oracle: GitHub's own renderer is the ground truth of what a reader sees. Each description in
// testdata/oracle/NN-name.md has the HTML that GitHub rendered for it next to it (NN-name.html,
// recorded with `make oracle-refresh`, which needs `gh auth` and is not run in CI). The test reads
// from the recorded HTML which task-list checkboxes of the "Merge readiness" section are unchecked and
// holds Judge to two promises: it reports at least as many unticked boxes as the renderer shows, and it
// is red whenever the renderer shows one. Where Judge is stricter than the renderer, the expectation
// below says so.
var (
	headingTag    = regexp.MustCompile(`(?s)<h([1-6])[^>]*>(.*?)</h[1-6]>`)
	tagText       = regexp.MustCompile(`<[^>]*>`)
	checkboxTag   = regexp.MustCompile(`<input[^>]*type="checkbox"[^>]*>`)
	checkedAttr   = regexp.MustCompile(`\schecked[\s=>]`)
	renderedTitle = regexp.MustCompile(`^(?i)merge\s+readiness$`)
)

// rendered is what the recorded HTML shows of the section: whether the section exists, and how many
// checkboxes after its heading, up to the next heading of level 1 or 2, are unchecked.
func rendered(html string) (found bool, unchecked int) {
	headings := headingTag.FindAllStringSubmatchIndex(html, -1)
	for i, h := range headings {
		title := strings.TrimSpace(tagText.ReplaceAllString(html[h[4]:h[5]], ""))
		if !renderedTitle.MatchString(title) {
			continue
		}
		found = true
		end := len(html)
		for _, next := range headings[i+1:] {
			if level := html[next[2]:next[3]]; level == "1" || level == "2" {
				end = next[0]
				break
			}
		}
		for _, box := range checkboxTag.FindAllString(html[h[1]:end], -1) {
			if !checkedAttr.MatchString(box) {
				unchecked++
			}
		}
	}
	return found, unchecked
}

// generatedPrefix starts the name of a generated description (spellings_test.go); the hand-made ones are
// numbered.
const generatedPrefix = "gen-"

// oracleCases says what Judge must answer for each description: pass, and the reason when it is
// stricter than the renderer.
var oracleCases = map[string]struct {
	pass bool
	note string
}{
	"01-template-unticked":                           {false, ""},
	"02-template-ticked":                             {true, ""},
	"03-no-section":                                  {true, ""},
	"04-inline-code-comment-marker":                  {false, ""},
	"05-unclosed-inline-comment-marker":              {false, ""},
	"06-comment-then-fence-on-one-line":              {false, ""},
	"07-fence-in-list-item":                          {false, ""},
	"08-fence-line-in-html-block":                    {false, ""},
	"09-ordered-box":                                 {false, ""},
	"10-ordered-box-with-parenthesis":                {false, ""},
	"11-nested-list-box":                             {false, ""},
	"12-quoted-box":                                  {false, ""},
	"13-quoted-heading":                              {false, ""},
	"14-no-break-space-in-box":                       {false, ""},
	"15-two-spaces-in-title":                         {false, ""},
	"16-html-block-heading-without-blank-line":       {false, "the renderer shows raw HTML, Judge reads a heading"},
	"17-box-in-html-block":                           {false, "the renderer shows raw HTML, Judge reads a box"},
	"18-indented-code-box":                           {false, "the renderer shows code, Judge reads a box"},
	"19-setext-heading-ends-section":                 {false, "the renderer ends the section at the underlined heading"},
	"20-tilde-fence-quoting-the-section":             {false, "the renderer shows code, Judge reads a quoted heading"},
	"21-long-fence-quoting-the-section":              {false, "the renderer shows code, Judge reads a quoted heading"},
	"22-tab-after-marker":                            {false, ""},
	"23-star-marker":                                 {false, ""},
	"24-empty-box":                                   {false, "the renderer shows no task for an empty box, Judge reports it"},
	"25-text-glued-to-box":                           {false, "the renderer shows no task, Judge reports the shape"},
	"26-escaped-comment-marker":                      {false, ""},
	"27-unclosed-fence-in-quote":                     {false, ""},
	"28-fence-indented-four-in-list":                 {false, ""},
	"29-comment-box-on-one-line":                     {true, ""},
	"30-comment-box-over-lines":                      {false, "the renderer hides the comment, Judge reports a box in it"},
	"31-level-3-heading":                             {false, "Judge reads the section at any level"},
	"32-marker-without-space":                        {false, "the section has no box: a markup the renderer shows as text"},
	"33-section-without-boxes":                       {false, ""},
	"34-other-section-after":                         {false, "the section must be the last one: the naive reading reads to the end"},
	"35-fence-with-hash-line-then-ordered-box":       {false, ""},
	"36-fence-with-hash-line-then-quoted-box":        {false, ""},
	"37-fence-with-hash-line-then-nbsp-box":          {false, ""},
	"38-fence-with-hash-line-then-nested-box":        {false, ""},
	"39-comment-with-hash-line-then-ordered-box":     {false, ""},
	"40-html-block-heading-line-then-box":            {false, ""},
	"41-details-heading-line-then-box":               {false, ""},
	"42-comment-then-heading-text-then-box":          {false, ""},
	"43-pre-heading-line-then-box":                   {false, ""},
	"44-table-heading-line-then-box":                 {false, ""},
	"45-script-heading-line-then-box":                {false, ""},
	"46-quoted-html-block-heading-line-then-box":     {false, ""},
	"47-indented-heading-line-in-html-block":         {false, ""},
	"48-fence-in-html-block-then-hash-line-then-box": {false, ""},
	"49-short-comment-opener-then-code-then-box":     {false, ""},
	"50-fence-in-html-block-indented-hash-then-box":  {false, ""},
	"51-tilde-fence-in-html-block-then-box":          {false, ""},
	"52-found-by-differential-fuzz-comment-opener":   {false, ""},
	"53-found-by-differential-fuzz-footnote":         {false, ""},
	"54-setext-heading-level-2-title":                {false, ""},
	"55-setext-heading-level-1-title":                {false, ""},
	"56-raw-html-heading-title":                      {false, ""},
	"57-emphasis-in-title":                           {false, ""},
	"58-code-marks-in-title":                         {false, ""},
	"59-template-quoted-in-fence-above-section":      {false, "an honest copy of the template in a code block: red, with a note that names its title line"},
	"60-template-quoted-indented-above-section":      {false, "an honest copy of the template in an indented block: red, with a note that names its title line"},
	"61-comment-then-box-after-short-opener":         {false, ""},
	"63-footnote-definition-with-box-after-section":  {false, ""},
	"64-footnote-definition-with-ordered-box":        {false, ""},
	"65-footnote-continuation-with-box":              {false, ""},
	"66-table-cell-with-box":                         {true, "the renderer shows no task in a table cell"},
	"67-table-then-quoted-footnote-with-box":         {false, ""},
	"62-three-line-comment-with-boxes":               {false, "the renderer hides the comment, Judge reports the boxes in it"},
	"68-heading-with-space-reference":                {false, ""},
	"69-heading-with-letter-reference":               {false, ""},
	"70-heading-with-named-reference":                {false, ""},
	"71-box-with-bracket-references":                 {false, ""},
	"72-box-with-space-reference":                    {false, ""},
	"73-box-with-reference-before-bracket":           {false, ""},
	"74-box-with-reference-after-bracket":            {false, ""},
	"75-ticked-box-written-with-reference":           {true, "the renderer shows both boxes checked, one of them written with a reference"},
	"76-reference-glued-to-box":                      {false, "the renderer shows no task, Judge reports the shape"},
	"77-reference-without-semicolon":                 {false, "the renderer shows text, Judge decodes a reference that has no semicolon"},
	"78-byte-order-mark-before-heading":              {false, ""},
	"79-byte-order-mark-before-quoted-heading":       {false, ""},
	"80-byte-order-mark-in-the-middle":               {true, "the renderer shows a paragraph, not a heading: only a mark at the start of the description is dropped"},
	"81-two-byte-order-marks":                        {true, "the renderer shows a paragraph, not a heading: only one mark is dropped"},
	"82-byte-order-mark-and-references":              {false, ""},
	"83-reference-as-heading-marker":                 {true, "the renderer shows a paragraph, not a heading: a reference does not make the marker"},
	"84-reference-as-list-marker":                    {false, "the renderer shows text, not an item: the section has no box"},
	"85-quoted-box-with-reference-before-bracket":    {false, ""},
	"86-escaped-open-bracket":                        {false, ""},
	"87-escaped-close-bracket":                       {false, ""},
	"88-both-brackets-escaped":                       {false, ""},
	"89-escaped-bracket-and-space-reference":         {false, ""},
	"90-inner-marker-as-reference":                   {false, ""},
	"91-inner-marker-as-hexadecimal-reference":       {false, ""},
	"92-inner-star-marker-as-reference":              {false, ""},
	"93-inner-marker-and-box-all-references":         {false, ""},
	"94-inner-marker-escaped":                        {false, ""},
	"95-inner-ordered-marker-escaped":                {false, ""},
	"96-inner-ordered-marker-as-reference":           {false, ""},
	"97-star-item-inner-marker-as-reference":         {false, ""},
	"98-quoted-inner-marker-as-reference":            {false, ""},
	"99-nested-item-inner-marker-as-reference":       {false, ""},
	"100-marker-line-then-box-line":                  {false, ""},
	"101-ordered-marker-line-then-box-line":          {false, ""},
	"102-marker-line-then-box-with-space-reference":  {false, ""},
	"103-quoted-marker-line-then-box-line":           {false, ""},
	"104-marker-line-then-box-line-crlf":             {false, ""},
	"105-star-marker-line-then-box-line":             {false, ""},
	"106-parenthesis-marker-line-then-box-line":      {false, ""},
	"107-marker-and-tab-then-box-line":               {false, ""},
	"108-inner-marker-glued-to-box":                  {false, ""},
	"109-two-marker-lines-then-box-line":             {false, ""},
	"110-marker-line-then-escaped-box":               {false, ""},
	"111-marker-line-then-inner-marker-as-reference": {false, ""},
	"112-two-inner-markers-as-references":            {false, "the renderer shows text after one marker: Judge swallows every marker before the bracket"},
	"113-marker-line-then-unindented-box-line":       {false, "the renderer shows a paragraph outside the item, Judge reads the next line of a marker line whatever its indent"},
	"114-text-line-then-box-line":                    {true, "the renderer shows text: only the first line of the item is matched"},
	"115-marker-line-blank-line-box-line":            {true, "the renderer shows a paragraph outside the item: a blank line ends the marker line"},
	"116-reference-marker-line-then-box-line":        {false, "the renderer shows text, Judge reads a marker written as a reference as a marker line"},
	"117-escaped-backslash-before-bracket":           {true, "the renderer shows text: an escaped backslash does not escape the bracket"},
	"118-reference-for-backslash-before-bracket":     {false, "the renderer shows text, Judge removes the escape that a reference for a backslash makes"},
}

func TestJudgeIsAtLeastAsStrictAsTheRenderer(t *testing.T) {
	all, err := filepath.Glob(filepath.Join("testdata", "oracle", "*.md"))
	if err != nil || len(all) == 0 {
		t.Fatalf("no oracle descriptions: %v", err)
	}
	// The generated descriptions have a test of their own (spellings_test.go).
	var files []string
	for _, file := range all { // subtests: a filter of the list, the cases are run below
		if !strings.HasPrefix(filepath.Base(file), generatedPrefix) {
			files = append(files, file)
		}
	}
	if len(files) != len(oracleCases) {
		t.Errorf("%d descriptions in testdata/oracle, %d expectations", len(files), len(oracleCases))
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		t.Run(name, func(t *testing.T) {
			want, ok := oracleCases[name]
			if !ok {
				t.Fatal("no expectation for this description")
			}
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
			if got.Pass != want.pass {
				t.Errorf("pass = %v, want %v (%s): %q", got.Pass, want.pass, want.note, got.Lines)
			}
			if unchecked > 0 && got.Pass {
				t.Errorf("green, but the renderer shows %d unchecked box(es)", unchecked)
			}
			if got.Unticked < unchecked {
				t.Errorf("reports %d unticked, the renderer shows %d", got.Unticked, unchecked)
			}
		})
	}
}

func TestTheRecordedHTMLIsReadRight(t *testing.T) {
	tests := []struct {
		name      string
		html      string
		found     bool
		unchecked int
	}{
		{"two unchecked and one checked", `<h2>Merge readiness</h2><li><input type="checkbox" id="" disabled="" class="x"> a</li>
<li><input type="checkbox" id="" disabled="" checked="" class="x"> b</li><li><input type="checkbox" disabled=""> c</li>`, true, 2},
		{"a checked attribute at the end", `<h2>merge  readiness</h2><input type="checkbox" checked>`, true, 0},
		{"a heading with markup in it", `<h2><a id="x"></a>Merge readiness</h2><input type="checkbox">`, true, 1},
		{"another heading of level 2 ends the section", `<h2>Merge readiness</h2><input type="checkbox"><h2>Notes</h2><input type="checkbox">`, true, 1},
		{"a heading of level 3 does not", `<h2>Merge readiness</h2><input type="checkbox"><h3>Pending</h3><input type="checkbox">`, true, 2},
		{"boxes before the heading", `<input type="checkbox"><h2>Merge readiness</h2>`, true, 0},
		{"another section", `<h2>Notes</h2><input type="checkbox">`, false, 0},
		{"no heading", `<p>text</p>`, false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if found, unchecked := rendered(tt.html); found != tt.found || unchecked != tt.unchecked {
				t.Errorf("rendered = %v, %d; want %v, %d", found, unchecked, tt.found, tt.unchecked)
			}
		})
	}
}
