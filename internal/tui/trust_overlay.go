package tui

import (
	"fmt"
	"os"
	"path/filepath"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/trust"
)

func (m Model) openTrust() (tea.Model, tea.Cmd) {
	cwd, _ := m.trustPaths()
	parent := ""
	if abs, err := filepath.Abs(cwd); err == nil {
		if dir := filepath.Dir(abs); dir != abs {
			parent = dir
		}
	}
	m.trustPick = listPicker{
		title:      "Project trust\n" + m.trustDecisionLine() + "\n" + cwd,
		hint:       "enter save    esc cancel    restart pigo to load project resources",
		skipFilter: true,
		active:     true,
	}
	m.trustPick.setItems(trustPersistItems(runtime.TrustPromptRequest{Cwd: cwd, Parent: parent}))
	m.overlay = overlayTrust
	return m, nil
}

func trustPersistItems(req runtime.TrustPromptRequest) []pickerItem {
	items := []pickerItem{{ID: runtime.TrustActionTrust, Label: "Trust"}}
	if req.Parent != "" {
		label := fmt.Sprintf("Trust parent folder (%s)", displayTrustPath(req.Parent))
		items = append(items, pickerItem{ID: runtime.TrustActionParent, Label: label})
	}
	items = append(items, pickerItem{ID: runtime.TrustActionDeny, Label: "Do not trust"})
	return items
}

func (m Model) handleTrustKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.trustPick.handleKey(msg, m.keys) {
	case "confirm":
		it, ok := m.trustPick.current()
		m.overlay = overlayNone
		if !ok {
			return m, nil
		}
		m.appendMeta(m.saveTrust(it.ID))
		return m, nil
	case "cancel":
		m.overlay = overlayNone
		return m, nil
	default:
		return m, nil
	}
}

func (m Model) saveTrust(action string) string {
	if m.engine == nil {
		return "trust error: no session"
	}
	cwd, agentDir := m.trustPaths()
	st := trust.Open(agentDir)
	var err error
	switch action {
	case runtime.TrustActionTrust:
		err = st.Set(cwd, true)
	case runtime.TrustActionParent:
		err = st.TrustParent(cwd)
	case runtime.TrustActionDeny:
		err = st.Set(cwd, false)
	default:
		return "trust error: unknown choice"
	}
	if err != nil {
		return "trust error: " + err.Error()
	}
	trusted, path, ok := st.Lookup(cwd)
	if ok {
		m.engine.NoteSavedTrust(runtime.ProjectTrustInfo{Trusted: trusted, Source: "saved", SavedPath: path})
	}
	return "project trust saved. restart pigo to load project resources"
}

func (m Model) trustPaths() (cwd, agentDir string) {
	agentDir = ""
	if m.engine != nil {
		agentDir = m.engine.Opts.AgentDir
		cwd = m.engine.Opts.Cwd
	}
	if agentDir == "" {
		agentDir = config.DefaultConfigDir()
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	return cwd, agentDir
}

func (m Model) trustDecisionLine() string {
	if m.engine == nil {
		return "no saved decision"
	}
	cwd, _ := m.trustPaths()
	if m.engine.Opts.TrustOverride != nil {
		if *m.engine.Opts.TrustOverride {
			return "trusted (--approve)"
		}
		return "untrusted (--no-approve)"
	}
	info := m.engine.ProjectTrust()
	if info.Source == "session" {
		if info.Trusted {
			return "trusted (this session only)"
		}
		return "untrusted (this session only)"
	}
	_, agentDir := m.trustPaths()
	trusted, path, ok := trust.Open(agentDir).Lookup(cwd)
	if !ok {
		if info.Trusted || m.engine.Opts.ProjectTrusted {
			return "trusted"
		}
		return "no saved decision"
	}
	word := "untrusted"
	if trusted {
		word = "trusted"
	}
	abs := cwd
	if cleaned, err := filepath.Abs(cwd); err == nil {
		abs = cleaned
	}
	if path != abs {
		return word + " (inherited from " + path + ")"
	}
	return word
}
