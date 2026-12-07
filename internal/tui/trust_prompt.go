package tui

import (
	"fmt"
	"os"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/keys"
	"github.com/Lowpower/pigo/internal/runtime"
)

// PromptProjectTrust asks before project resources load. Esc trusts nothing for this session.
func PromptProjectTrust(req runtime.TrustPromptRequest) (runtime.TrustChoice, error) {
	p := tea.NewProgram(newTrustStartup(req, keys.NewManager("")))
	final, err := p.Run()
	if err != nil {
		return runtime.TrustChoice{}, err
	}
	done, ok := final.(trustStartupModel)
	if !ok || !done.done {
		return runtime.TrustChoice{Action: runtime.TrustActionDenySession}, nil
	}
	return done.choice, nil
}

type trustStartupModel struct {
	pick   listPicker
	keys   *keys.Manager
	choice runtime.TrustChoice
	done   bool
}

func newTrustStartup(req runtime.TrustPromptRequest, kb *keys.Manager) trustStartupModel {
	m := trustStartupModel{keys: kb}
	m.pick = listPicker{
		title:      "Trust project folder?\n" + req.Cwd + "\n\nThis folder has local project resources.",
		hint:       "enter confirm    esc do not trust this session",
		skipFilter: true,
		active:     true,
	}
	m.pick.setItems(trustStartupItems(req))
	return m
}

func trustStartupItems(req runtime.TrustPromptRequest) []pickerItem {
	items := []pickerItem{{ID: runtime.TrustActionTrust, Label: "Trust"}}
	if req.Parent != "" {
		label := fmt.Sprintf("Trust parent folder (%s)", displayTrustPath(req.Parent))
		items = append(items, pickerItem{ID: runtime.TrustActionParent, Label: label})
	}
	items = append(items,
		pickerItem{ID: runtime.TrustActionSession, Label: "Trust (this session only)"},
		pickerItem{ID: runtime.TrustActionDeny, Label: "Do not trust"},
		pickerItem{ID: runtime.TrustActionDenySession, Label: "Do not trust (this session only)"},
	)
	return items
}

func displayTrustPath(path string) string {
	home, _ := os.UserHomeDir()
	return formatDisplayPath(path, home)
}

func (m trustStartupModel) Init() tea.Cmd { return nil }

func (m trustStartupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch m.pick.handleKey(key, m.keys) {
	case "confirm":
		it, ok := m.pick.current()
		if !ok {
			return m, nil
		}
		m.choice = runtime.TrustChoice{Action: it.ID}
		m.done = true
		return m, tea.Quit
	case "cancel":
		m.choice = runtime.TrustChoice{Action: runtime.TrustActionDenySession}
		m.done = true
		return m, tea.Quit
	}
	return m, nil
}

func (m trustStartupModel) View() string { return m.pick.view() }
