package tools

import (
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// DefaultMaxLines and DefaultMaxBytes cap bash/powershell output (last N lines or bytes).
const (
	DefaultMaxLines = 2000
	DefaultMaxBytes = 50 * 1024
	// GrepMaxLineLength is the max rune length of a grep match line before truncation.
	GrepMaxLineLength = 500
)

// Truncation is the result of TruncateTail / TruncateHead.
type Truncation struct {
	Content               string
	Truncated             bool
	TruncatedBy           string // "lines", "bytes", or empty
	TotalLines            int
	TotalBytes            int
	OutputLines           int
	OutputBytes           int
	LastLinePartial       bool
	FirstLineExceedsLimit bool
	MaxLines              int
	MaxBytes              int
}

func splitLinesForCounting(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(content, "\n")
	if strings.HasSuffix(content, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func utf8ByteLen(s string) int { return len(s) }

// TruncateTail keeps the last maxLines/maxBytes (whichever limit hits first).
func TruncateTail(content string, maxLines, maxBytes int) Truncation {
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	totalBytes := utf8ByteLen(content)
	lines := splitLinesForCounting(content)
	totalLines := len(lines)
	if totalLines <= maxLines && totalBytes <= maxBytes {
		return Truncation{
			Content: content, Truncated: false,
			TotalLines: totalLines, TotalBytes: totalBytes,
			OutputLines: totalLines, OutputBytes: totalBytes,
			MaxLines: maxLines, MaxBytes: maxBytes,
		}
	}

	output := make([]string, 0, maxLines)
	outputBytes := 0
	truncatedBy := "lines"
	lastLinePartial := false

	for i := len(lines) - 1; i >= 0 && len(output) < maxLines; i-- {
		line := lines[i]
		lineBytes := utf8ByteLen(line)
		if len(output) > 0 {
			lineBytes++
		}
		if outputBytes+lineBytes > maxBytes {
			truncatedBy = "bytes"
			if len(output) == 0 {
				truncatedLine := truncateStringToBytesFromEnd(line, maxBytes)
				output = append([]string{truncatedLine}, output...)
				outputBytes = utf8ByteLen(truncatedLine)
				lastLinePartial = true
			}
			break
		}
		output = append([]string{line}, output...)
		outputBytes += lineBytes
	}
	if len(output) >= maxLines && outputBytes <= maxBytes {
		truncatedBy = "lines"
	}
	joined := strings.Join(output, "\n")
	return Truncation{
		Content: joined, Truncated: true, TruncatedBy: truncatedBy,
		TotalLines: totalLines, TotalBytes: totalBytes,
		OutputLines: len(output), OutputBytes: utf8ByteLen(joined),
		LastLinePartial: lastLinePartial, MaxLines: maxLines, MaxBytes: maxBytes,
	}
}

// TruncateHead keeps the first maxLines/maxBytes (complete lines only).
func TruncateHead(content string, maxLines, maxBytes int) Truncation {
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	totalBytes := utf8ByteLen(content)
	lines := splitLinesForCounting(content)
	totalLines := len(lines)
	if totalLines <= maxLines && totalBytes <= maxBytes {
		return Truncation{
			Content: content, Truncated: false,
			TotalLines: totalLines, TotalBytes: totalBytes,
			OutputLines: totalLines, OutputBytes: totalBytes,
			MaxLines: maxLines, MaxBytes: maxBytes,
		}
	}
	if totalLines > 0 && utf8ByteLen(lines[0]) > maxBytes {
		return Truncation{
			Truncated: true, TruncatedBy: "bytes",
			TotalLines: totalLines, TotalBytes: totalBytes,
			FirstLineExceedsLimit: true, MaxLines: maxLines, MaxBytes: maxBytes,
		}
	}
	capHint := maxLines
	if capHint > len(lines) {
		capHint = len(lines)
	}
	output := make([]string, 0, capHint)
	outputBytes := 0
	truncatedBy := "lines"
	for i := 0; i < len(lines) && i < maxLines; i++ {
		line := lines[i]
		lineBytes := utf8ByteLen(line)
		if i > 0 {
			lineBytes++
		}
		if outputBytes+lineBytes > maxBytes {
			truncatedBy = "bytes"
			break
		}
		output = append(output, line)
		outputBytes += lineBytes
	}
	if len(output) >= maxLines && outputBytes <= maxBytes {
		truncatedBy = "lines"
	}
	joined := strings.Join(output, "\n")
	return Truncation{
		Content: joined, Truncated: true, TruncatedBy: truncatedBy,
		TotalLines: totalLines, TotalBytes: totalBytes,
		OutputLines: len(output), OutputBytes: utf8ByteLen(joined),
		MaxLines: maxLines, MaxBytes: maxBytes,
	}
}

// TruncateLine shortens a grep match line and appends a marker.
// The bool reports whether the line was shortened.
func TruncateLine(line string, maxChars int) (string, bool) {
	if maxChars <= 0 {
		maxChars = GrepMaxLineLength
	}
	if len([]rune(line)) <= maxChars {
		return line, false
	}
	runes := []rune(line)
	return string(runes[:maxChars]) + "... [truncated]", true
}

// truncateHeadByBytes keeps the head of content up to DefaultMaxBytes.
// Row count is already capped by the caller, so there is no line limit.
// maxLines <= 0 falls back to DefaultMaxLines, so the cap is the line count plus one.
func truncateHeadByBytes(content string) Truncation {
	return TruncateHead(content, len(splitLinesForCounting(content))+1, DefaultMaxBytes)
}

// applyByteLimit truncates content with truncateHeadByBytes.
// A first line longer than the byte cap is left unchanged and adds no byte notice.
func applyByteLimit(content string, notices []string) (string, []string) {
	tr := truncateHeadByBytes(content)
	if tr.Truncated && !tr.FirstLineExceedsLimit {
		return tr.Content, append(notices, FormatSize(DefaultMaxBytes)+" limit reached")
	}
	return content, notices
}

// appendLimitNotices writes one pi-style footer. Notices are joined with ". ".
func appendLimitNotices(content string, notices []string) string {
	if len(notices) == 0 {
		return content
	}
	return content + "\n\n[" + strings.Join(notices, ". ") + "]"
}

func truncateStringToBytesFromEnd(s string, maxBytes int) string {
	b := []byte(s)
	if len(b) <= maxBytes {
		return s
	}
	start := len(b) - maxBytes
	for start < len(b) && b[start]&0xc0 == 0x80 {
		start++
	}
	return string(b[start:])
}

// FormatSize is a human-readable byte count (B/KB/MB).
func FormatSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(n)/(1024*1024))
	}
}

