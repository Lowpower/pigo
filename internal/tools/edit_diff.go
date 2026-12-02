package tools

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/sergi/go-diff/diffmatchpatch"
	"golang.org/x/text/unicode/norm"
)

// editDetails is the pi v1.3.0 edit tool result details object.
type editDetails struct {
	Diff             string `json:"diff"`
	Patch            string `json:"patch"`
	FirstChangedLine *int   `json:"firstChangedLine,omitempty"`
}

func detectLineEnding(content string) string {
	crlf := strings.Index(content, "\r\n")
	lf := strings.Index(content, "\n")
	if lf == -1 || crlf == -1 || lf < crlf {
		return "\n"
	}
	return "\r\n"
}

func normalizeToLF(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return strings.ReplaceAll(text, "\r", "\n")
}

func restoreLineEndings(text, ending string) string {
	if ending == "\r\n" {
		return strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text
}

func isJSTrimSpace(r rune) bool {
	return r == '\uFEFF' || unicode.IsSpace(r)
}

// fuzzyReplacer matches pi normalizeForFuzzyMatch. The sets are disjoint, so
// replacement order does not change the result.
var fuzzyReplacer = strings.NewReplacer(
	"\u2018", "'",
	"\u2019", "'",
	"\u201A", "'",
	"\u201B", "'",
	"\u201C", `"`,
	"\u201D", `"`,
	"\u201E", `"`,
	"\u201F", `"`,
	"\u2010", "-",
	"\u2011", "-",
	"\u2012", "-",
	"\u2013", "-",
	"\u2014", "-",
	"\u2015", "-",
	"\u2212", "-",
	"\u00A0", " ",
	"\u2002", " ",
	"\u2003", " ",
	"\u2004", " ",
	"\u2005", " ",
	"\u2006", " ",
	"\u2007", " ",
	"\u2008", " ",
	"\u2009", " ",
	"\u200A", " ",
	"\u202F", " ",
	"\u205F", " ",
	"\u3000", " ",
)

func normalizeForFuzzyMatch(text string) string {
	text = norm.NFKC.String(text)
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRightFunc(line, isJSTrimSpace)
	}
	return fuzzyReplacer.Replace(strings.Join(lines, "\n"))
}

type fuzzyMatch struct {
	found       bool
	index       int
	matchLength int
	usedFuzzy   bool
}

func fuzzyFindText(content, oldText string) fuzzyMatch {
	if idx := strings.Index(content, oldText); idx >= 0 {
		return fuzzyMatch{found: true, index: idx, matchLength: len(oldText)}
	}
	fuzzyContent := normalizeForFuzzyMatch(content)
	fuzzyOld := normalizeForFuzzyMatch(oldText)
	idx := strings.Index(fuzzyContent, fuzzyOld)
	if idx < 0 {
		return fuzzyMatch{}
	}
	return fuzzyMatch{found: true, index: idx, matchLength: len(fuzzyOld), usedFuzzy: true}
}

func countOccurrences(content, oldText string) int {
	fuzzyContent := normalizeForFuzzyMatch(content)
	fuzzyOld := normalizeForFuzzyMatch(oldText)
	if fuzzyOld == "" {
		// JavaScript "".split("") yields one entry per UTF-16 code unit.
		// An empty string splits to an empty array, so the count is -1.
		n := len(utf16.Encode([]rune(fuzzyContent)))
		return n - 1
	}
	return strings.Count(fuzzyContent, fuzzyOld)
}

func notFoundMessage(path string, editIndex, total int) string {
	if total == 1 {
		return fmt.Sprintf("Could not find the exact text in %s. The old text must match exactly including all whitespace and newlines.", path)
	}
	return fmt.Sprintf("Could not find edits[%d] in %s. The oldText must match exactly including all whitespace and newlines.", editIndex, path)
}

func duplicateMessage(path string, editIndex, total, occurrences int) string {
	if total == 1 {
		return fmt.Sprintf("Found %d occurrences of the text in %s. The text must be unique. Please provide more context to make it unique.", occurrences, path)
	}
	return fmt.Sprintf("Found %d occurrences of edits[%d] in %s. Each oldText must be unique. Please provide more context to make it unique.", occurrences, editIndex, path)
}

func emptyOldTextMessage(path string, editIndex, total int) string {
	if total == 1 {
		return fmt.Sprintf("oldText must not be empty in %s.", path)
	}
	return fmt.Sprintf("edits[%d].oldText must not be empty in %s.", editIndex, path)
}

