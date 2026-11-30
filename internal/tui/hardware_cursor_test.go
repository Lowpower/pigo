package tui

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestHardwareCursorWhenLastOverlayCloses(t *testing.T) {
	cmd := hardwareCursorCmd(false, true, false)
	if got := cursorCmdKind(cmd); got != "show" {
		t.Fatalf("cursor = %s, want show", got)
	}
}

func TestHardwareCursorCloseAfterQuit(t *testing.T) {
	cmd := hardwareCursorCmd(false, true, true)
	if cmd != nil {
		t.Fatalf("cursor = %s, want none", cursorCmdKind(cmd))
	}
}

func TestHardwareCursorDefaultStaysHidden(t *testing.T) {
	cmd := hardwareCursorCmd(false, false, false)
	if got := cursorCmdKind(cmd); got != "hide" {
		t.Fatalf("cursor = %s, want hide", got)
	}
}

func TestUpdateRestoresCursorWhenLastOverlayCloses(t *testing.T) {
	cfg := testCfg()
	on := true
	cfg.ShowHardwareCursor = &on
	m := New(cfg)
	m.extCustomOverlays = []*extCustomState{{overlay: true}}

	next, cmd := m.Update(extCustomOpMsg{op: "custom.close"})
	got := next.(Model)
	if got.overlayVisible() {
		t.Fatal("overlay still visible")
	}
	if kind := cursorCmdKind(cmd); kind != "show" {
		t.Fatalf("cursor = %s, want show", kind)
	}
}

func TestUpdateLeavesCursorAloneWithoutOverlayChange(t *testing.T) {
	m := New(testCfg())
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if kind := cursorCmdKind(cmd); kind == "show" || kind == "hide" {
		t.Fatalf("cursor = %s, want no cursor command", kind)
	}
}

func TestUpdateDoesNotHideCursorWhenOverlayClosesAfterQuit(t *testing.T) {
	cfg := testCfg()
	on := true
	cfg.ShowHardwareCursor = &on
	m := New(cfg)
	m.quitting = true
	m.extCustomOverlays = []*extCustomState{{overlay: true}}

	_, cmd := m.Update(extCustomOpMsg{op: "custom.close"})
	if kind := cursorCmdKind(cmd); kind != "none" {
		t.Fatalf("cursor = %s, want none", kind)
	}
}

func cursorCmdKind(cmd tea.Cmd) string {
	if cmd == nil {
		return "none"
	}
	return cursorMsgKind(cmd())
}

func cursorMsgKind(msg tea.Msg) string {
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			if kind := cursorCmdKind(c); kind == "show" || kind == "hide" {
				return kind
			}
		}
		return "none"
	}
	name := fmt.Sprintf("%T", msg)
	switch {
	case strings.HasSuffix(name, "showCursorMsg"):
		return "show"
	case strings.HasSuffix(name, "hideCursorMsg"):
		return "hide"
	default:
		return "other"
	}
}

func TestEditorSoftCursorHiddenWithHardwareCursor(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })

	const reverse = "\x1b[7m"
	cases := []struct {
		name     string
		hardware bool
		wantSoft bool
	}{
		{"hardware cursor on", true, false},
		{"hardware cursor off", false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testCfg()
			cfg.ShowHardwareCursor = &tc.hardware
			m := New(cfg)
			m.editor.ta.SetValue("hello")
			m.editor.ta.Cursor.Blink = false

			got := strings.Contains(m.framedEditor(), reverse)
			if got != tc.wantSoft {
				t.Fatalf("reverse-video cursor present = %v, want %v", got, tc.wantSoft)
			}
		})
	}
}

func hardwareModel() Model {
	cfg := testCfg()
	on := true
	cfg.ShowHardwareCursor = &on
	m := New(cfg)
	m.height = 24
	return m
}

func cell(prefix, char, suffix string) string {
	return prefix + hardwareCursorSGR + char + hardwareCursorReset + suffix
}