func lastLineBytes(s string) int {
	i := strings.LastIndexByte(s, '\n')
	if i < 0 {
		return utf8ByteLen(s)
	}
	return utf8ByteLen(s[i+1:])
}

func persistFullOutput(prefix, full string) (string, error) {
	if prefix == "" {
		prefix = "pigo-output"
	}
	f, err := os.CreateTemp("", prefix+"-*.log")
	if err != nil {
		return "", err
	}
	_, werr := f.WriteString(full)
	cerr := f.Close()
	if werr != nil {
		return "", werr
	}
	if cerr != nil {
		return "", cerr
	}
	return f.Name(), nil
}

// BoundOutput keeps the tail of full and writes a temp file when truncated.
func BoundOutput(full, tempPrefix string) (content, path string, truncated bool) {
	tr := TruncateTail(full, DefaultMaxLines, DefaultMaxBytes)
	if !tr.Truncated {
		return full, "", false
	}
	path, err := persistFullOutput(tempPrefix, full)
	if err != nil {
		return tr.Content, "", true
	}
	return tr.Content, path, true
}

func truncationFooter(tr Truncation, path string, orig string) string {
	if !tr.Truncated || path == "" {
		return ""
	}
	startLine := tr.TotalLines - tr.OutputLines + 1
	if startLine < 1 {
		startLine = 1
	}
	endLine := tr.TotalLines
	switch {
	case tr.LastLinePartial:
		return fmt.Sprintf("\n\n[Showing last %s of line %d (line is %s). Full output: %s]",
			FormatSize(tr.OutputBytes), endLine, FormatSize(lastLineBytes(orig)), path)
	case tr.TruncatedBy == "lines":
		return fmt.Sprintf("\n\n[Showing lines %d-%d of %d. Full output: %s]",
			startLine, endLine, tr.TotalLines, path)
	default:
		return fmt.Sprintf("\n\n[Showing lines %d-%d of %d (%s limit). Full output: %s]",
			startLine, endLine, tr.TotalLines, FormatSize(DefaultMaxBytes), path)
	}
}

// structuredOutputMaxBytes is the cap for programmatic shell output.
// Past this, the result keeps the first and last half and sets truncated.
const structuredOutputMaxBytes = 1024 * 1024

// structuredShellOutput is the programmatic view of a shell command.
// Output up to 1 MiB is returned whole. Longer output keeps 512 KiB from
// each end, with an omission marker between them. The marker is not part
// of the 1 MiB budget.
func structuredShellOutput(full string) (content string, truncated bool) {
	b := []byte(full)
	if len(b) <= structuredOutputMaxBytes {
		return full, false
	}
	headBytes := structuredOutputMaxBytes / 2
	tailBytes := structuredOutputMaxBytes - headBytes
	head := trimIncompleteUTF8Tail(b[:headBytes])
	tail := b[len(b)-tailBytes:]
	tailStart := 0
	for tailStart < len(tail) && tail[tailStart]&0xc0 == 0x80 {
		tailStart++
	}
	omitted := len(b) - headBytes - tailBytes
	content = string(head) + fmt.Sprintf("\n\n[... %d bytes omitted ...]\n\n", omitted) + string(tail[tailStart:])
	return content, true
}

// trimIncompleteUTF8Tail drops a trailing partial rune. A streaming decoder
// holds that sequence back instead of emitting it.
func trimIncompleteUTF8Tail(b []byte) []byte {
	n := len(b)
	for i := 1; i <= utf8.UTFMax && i <= n; i++ {
		if b[n-i]&0xc0 == 0x80 {
			continue
		}
		r, size := utf8.DecodeRune(b[n-i:])
		if r == utf8.RuneError && size == 1 {
			return b[:n-i]
		}
		return b
	}
	return b
}

// modelShellText is the model-facing shell output: truncated tail, footer,
// and the temp path when that tail was cut.
func modelShellText(full, tempPrefix string) (text, path string) {
	tr := TruncateTail(full, DefaultMaxLines, DefaultMaxBytes)
	if !tr.Truncated {
		return full, ""
	}
	path, err := persistFullOutput(tempPrefix, full)
	if err != nil {
		return tr.Content, ""
	}
	return tr.Content + truncationFooter(tr, path, full), path
}

// ToolBoundOutput is the LLM-facing tool result: truncated tail plus a footer.
func ToolBoundOutput(full, tempPrefix string) string {
	text, _ := modelShellText(full, tempPrefix)
	return text
}
