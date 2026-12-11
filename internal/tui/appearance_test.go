package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/theme"
)

func TestSchemeReportDoesNotReachEditor(t *testing.T) {
	m := New(testCfg())
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[?997;2n")})
	if m.editor.Value() != "" {
		t.Fatalf("editor %q", m.editor.Value())
	}
	if m.theme.Name != "default" {
		t.Fatalf("theme %s", m.theme.Name)
	}
}

func TestThemePairSwitchesOnSchemeTimeout(t *testing.T) {
	t.Setenv("COLORFGBG", "")
	m := New(testCfg())
	m.cfg.Theme = "light/dark"
	bg := theme.RGB{}
	m.termColors = theme.SystemInput{Background: &bg}
	m.termColorsOK = true
	m.schemeNotify = true
	m.loadTheme(m.cfg.Theme)
	if m.theme.Name != "dark" {
		t.Fatalf("start %s", m.theme.Name)
	}
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[?997;2n")})
	m = next.(Model)
	if m.theme.Name != "dark" {
		t.Fatalf("switched before the color query returned: %s", m.theme.Name)
	}
	if cmd == nil || !strings.Contains(m.termOSC, "\x1b]11;?") {
		t.Fatalf("query %q cmd %v", m.termOSC, cmd)
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor %q", m.editor.Value())
	}
	gen := m.appearanceWait
	m = send(m, appearanceTimeoutMsg{gen: gen})
	if m.theme.Name != "light" {
		t.Fatalf("after timeout %s", m.theme.Name)
	}
	if m.termColors.Background != nil {
		t.Fatal("stale background kept")
	}
	m = send(m, appearanceTimeoutMsg{gen: gen})
	if m.theme.Name != "light" {
		t.Fatalf("late timeout changed theme to %s", m.theme.Name)
	}
}

func TestThemePairColorReplyBeatsSchemeReport(t *testing.T) {
	t.Setenv("COLORFGBG", "")
	m := New(testCfg())
	m.cfg.Theme = "light/dark"
	m.termColors = theme.SystemInput{AppearanceHint: "dark"}
	m.termColorsOK = true
	m.schemeNotify = true
	m.loadTheme(m.cfg.Theme)
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("\x1b[?997;2n")})
	if m.theme.Name != "dark" {
		t.Fatalf("before reply %s", m.theme.Name)
	}
	gen := m.appearanceWait
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("]11;rgb:0000/0000/0000\\")})
	if m.theme.Name != "dark" {
		t.Fatalf("black background should stay dark, got %s", m.theme.Name)
	}
	m = send(m, appearanceTimeoutMsg{gen: gen})
	if m.theme.Name != "dark" {
		t.Fatalf("finished query ignored the background: %s", m.theme.Name)
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[?997;1n")})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("]11;rgb:ffff/ffff/ffff\\")})
	if m.theme.Name != "light" {
		t.Fatalf("white background should win over a dark report, got %s", m.theme.Name)
	}
}

func TestThemePairSchemeToggle(t *testing.T) {
	m := New(testCfg())
	m.cfg.Theme = "dark"
	_ = m.applySetting("theme", "light/dark")
	if !m.schemeNotify || m.appearanceWait == 0 {
		t.Fatalf("notify=%v wait=%d", m.schemeNotify, m.appearanceWait)
	}
	if !strings.Contains(m.termOSC, "\x1b[?2031h") || !strings.Contains(m.termOSC, "\x1b]10;?") {
		t.Fatalf("enable %q", m.termOSC)
	}
	_ = m.applySetting("theme", "dark")
	if m.schemeNotify || m.appearanceWait != 0 {
		t.Fatalf("notify=%v wait=%d", m.schemeNotify, m.appearanceWait)
	}
	if m.termOSC != terminalColorSchemeDisable {
		t.Fatalf("disable %q", m.termOSC)
	}
}

func TestSlashThemePairResolves(t *testing.T) {
	t.Setenv("COLORFGBG", "")
	m := New(testCfg())
	m.termColorsOK = true
	m.termColors = theme.SystemInput{AppearanceHint: "light"}
	m = submit(m, "/theme light/dark")
	if m.cfg.Theme != "light/dark" || m.theme.Name != "light" {
		t.Fatalf("cfg=%s theme=%s", m.cfg.Theme, m.theme.Name)
	}
	if !strings.Contains(m.termOSC, "\x1b[?2031h") {
		t.Fatalf("termOSC %q", m.termOSC)
	}
}

func TestOscColorsInKey(t *testing.T) {
	fg, bg := oscColorsIn("]10;rgb:0000/0000/0000\\]11;rgb:ffff/ffff/ffff\\")
	if fg == nil || bg == nil || fg.R != 0 || bg.R != 255 {
		t.Fatalf("fg=%v bg=%v", fg, bg)
	}
	if got, ok := schemeReportIn("[?997;2n"); !ok || got != "light" {
		t.Fatalf("report %q %v", got, ok)
	}
	if got, ok := schemeReportIn("\x1b[?997;1n"); !ok || got != "dark" {
		t.Fatalf("raw report %q %v", got, ok)
	}
}
