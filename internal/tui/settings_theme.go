package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/theme"
)

const (
	themeMenuSingle  = "single"
	themeMenuAuto    = "auto"
	themeMenuLight   = "light"
	themeMenuDark    = "dark"
	themeAutomaticID = "/"
)

func (m Model) themeSettingLabel() string {
	if setting := strings.TrimSpace(m.cfg.Theme); setting != "" {
		return setting
	}
	if m.theme.Name != "" {
		return m.theme.Name
	}
	return "system"
}

func (m *Model) openThemeMenu() {
	m.settings.themeOrigin = m.cfg.Theme
	names := m.themeNames()
	if light, dark, ok, _ := theme.ParseThemePair(m.cfg.Theme); ok {
		m.settings.themeLight = preferredTheme(names, light, "system")
		m.settings.themeDark = preferredTheme(names, dark, "system")
		m.settings.themeSingle = preferredTheme(names, m.activeAutoTheme(), "system")
		m.showThemeAuto()
		return
	}
	current := strings.TrimSpace(m.cfg.Theme)
	if current == "" {
		current = "system"
	}
	m.settings.themeSingle = preferredTheme(names, current, "system")
	m.settings.themeLight = m.settings.themeSingle
	m.settings.themeDark = m.settings.themeSingle
	m.showThemeSingle()
}

func (m *Model) themeMenuAction(act string) tea.Cmd {
	switch act {
	case "cancel":
		return m.cancelThemeMenu()
	case "confirm":
		return m.confirmThemeMenu()
	case "move", "edit":
		m.previewThemeSelection()
	}
	return nil
}

func (m *Model) cancelThemeMenu() tea.Cmd {
	switch m.settings.themeMode {
	case themeMenuLight, themeMenuDark:
		m.loadTheme(m.themePairValue())
		m.showThemeAuto()
	default:
		m.loadTheme(m.settings.themeOrigin)
		m.closeThemeMenu()
	}
	return nil
}

func (m *Model) confirmThemeMenu() tea.Cmd {
	it, ok := m.settings.current()
	if !ok {
		return nil
	}
	switch m.settings.themeMode {
	case themeMenuSingle:
		if it.ID == themeAutomaticID {
			m.loadTheme(m.themePairValue())
			m.showThemeAuto()
			return nil
		}
		m.settings.themeSingle = it.ID
		cmd := m.applySetting("theme", it.ID)
		m.closeThemeMenu()
		return cmd
	case themeMenuAuto:
		switch it.ID {
		case "light-theme":
			m.showThemeSide(themeMenuLight)
		case "dark-theme":
			m.showThemeSide(themeMenuDark)
		case "apply":
			cmd := m.applySetting("theme", m.themePairValue())
			m.closeThemeMenu()
			return cmd
		case "single-mode":
			m.settings.themeSingle = preferredTheme(m.themeNames(), m.activeAutoTheme(), "system")
			m.loadTheme(m.settings.themeSingle)
			m.showThemeSingle()
		}
	case themeMenuLight:
		m.settings.themeLight = it.ID
		m.loadTheme(m.themePairValue())
		m.showThemeAuto()
	case themeMenuDark:
		m.settings.themeDark = it.ID
		m.loadTheme(m.themePairValue())
		m.showThemeAuto()
	}
	return nil
}

func (m *Model) previewThemeSelection() {
	it, ok := m.settings.current()
	if !ok {
		return
	}
	switch m.settings.themeMode {
	case themeMenuSingle:
		if it.ID == themeAutomaticID {
			m.loadTheme(m.themePairValue())
			return
		}
		m.loadTheme(it.ID)
	case themeMenuLight, themeMenuDark:
		m.loadTheme(it.ID)
	}
}

func (m *Model) showThemeSingle() {
	m.settings.themeMode = themeMenuSingle
	m.showThemePicker(
		"Theme",
		"Select a theme, or choose automatic to follow terminal appearance.",
		m.settings.themeSingle,
		themeNameItems(m.themeNames(), true),
	)
}

func (m *Model) showThemeAuto() {
	m.settings.themeMode = themeMenuAuto
	items := []pickerItem{
		{ID: "light-theme", Label: "Light theme", Meta: m.settings.themeLight, Aux: "Theme for a light terminal"},
		{ID: "dark-theme", Label: "Dark theme", Meta: m.settings.themeDark, Aux: "Theme for a dark terminal"},
		{ID: "apply", Label: "Apply", Aux: "Save and go back"},
		{ID: "single-mode", Label: "Change mode", Aux: "Switch to one theme for light and dark"},
	}
	m.showThemePicker("Automatic Theme", "Choose themes for light and dark terminals.", "light-theme", items)
}

func (m *Model) showThemeSide(mode string) {
	m.settings.themeMode = mode
	selected := m.settings.themeLight
	title := "Light Theme"
	hint := "Theme for a light terminal."
	if mode == themeMenuDark {
		selected = m.settings.themeDark
		title = "Dark Theme"
		hint = "Theme for a dark terminal."
	}
	m.showThemePicker(title, hint, selected, themeNameItems(m.themeNames(), false))
}

func (m *Model) showThemePicker(title, hint, selected string, items []pickerItem) {
	m.settings.listPicker = listPicker{
		title:        title,
		hint:         hint,
		active:       true,
		detailPrefix: " ",
	}
	m.settings.setItems(items)
	m.settings.selectID(selected)
}

func (m *Model) closeThemeMenu() {
	m.settings.themeMode = ""
	m.resetSettingsChrome()
	m.refreshSettingsItems()
	m.settings.selectID("theme")
}

func (m Model) themeNames() []string {
	return theme.NamesWith(m.themeOpts(""))
}

func (m Model) themePairValue() string {
	return m.settings.themeLight + "/" + m.settings.themeDark
}

func (m Model) activeAutoTheme() string {
	in := theme.SystemInput{}
	if m.termColorsOK {
		in = m.termColors
	}
	if theme.TerminalAppearance(in) == "light" {
		return m.settings.themeLight
	}
	return m.settings.themeDark
}

func preferredTheme(names []string, preferred, fallback string) string {
	for _, name := range names {
		if strings.EqualFold(name, preferred) {
			return name
		}
	}
	for _, name := range names {
		if strings.EqualFold(name, fallback) {
			return name
		}
	}
	if len(names) > 0 {
		return names[0]
	}
	return fallback
}

func themeNameItems(names []string, automatic bool) []pickerItem {
	items := []pickerItem{{ID: "system", Label: "system"}}
	if automatic {
		items = append(items, pickerItem{
			ID:    themeAutomaticID,
			Label: "automatic",
			Aux:   "Use separate themes for light and dark terminal appearance",
		})
	}
	for _, name := range names {
		if strings.EqualFold(name, "system") {
			continue
		}
		items = append(items, pickerItem{ID: name, Label: name})
	}
	return items
}
