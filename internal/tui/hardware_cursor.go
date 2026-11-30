package tui

import (
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

const (
	// hardwareCursorSGR is the truecolor reverse style painted only on the
	// editor cursor cell. The final view measures that cell and strips it.
	hardwareCursorSGR   = "\x1b[7;38;2;1;2;3m"
	hardwareCursorReset = "\x1b[0m"

	hardwareCursorHideTrailer = "\x1b_pigo:c;-\x07"
	hardwareCursorTrailerMark = "\x1b_pigo:c;"
)

// hardwareCursorStyle always emits hardwareCursorSGR, independent of the
// process color profile. bubbles adds Reverse when Blink is false.
var hardwareCursorStyle = func() lipgloss.Style {
	r := lipgloss.NewRenderer(io.Discard)
	r.SetColorProfile(termenv.TrueColor)
	return r.NewStyle().Foreground(lipgloss.Color("#010203"))
}()

func hardwareCursorTrailer(up, col int) string {
	return fmt.Sprintf("%s%d;%d\x07", hardwareCursorTrailerMark, up, col)
}

// takeHardwareCursorCell finds the marked cursor cell. up is how many lines
// below that cell the frame ends, which is where bubbletea parks the cursor.
func takeHardwareCursorCell(s string) (out string, up, col int, ok bool) {
	i := strings.Index(s, hardwareCursorSGR)
	if i < 0 {
		return s, 0, 0, false
	}
	rest := s[i+len(hardwareCursorSGR):]
	reset := strings.Index(rest, hardwareCursorReset)
	if reset < 0 {
		return s, 0, 0, false
	}
	char := rest[:reset]
	suffix := rest[reset+len(hardwareCursorReset):]
	lineStart := strings.LastIndex(s[:i], "\n") + 1
	col = lipgloss.Width(s[lineStart:i])
	out = s[:i] + char + suffix
	up = strings.Count(out[i:], "\n")
	return out, up, col, true
}

// placeHardwareCursor strips the soft cursor and records where the terminal
// cursor should sit. Inactive views are left untouched. An active view with
// no editor cell (overlay, custom dock, quit) records a hide trailer.
func placeHardwareCursor(s string, active bool) string {
	if !active {
		return s
	}
	out, up, col, ok := takeHardwareCursorCell(s)
	if !ok {
		return appendHardwareCursorTrailer(s, hardwareCursorHideTrailer)
	}
	return appendHardwareCursorTrailer(out, hardwareCursorTrailer(up, col))
}

func appendHardwareCursorTrailer(s, trailer string) string {
	if strings.HasSuffix(s, "\n") {
		return s[:len(s)-1] + trailer + "\n"
	}
	return s + trailer
}

func parseHardwareCursorTrailer(s string) (up, col int, show bool) {
	body, ok := hardwareCursorTrailerBody(s)
	if !ok || body == "-" {
		return 0, 0, false
	}
	if _, err := fmt.Sscanf(body, "%d;%d", &up, &col); err != nil || up < 0 || col < 0 {
		return 0, 0, false
	}
	return up, col, true
}

func hardwareCursorTrailerBody(s string) (string, bool) {
	i := strings.LastIndex(s, hardwareCursorTrailerMark)
	if i < 0 {
		return "", false
	}
	rest := s[i+len(hardwareCursorTrailerMark):]
	end := strings.IndexByte(rest, '\x07')
	if end < 0 {
		return "", false
	}
	return rest[:end], true
}

// hardwareCursorWriter moves the terminal cursor after each frame. bubbletea
// parks it on the last line and the next frame moves relative to that line,
// so a move is undone before the next write.
type hardwareCursorWriter struct {
	out     io.Writer
	mu      sync.Mutex
	up, col int
	has     bool
	pending bool
}

func newHardwareCursorWriter(out io.Writer) *hardwareCursorWriter {
	return &hardwareCursorWriter{out: out}
}

func (w *hardwareCursorWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var buf []byte
	if w.pending {
		buf = append(buf, restoreHardwareCursor(w.up)...)
		w.pending = false
	}
	body := append([]byte(nil), p...)
	if up, col, hide, ok := stripHardwareCursorTrailer(&body); ok {
		if hide {
			w.has = false
		} else {
			w.has = true
			w.up = up
			w.col = col
		}
	}
	buf = append(buf, body...)
	if w.has && parksCursor(body) {
		buf = append(buf, moveHardwareCursor(w.up, w.col)...)
		w.pending = w.up > 0 || w.col > 0
	}
	if _, err := w.out.Write(buf); err != nil {
		return 0, err
	}
	return len(p), nil
}

func stripHardwareCursorTrailer(p *[]byte) (up, col int, hide, ok bool) {
	s := string(*p)
	i := strings.LastIndex(s, hardwareCursorTrailerMark)
	if i < 0 {
		return 0, 0, false, false
	}
	rest := s[i+len(hardwareCursorTrailerMark):]
	end := strings.IndexByte(rest, '\x07')
	if end < 0 {
		return 0, 0, false, false
	}
	body := rest[:end]
	if body != "-" {
		if _, err := fmt.Sscanf(body, "%d;%d", &up, &col); err != nil || up < 0 || col < 0 {
			return 0, 0, false, false
		}
	}
	out := make([]byte, 0, len(s[:i])+len(rest[end+1:]))
	out = append(out, s[:i]...)
	out = append(out, rest[end+1:]...)
	*p = out
	if body == "-" {
		return 0, 0, true, true
	}
	return up, col, false, true
}

func parksCursor(p []byte) bool {
	if len(p) == 0 {
		return false
	}
	// A lone CR is the renderer's final "back to column 1" on shutdown, not a frame.
	if p[len(p)-1] == '\r' && len(p) > 1 {
		return true
	}
	s := string(p)
	if strings.HasSuffix(s, "\x1b[H") && strings.Contains(s, "\n") {
		return true
	}
	i := strings.LastIndex(s, "\x1b[")
	if i < 0 || !strings.HasSuffix(s, ";H") {
		return false
	}
	digits := s[i+2 : len(s)-2]
	if digits == "" {
		return false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func moveHardwareCursor(up, col int) string {
	var b strings.Builder
	if up > 0 {
		b.WriteString(ansi.CursorUp(up))
	}
	if col > 0 {
		b.WriteString(ansi.CursorForward(col))
	}
	return b.String()
}

func restoreHardwareCursor(up int) string {
	if up > 0 {
		return ansi.CursorDown(up) + "\r"
	}
	return "\r"
}
