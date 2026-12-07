package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/keys"
	"github.com/Lowpower/pigo/internal/runtime"
)

func TestTrustStartupChoices(t *testing.T) {
	m := newTrustStartup(runtime.TrustPromptRequest{Cwd: "/work/app", Parent: "/work"}, keys.NewManager(""))
	view := m.View()
	for _, label := range []string{
		"Trust project folder?",
		"/work/app",
		"Trust parent folder",
		"Trust (this session only)",
		"Do not trust (this session only)",
	} {
		if !strings.Contains(view, label) {
			t.Fatalf("view missing %q:\n%s", label, view)
		}
	}
	m = updateTrust(m, tea.KeyMsg{Type: tea.KeyDown})
	m = updateTrust(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.done || m.choice.Action != runtime.TrustActionParent {
		t.Fatalf("choice=%+v done=%v", m.choice, m.done)
	}

	root := newTrustStartup(runtime.TrustPromptRequest{Cwd: "/"}, keys.NewManager(""))
	if strings.Contains(root.View(), "Trust parent folder") {
		t.Fatalf("root offered a parent:\n%s", root.View())
	}
	root = updateTrust(root, tea.KeyMsg{Type: tea.KeyEsc})
	if root.choice.Action != runtime.TrustActionDenySession {
		t.Fatalf("esc = %q", root.choice.Action)
	}
}

func updateTrust(m trustStartupModel, msg tea.Msg) trustStartupModel {
	next, _ := m.Update(msg)
	return next.(trustStartupModel)
}
