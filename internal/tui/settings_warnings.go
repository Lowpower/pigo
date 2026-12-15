package tui

import tea "github.com/charmbracelet/bubbletea"

const settingsWarnings = "warnings"

func (m *Model) openWarningsMenu() {
	m.settings.sub = settingsWarnings
	items := []pickerItem{{
		ID:    "anthropic-extra-usage",
		Label: "Anthropic extra usage",
		Meta:  boolText(m.cfg.AnthropicExtraUsageWarning()),
		Aux:   "Warn when Anthropic subscription auth may use paid extra usage",
	}}
	m.showSettingsSub("Warnings", "Enter cycle · Esc back", "anthropic-extra-usage", items)
}

func (m *Model) warningsAction(act string) tea.Cmd {
	switch act {
	case "cancel":
		m.closeSettingsSub("warnings")
		return nil
	case "confirm":
		it, ok := m.settings.current()
		if !ok {
			return nil
		}
		next := nextChoice(m.settingCurrent(it.ID), m.settingChoices(it.ID))
		cmd := m.applySetting(it.ID, next)
		m.openWarningsMenu()
		return cmd
	default:
		return nil
	}
}