func noChangeMessage(path string, total int) string {
	if total == 1 {
		return fmt.Sprintf("No changes made to %s. The replacement produced identical content. This might indicate an issue with special characters or the text not existing as expected.", path)
	}
	return fmt.Sprintf("No changes made to %s. The replacements produced identical content.", path)
}

func overlapMessage(path string, prevIndex, curIndex int) string {
	return fmt.Sprintf("edits[%d] and edits[%d] overlap in %s. Merge them into one edit or target disjoint regions.", prevIndex, curIndex, path)
}

type textReplacement struct {
	matchIndex  int
	matchLength int
	newText     string
}

type matchedEdit struct {
	editIndex int
	textReplacement
}

func splitLinesWithEndings(content string) []string {
	if content == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' {
			lines = append(lines, content[start:i+1])
			start = i + 1
		}
	}
	if start < len(content) {
		lines = append(lines, content[start:])
	}
	return lines
}

type lineSpan struct {
	start, end int
}

func getLineSpans(content string) []lineSpan {
	lines := splitLinesWithEndings(content)
	spans := make([]lineSpan, len(lines))
	offset := 0
	for i, line := range lines {
		spans[i] = lineSpan{start: offset, end: offset + len(line)}
		offset = spans[i].end
	}
	return spans
}

func getReplacementLineRange(lines []lineSpan, r textReplacement) (startLine, endLine int, errMsg string) {
	replacementStart := r.matchIndex
	replacementEnd := r.matchIndex + r.matchLength
	startLine = -1
	for i, line := range lines {
		if replacementStart >= line.start && replacementStart < line.end {
			startLine = i
			break
		}
	}
	if startLine < 0 {
		return 0, 0, "Replacement range is outside the base content."
	}
	endLine = startLine
	for endLine < len(lines) && lines[endLine].end < replacementEnd {
		endLine++
	}
	if endLine >= len(lines) {
		return 0, 0, "Replacement range is outside the base content."
	}
	return startLine, endLine + 1, ""
}

func applyReplacements(content string, reps []textReplacement, offset int) string {
	sorted := append([]textReplacement(nil), reps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].matchIndex < sorted[j].matchIndex })
	var b strings.Builder
	prev := 0
	for _, r := range sorted {
		start := r.matchIndex - offset
		b.WriteString(content[prev:start])
		b.WriteString(r.newText)
		prev = start + r.matchLength
	}
	b.WriteString(content[prev:])
	return b.String()
}

type lineGroup struct {
	startLine int
	endLine   int
	reps      []textReplacement
}

func applyReplacementsPreservingUnchangedLines(original, base string, reps []textReplacement) (string, string) {
	originalLines := splitLinesWithEndings(original)
	baseLines := getLineSpans(base)
	if len(originalLines) != len(baseLines) {
		return "", "Cannot preserve unchanged lines because the base content has a different line count."
	}
	sorted := append([]textReplacement(nil), reps...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].matchIndex < sorted[j].matchIndex })
	var groups []lineGroup
	for _, r := range sorted {
		start, end, errMsg := getReplacementLineRange(baseLines, r)
		if errMsg != "" {
			return "", errMsg
		}
		if n := len(groups); n > 0 && start < groups[n-1].endLine {
			if end > groups[n-1].endLine {
				groups[n-1].endLine = end
			}
			groups[n-1].reps = append(groups[n-1].reps, r)
			continue
		}
		groups = append(groups, lineGroup{startLine: start, endLine: end, reps: []textReplacement{r}})
	}
	var b strings.Builder
	lineIdx := 0
	for _, g := range groups {
		for _, line := range originalLines[lineIdx:g.startLine] {
			b.WriteString(line)
		}
		groupStart := baseLines[g.startLine].start
		groupEnd := baseLines[g.endLine-1].end
		b.WriteString(applyReplacements(base[groupStart:groupEnd], g.reps, groupStart))
		lineIdx = g.endLine
	}
	for _, line := range originalLines[lineIdx:] {
		b.WriteString(line)
	}
	return b.String(), ""
}

type normalizedEdit struct {
	oldText string
	newText string
}

