package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/ai"
)

// formatDebugLog matches pi v1.3.0 handleDebugCommand: a timestamp, the
// terminal size, every rendered line with its visible width, then agent
// messages as JSONL. The file ends with a blank line.
func formatDebugLog(when time.Time, width, height int, lines []string, messages []ai.Message) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Debug output at %s\n", when.UTC().Format("2006-01-02T15:04:05.000Z"))
	fmt.Fprintf(&b, "Terminal: %dx%d\n", width, height)
	fmt.Fprintf(&b, "Total lines: %d\n", len(lines))
	b.WriteString("\n=== All rendered lines with visible widths ===\n")
	for i, line := range lines {
		fmt.Fprintf(&b, "[%d] (w=%d) %s\n", i, visibleWidth(line), jsonText(line, false))
	}
	b.WriteString("\n=== Agent messages (JSONL) ===\n")
	for _, msg := range messages {
		b.WriteString(jsonText(msg, false))
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return b.String()
}

func (m Model) debugRenderLines() []string {
	return splitDebugLines(m.debugScreen())
}

func splitDebugLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return []string{""}
	}
	return strings.Split(s, "\n")
}

// debugScreen is the current surface wrapped to the terminal width, before
// the viewport clip and without progress OSC, program status, or the
// hardware cursor.
func (m Model) debugScreen() string {
	if m.quitting {
		return "bye\n"
	}
	if m.sessionPickerActive() {
		return m.debugPane(m.sessions.view())
	}
	if m.settingsActive() {
		return m.debugPane(m.settings.view())
	}
	if m.llamaActive() {
		return m.debugPane(m.llama.view())
	}
	if m.mcpActive() {
		return m.debugPane(m.mcpView())
	}
	if m.scopedModelsActive() {
		return m.debugPane(m.scoped.view())
	}
	if m.modelPickerActive() {
		return m.debugPane(m.models.view())
	}
	if m.thinkingPickerActive() {
		return m.debugPane(m.thinkingPick.view())
	}
	if m.loginActive() {
		return m.debugPane(m.loginView())
	}
	if m.extUI.active {
		return m.extUIView()
	}
	if s := m.visibleOverlay(); s != nil {
		return m.debugPane(m.extCustomView(s))
	}
	if m.overlay == overlayTree || m.overlay == overlayTreeLabel || m.overlay == overlayTreeSummary || m.overlay == overlayTreeCustom {
		return m.debugPane(m.treeView())
	}
	if m.overlay == overlayFork {
		return m.debugPane(m.forkView())
	}
	if m.overlay == overlayTrust {
		return m.debugPane(m.trustPick.view())
	}
	if m.overlay == overlayMissingCwd {
		return m.debugPane(m.missingCwdView())
	}

	raw, titles := m.rawChatBody()
	body, _ := wrapWithTitleHits(raw, titles, m.transcriptWidth())
	dock := m.viewDock()
	if m.altScreen && m.height > 0 {
		return debugFullscreen(body, dock, m.cfg.OutputPadN())
	}
	return m.debugPane(body + dock)
}

func (m Model) debugPane(s string) string {
	if n := m.cfg.OutputPadN(); n > 0 {
		s = padLines(s, n)
	}
	return s
}

func debugFullscreen(body, dock string, pad int) string {
	if pad > 0 {
		body = padLines(body, pad)
		dock = padLines(dock, pad)
	}
	dock = strings.TrimRight(dock, "\n")
	return joinBodyDock(body, dock)
}

func (m Model) writeDebugLog(now time.Time) (string, error) {
	dir := configDir(m)
	path := filepath.Join(dir, "pigo-debug.log")
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	body := formatDebugLog(now, m.width, m.height, m.debugRenderLines(), m.history)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return path, err
	}
	return path, os.WriteFile(path, []byte(body), 0o644)
}

func (m Model) finishDebugLog() (tea.Model, tea.Cmd) {
	path, err := m.writeDebugLog(time.Now())
	if err != nil {
		m.appendMeta("debug log: " + err.Error())
		return m, nil
	}
	m.appendMeta("✓ Debug log written\n" + path)
	return m, nil
}
