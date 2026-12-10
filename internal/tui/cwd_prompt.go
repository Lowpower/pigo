package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/session"
)

type missingCwdPrompt struct {
	path   string
	issue  session.CwdIssue
	cursor int // 0 continue, 1 cancel
}

func (m Model) adoptOpenedSession(opened *session.Manager) (tea.Model, tea.Cmd) {
	if opened == nil {
		return m, nil
	}
	if opened.Persisting() {
		if issue, missing := session.MissingCwd(opened.Header().Cwd, opened.File(), m.sessionCwd()); missing {
			m.missingCwd = missingCwdPrompt{path: opened.File(), issue: issue}
			m.overlay = overlayMissingCwd
			return m, nil
		}
	}
	return m.finishAdopt(opened, "")
}

func (m Model) finishAdopt(opened *session.Manager, cwdOverride string) (tea.Model, tea.Cmd) {
	m.overlay = overlayNone
	m.missingCwd = missingCwdPrompt{}
	if m.engine != nil {
		ok, err := m.engine.ActivateSession(opened, cwdOverride)
		if err != nil {
			m = m.dropStartup()
			m.appendMeta("resume error: " + err.Error())
			return m, nil
		}
		if !ok {
			m = m.dropStartup()
			m.appendMeta("resume cancelled")
			return m, nil
		}
	}
	m.reloadFromSession()
	m.refreshGit()
	m.appendMeta(resumedSessionNote(opened))
	return m.releaseStartup()
}

func (m Model) handleMissingCwdKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "up", "down":
		if m.missingCwd.cursor == 0 {
			m.missingCwd.cursor = 1
		} else {
			m.missingCwd.cursor = 0
		}
		return m, nil
	case "esc", "escape", "ctrl+c":
		m.overlay = overlayNone
		m = m.dropStartup()
		return m, nil
	case "enter":
		if m.missingCwd.cursor != 0 {
			m.overlay = overlayNone
			m = m.dropStartup()
			return m, nil
		}
		opened, err := session.Open(m.missingCwd.path)
		if err != nil {
			m.overlay = overlayNone
			m = m.dropStartup()
			m.appendMeta("resume error: " + err.Error())
			return m, nil
		}
		return m.finishAdopt(opened, m.sessionCwd())
	default:
		return m, nil
	}
}

func (m Model) missingCwdView() string {
	var b strings.Builder
	b.WriteString(m.titleStyle.Render("  Session directory missing"))
	b.WriteString("\n")
	b.WriteString(session.FormatMissingCwdPrompt(m.missingCwd.issue))
	b.WriteString("\n\n")
	continueMark := "  "
	cancelMark := "  "
	if m.missingCwd.cursor == 0 {
		continueMark = "› "
	} else {
		cancelMark = "› "
	}
	b.WriteString(continueMark + "Continue\n")
	b.WriteString(cancelMark + "Cancel\n")
	b.WriteString(m.metaStyle.Render("↑↓ select  enter confirm  esc cancel"))
	b.WriteString("\n")
	return b.String()
}