func applyEditsToNormalizedContent(normalized string, edits []editReplace, path string) (base, updated, errMsg string) {
	normalizedEdits := make([]normalizedEdit, len(edits))
	for i, e := range edits {
		normalizedEdits[i] = normalizedEdit{
			oldText: normalizeToLF(e.OldText),
			newText: normalizeToLF(e.NewText),
		}
	}
	for i, e := range normalizedEdits {
		if e.oldText == "" {
			return "", "", emptyOldTextMessage(path, i, len(normalizedEdits))
		}
	}
	initial := make([]fuzzyMatch, len(normalizedEdits))
	usedFuzzy := false
	for i, e := range normalizedEdits {
		initial[i] = fuzzyFindText(normalized, e.oldText)
		if initial[i].usedFuzzy {
			usedFuzzy = true
		}
	}
	replacementBase := normalized
	if usedFuzzy {
		replacementBase = normalizeForFuzzyMatch(normalized)
	}
	matched := make([]matchedEdit, 0, len(normalizedEdits))
	for i, e := range normalizedEdits {
		match := fuzzyFindText(replacementBase, e.oldText)
		if !match.found {
			return "", "", notFoundMessage(path, i, len(normalizedEdits))
		}
		occurrences := countOccurrences(replacementBase, e.oldText)
		if occurrences > 1 {
			return "", "", duplicateMessage(path, i, len(normalizedEdits), occurrences)
		}
		matched = append(matched, matchedEdit{
			editIndex: i,
			textReplacement: textReplacement{
				matchIndex:  match.index,
				matchLength: match.matchLength,
				newText:     e.newText,
			},
		})
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].matchIndex < matched[j].matchIndex })
	for i := 1; i < len(matched); i++ {
		prev := matched[i-1]
		cur := matched[i]
		if prev.matchIndex+prev.matchLength > cur.matchIndex {
			return "", "", overlapMessage(path, prev.editIndex, cur.editIndex)
		}
	}
	reps := make([]textReplacement, len(matched))
	for i, m := range matched {
		reps[i] = m.textReplacement
	}
	if usedFuzzy {
		var msg string
		updated, msg = applyReplacementsPreservingUnchangedLines(normalized, replacementBase, reps)
		if msg != "" {
			return "", "", msg
		}
	} else {
		updated = applyReplacements(replacementBase, reps, 0)
	}
	if normalized == updated {
		return "", "", noChangeMessage(path, len(normalizedEdits))
	}
	return normalized, updated, ""
}

type diffPart struct {
	added   bool
	removed bool
	value   string
}

func diffLines(oldContent, newContent string) []diffPart {
	dmp := diffmatchpatch.New()
	dmp.DiffTimeout = 0
	r1, r2, lineArray := dmp.DiffLinesToRunes(oldContent, newContent)
	diffs := dmp.DiffMainRunes(r1, r2, false)
	hydrated := dmp.DiffCharsToLines(diffs, lineArray)
	parts := make([]diffPart, 0, len(hydrated))
	for _, d := range hydrated {
		if d.Text == "" {
			continue
		}
		p := diffPart{value: d.Text}
		switch d.Type {
		case diffmatchpatch.DiffInsert:
			p.added = true
		case diffmatchpatch.DiffDelete:
			p.removed = true
		}
		parts = append(parts, p)
	}
	return parts
}

func padLineNum(n, width int) string {
	s := strconv.Itoa(n)
	if len(s) >= width {
		return s
	}
	return strings.Repeat(" ", width-len(s)) + s
}

func splitDiffLines(value string) []string {
	raw := strings.Split(value, "\n")
	if len(raw) > 0 && raw[len(raw)-1] == "" {
		raw = raw[:len(raw)-1]
	}
	return raw
}

func generateDiffString(oldContent, newContent string, contextLines int) (string, *int) {
	parts := diffLines(oldContent, newContent)
	oldN := len(strings.Split(oldContent, "\n"))
	newN := len(strings.Split(newContent, "\n"))
	maxLine := oldN
	if newN > maxLine {
		maxLine = newN
	}
	if maxLine < 1 {
		maxLine = 1
	}
	width := len(strconv.Itoa(maxLine))
	var output []string
	oldLine, newLine := 1, 1
	lastChange := false
	var first *int
	for i, part := range parts {
		raw := splitDiffLines(part.value)
		if part.added || part.removed {
			if first == nil {
				n := newLine
				first = &n
			}
			for _, line := range raw {
				if part.added {
					output = append(output, "+"+padLineNum(newLine, width)+" "+line)
					newLine++
				} else {
					output = append(output, "-"+padLineNum(oldLine, width)+" "+line)
					oldLine++
				}
			}
			lastChange = true
			continue
		}
		nextChange := i < len(parts)-1 && (parts[i+1].added || parts[i+1].removed)
		output, oldLine, newLine = appendContext(output, raw, oldLine, newLine, width, contextLines, lastChange, nextChange)
		lastChange = false
	}
	return strings.Join(output, "\n"), first
}