func TestTakeHardwareCursorCell(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		up, col int
		plain   string
	}{
		{
			name:  "end of single line",
			in:    cell("hello", " ", ""),
			up:    0,
			col:   5,
			plain: "hello ",
		},
		{
			name:  "wrapped line",
			in:    cell("abcd\nef", " ", "\nfooter"),
			up:    1,
			col:   2,
			plain: "abcd\nef \nfooter",
		},
		{
			name:  "bash prompt",
			in:    cell("\x1b[37m$ \x1b[0m!", "l", "s\nfooter"),
			up:    1,
			col:   3,
			plain: "\x1b[37m$ \x1b[0m!ls\nfooter",
		},
		{
			name:  "left pad",
			in:    cell("  hi", " ", "\nbar"),
			up:    1,
			col:   4,
			plain: "  hi \nbar",
		},
		{
			name:  "wide rune",
			in:    cell("你", "a", "\nfoot"),
			up:    1,
			col:   2,
			plain: "你a\nfoot",
		},
		{
			name:  "top lines already clipped",
			in:    cell(strings.Repeat("x\n", 40)+"kept", " ", "\nfoot"),
			up:    1,
			col:   4,
			plain: strings.Repeat("x\n", 40) + "kept \nfoot",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, up, col, ok := takeHardwareCursorCell(tc.in)
			if !ok {
				t.Fatal("marker missing")
			}
			if up != tc.up || col != tc.col {
				t.Fatalf("pos = %d,%d want %d,%d", up, col, tc.up, tc.col)
			}
			if out != tc.plain {
				t.Fatalf("stripped = %q", out)
			}
			if strings.Contains(out, "38;2;1;2;3") || strings.Contains(out, "\x1b[7m") {
				t.Fatalf("soft cursor left in %q", out)
			}
		})
	}
}

func TestPlaceHardwareCursor(t *testing.T) {
	in := cell("hello", " ", "\nfoot")
	got := placeHardwareCursor(in, true)
	if strings.Contains(got, hardwareCursorSGR) {
		t.Fatal("marker SGR leaked")
	}
	if !strings.Contains(got, "\x1b_pigo:c;1;5\x07") {
		t.Fatalf("trailer = %q", got)
	}
	if !strings.HasPrefix(got, "hello ") {
		t.Fatalf("text = %q", got)
	}

	hidden := placeHardwareCursor("overlay", true)
	if !strings.Contains(hidden, "\x1b_pigo:c;-\x07") {
		t.Fatalf("hide trailer = %q", hidden)
	}

	off := placeHardwareCursor(in, false)
	if off != in {
		t.Fatalf("inactive view changed: %q", off)
	}
}

func TestViewHardwareCursorTrailer(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })

	cases := []struct {
		name  string
		value string
		width int
	}{
		{name: "single line", value: "hello", width: 40},
		{name: "bash prompt", value: "!ls", width: 40},
		{name: "wrapped", value: "abcdef", width: 4},
		{name: "wide rune", value: "你a", width: 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := hardwareModel()
			m.width = 80
			m.editor.SetWidth(tc.width)
			m.editor.SetValue(tc.value)

			framed := m.framedEditor()
			_, _, wantCol, ok := takeHardwareCursorCell(framed)
			if !ok {
				t.Fatal("editor did not mark the cursor cell")
			}
			view := m.View()
			if strings.Contains(view, hardwareCursorSGR) || strings.Contains(view, "\x1b[7m") {
				t.Fatal("soft cursor still in the view")
			}
			up, col, show := parseHardwareCursorTrailer(view)
			if !show {
				t.Fatalf("trailer = %q", view[max(0, len(view)-40):])
			}
			if col != wantCol {
				t.Fatalf("col = %d, want %d", col, wantCol)
			}
			if up < 1 {
				t.Fatalf("rows from bottom = %d, want the footer below the editor", up)
			}
		})
	}
}

func TestViewHardwareCursorScrollAndOverlay(t *testing.T) {
	lipgloss.SetColorProfile(termenv.ANSI)
	t.Cleanup(func() { lipgloss.SetColorProfile(termenv.Ascii) })

	m := hardwareModel()
	m.width = 40
	m.height = 10
	m.editor.SetWidth(20)
	var body strings.Builder
	for i := 0; i < 30; i++ {
		if i > 0 {
			body.WriteByte('\n')
		}
		fmt.Fprintf(&body, "line-%02d", i)
	}
	m.editor.SetValue(body.String())
	m.framedEditor()
	next, _ := m.editor.ta.Update(struct{}{})
	m.editor.ta = next
	framed := m.framedEditor()
	if _, _, _, ok := takeHardwareCursorCell(framed); !ok {
		t.Fatal("scrolled editor hid the cursor cell")
	}
	if _, _, show := parseHardwareCursorTrailer(m.View()); !show {
		t.Fatal("scrolled view missing position trailer")
	}

	pad := 2
	m.cfg.EditorPaddingX = &pad
	view := m.View()
	_, col, show := parseHardwareCursorTrailer(view)
	if !show || col < pad {
		t.Fatalf("padded col = %d show=%v", col, show)
	}

	m.overlay = overlayFork
	hidden := m.View()
	if _, _, show := parseHardwareCursorTrailer(hidden); show {
		t.Fatal("overlay kept a position trailer")
	}
	if !strings.Contains(hidden, hardwareCursorHideTrailer) {
		t.Fatal("overlay missing hide trailer")
	}

	m.overlay = overlayNone
	m.extCustomDock = &extCustomState{widgets: []extWidgetNode{{Kind: "text", Props: map[string]any{"text": "dock"}}}}
	docked := m.View()
	if strings.Contains(docked, hardwareCursorSGR) || !strings.Contains(docked, hardwareCursorHideTrailer) {
		t.Fatal("custom dock should hide the hardware cursor")
	}
}

func TestHardwareCursorWriter(t *testing.T) {
	pos := hardwareCursorTrailer(1, 5)
	var buf bytes.Buffer
	w := newHardwareCursorWriter(&buf)

	if _, err := w.Write([]byte("plain")); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "plain" {
		t.Fatalf("passthrough = %q", buf.String())
	}

	buf.Reset()
	frame := []byte("hello" + pos + "\r")
	if _, err := w.Write(frame); err != nil {
		t.Fatal(err)
	}
	got := buf.String()
	if strings.Contains(got, pos) {
		t.Fatal("trailer leaked")
	}
	if !strings.HasPrefix(got, "hello\r") || !strings.HasSuffix(got, "\x1b[A\x1b[5C") {
		t.Fatalf("frame = %q", got)
	}

	buf.Reset()
	if _, err := w.Write([]byte("next\r")); err != nil {
		t.Fatal(err)
	}
	got = buf.String()
	if !strings.HasPrefix(got, "\x1b[B\rnext\r") || !strings.HasSuffix(got, "\x1b[A\x1b[5C") {
		t.Fatalf("restore = %q", got)
	}

	buf.Reset()
	if _, err := w.Write([]byte("\x1b[?25l")); err != nil {
		t.Fatal(err)
	}
	got = buf.String()
	if got != "\x1b[B\r\x1b[?25l" {
		t.Fatalf("hide = %q", got)
	}

	buf.Reset()
	alt := []byte("top\nrow" + hardwareCursorTrailer(0, 4) + "\x1b[2;H")
	if _, err := w.Write(alt); err != nil {
		t.Fatal(err)
	}
	got = buf.String()
	if strings.Contains(got, "\x1b_pigo:") || !strings.HasSuffix(got, "\x1b[2;H\x1b[4C") {
		t.Fatalf("alt = %q", got)
	}

	buf.Reset()
	if _, err := w.Write([]byte("overlay" + hardwareCursorHideTrailer + "\r")); err != nil {
		t.Fatal(err)
	}
	got = buf.String()
	if strings.Contains(got, "\x1b_pigo:") || strings.Contains(got, "\x1b[A") || strings.Contains(got, "\x1b[4C") {
		t.Fatalf("hide trailer = %q", got)
	}
	if !strings.HasPrefix(got, "\r") || !strings.Contains(got, "overlay\r") {
		t.Fatalf("hide trailer = %q", got)
	}

	buf.Reset()
	if _, err := w.Write([]byte("later\r")); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "later\r" {
		t.Fatalf("after hide = %q", buf.String())
	}
}

func TestHardwareCursorWriterStopLeavesLastLine(t *testing.T) {
	var buf bytes.Buffer
	w := newHardwareCursorWriter(&buf)
	if _, err := w.Write([]byte("hello" + hardwareCursorTrailer(1, 5) + "\r")); err != nil {
		t.Fatal(err)
	}
	buf.Reset()
	if _, err := w.Write([]byte("\x1b[2K")); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "\x1b[B\r\x1b[2K" {
		t.Fatalf("erase = %q", buf.String())
	}
	buf.Reset()
	if _, err := w.Write([]byte("\r")); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "\r" {
		t.Fatalf("final CR = %q", buf.String())
	}
}