func appendContext(output, raw []string, oldLine, newLine, width, contextLines int, leading, trailing bool) ([]string, int, int) {
	write := func(line string) {
		output = append(output, " "+padLineNum(oldLine, width)+" "+line)
		oldLine++
		newLine++
	}
	ellipsis := func(skipped int) {
		output = append(output, " "+strings.Repeat(" ", width)+" ...")
		oldLine += skipped
		newLine += skipped
	}
	switch {
	case leading && trailing:
		if len(raw) <= contextLines*2 {
			for _, line := range raw {
				write(line)
			}
			return output, oldLine, newLine
		}
		for _, line := range raw[:contextLines] {
			write(line)
		}
		ellipsis(len(raw) - contextLines*2)
		for _, line := range raw[len(raw)-contextLines:] {
			write(line)
		}
	case leading:
		shown := raw
		if len(shown) > contextLines {
			shown = shown[:contextLines]
		}
		for _, line := range shown {
			write(line)
		}
		if skipped := len(raw) - len(shown); skipped > 0 {
			ellipsis(skipped)
		}
	case trailing:
		skipped := len(raw) - contextLines
		if skipped < 0 {
			skipped = 0
		}
		if skipped > 0 {
			ellipsis(skipped)
		}
		for _, line := range raw[skipped:] {
			write(line)
		}
	default:
		oldLine += len(raw)
		newLine += len(raw)
	}
	return output, oldLine, newLine
}

type unifiedLine struct {
	tag  byte
	text string
}

func unifiedBody(parts []diffPart) []unifiedLine {
	var out []unifiedLine
	for _, p := range parts {
		tag := byte(' ')
		switch {
		case p.added:
			tag = '+'
		case p.removed:
			tag = '-'
		}
		for _, line := range splitLinesWithEndings(p.value) {
			out = append(out, unifiedLine{tag: tag, text: line})
		}
	}
	return out
}

type hunkSpan struct{ start, end int }

func changeSpans(lines []unifiedLine, context int) []hunkSpan {
	var spans []hunkSpan
	for i := 0; i < len(lines); {
		if lines[i].tag == ' ' {
			i++
			continue
		}
		start := i
		for i < len(lines) && lines[i].tag != ' ' {
			i++
		}
		s := start - context
		if s < 0 {
			s = 0
		}
		e := i + context
		if e > len(lines) {
			e = len(lines)
		}
		if n := len(spans); n > 0 && s <= spans[n-1].end {
			spans[n-1].end = e
			continue
		}
		spans = append(spans, hunkSpan{start: s, end: e})
	}
	return spans
}

func formatHunkRange(start, count int) string {
	if count == 0 {
		if start <= 1 {
			return "0,0"
		}
		return fmt.Sprintf("%d,0", start-1)
	}
	return fmt.Sprintf("%d,%d", start, count)
}

func generateUnifiedPatch(path, oldContent, newContent string, contextLines int) string {
	lines := unifiedBody(diffLines(oldContent, newContent))
	spans := changeSpans(lines, contextLines)
	if len(spans) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", path, path)
	for _, sp := range spans {
		oldStart, newStart := 1, 1
		for _, ln := range lines[:sp.start] {
			if ln.tag != '+' {
				oldStart++
			}
			if ln.tag != '-' {
				newStart++
			}
		}
		oldCount, newCount := 0, 0
		for _, ln := range lines[sp.start:sp.end] {
			if ln.tag != '+' {
				oldCount++
			}
			if ln.tag != '-' {
				newCount++
			}
		}
		fmt.Fprintf(&b, "@@ -%s +%s @@\n", formatHunkRange(oldStart, oldCount), formatHunkRange(newStart, newCount))
		for _, ln := range lines[sp.start:sp.end] {
			fmt.Fprintf(&b, "%c%s\n", ln.tag, strings.TrimSuffix(ln.text, "\n"))
			if !strings.HasSuffix(ln.text, "\n") {
				b.WriteString("\\ No newline at end of file\n")
			}
		}
	}
	return b.String()
}
