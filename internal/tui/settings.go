package tui

import (
	"path/filepath"
	"sort"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/theme"
)

type settingsPicker struct {
	listPicker
	themeMode   string
	themeOrigin string
	themeLight  string
	themeDark   string
	themeSingle string
}

func (m Model) settingsActive() bool { return m.settings.active }

func (m Model) openSettings() (tea.Model, tea.Cmd) {
	m.settings = settingsPicker{listPicker: listPicker{active: true}}
	m.resetSettingsChrome()
	m.refreshSettingsItems()
	return m, nil
}

func (m *Model) resetSettingsChrome() {
	m.settings.title = "Settings"
	m.settings.hint = "Enter cycle · Esc close"
	if dir := m.settingsDir(); dir != "" {
		m.settings.hint += " · " + filepath.ToSlash(dir) + "/settings.json"
	}
	m.settings.detailPrefix = ""
	m.settings.query = ""
}

func (m Model) settingsDir() string {
	if m.engine != nil && m.engine.Opts.AgentDir != "" {
		return m.engine.Opts.AgentDir
	}
	return config.DefaultConfigDir()
}

func (m *Model) refreshSettingsItems() {
	keep := ""
	if it, ok := m.settings.current(); ok {
		keep = it.ID
	}
	type row struct {
		id, label, desc, value string
	}
	rows := []row{
		{"autocompact", "Auto-compact", "Automatically compact context when it gets too large", boolText(m.cfg.CompactionEnabled())},
		{"steering-mode", "Steering mode", "Enter while streaming queues steering messages", oneOrAll(m.cfg.SteeringMode)},
		{"follow-up-mode", "Follow-up mode", "Queued follow-ups when the agent is idle", oneOrAll(m.cfg.FollowUpMode)},
		{"mermaid-rendering", "Mermaid diagrams", "Render Mermaid code blocks as Unicode diagrams", m.cfg.MermaidMode()},
		{"show-images", "Show images", "Inline tool-result images when the terminal supports it", boolText(m.cfg.ShowImages())},
		{"auto-resize-images", "Auto-resize images", "Resize images larger than 2000px before sending them to the model", boolText(m.cfg.AutoResize())},
		{"block-images", "Block images", "Omit images from requests sent to the model", boolText(m.cfg.BlockImages())},
		{"hide-thinking", "Hide thinking", "Hide thinking blocks in the transcript", boolText(m.cfg.HideThinking())},
		{"cache-miss-notices", "Cache miss notices", "Show transcript notices for significant prompt-cache misses", boolText(m.cfg.CacheMissNotices())},
		{"cache-warming", "Cache warming", "Refresh a prompt cache during a run, or also while idle", m.cfg.CacheWarmingMode()},
		{"default-project-trust", "Default project trust", "When a project has local resources and no saved decision", m.cfg.ProjectTrustDefault()},
		{"double-escape-action", "Double-escape action", "Action when pressing Escape twice with empty editor", m.cfg.DoubleEscape()},
		{"tree-filter-mode", "Tree filter mode", "Default filter when opening /tree", m.cfg.TreeFilter()},
		{"share-destination", "Session share destination", "Where to upload sessions with /share (auto prefers Radius when authenticated, otherwise GitHub Gist)", m.cfg.ShareDestination()},
		{"theme", "Theme", "Colour theme", m.themeSettingLabel()},
		{"thinking", "Thinking level", "Reasoning level for the current session", thinkingValue(m.cfg.Thinking)},
		{"collapse-changelog", "Collapse changelog", "Show condensed changelog after updates", boolText(m.cfg.CollapsedChangelog())},
		{"install-telemetry", "Install telemetry", "Send an anonymous version/update ping after changelog-detected updates", boolText(m.cfg.InstallTelemetryEnabled())},
		{"tui-mode", "TUI mode", "Interface layout; fullscreen uses the alternate screen", m.cfg.TuiMode()},
		{"fullscreen-exit-output", "Fullscreen exit output", "Print the transcript or a resume hint when leaving fullscreen", m.cfg.FullscreenExit()},
		{"fullscreen-copy-on-select", "Copy on select", "Automatically copy selected text in fullscreen mode", boolText(m.cfg.CopyOnSelect())},
		{"fullscreen-scrollbar", "Fullscreen scrollbar", "Show a scrollbar in fullscreen mode", m.cfg.ScrollbarMode()},
		{"fullscreen-wheel-scroll-lines", "Fullscreen wheel scrolling", "Lines per mouse-wheel event in fullscreen mode; 'auto' speeds up fast wheel spins where the terminal does not", wheelScrollLabel(m.cfg)},
		{"anthropic-extra-usage", "Anthropic extra-usage warning", "Warn when Anthropic subscription auth bills extra usage", boolText(m.cfg.AnthropicExtraUsageWarning())},
	}
	items := make([]pickerItem, 0, len(rows))
	for _, r := range rows {
		items = append(items, pickerItem{ID: r.id, Label: r.label, Meta: r.value, Aux: r.desc})
	}
	m.settings.setItems(items)
	if keep == "" {
		return
	}
	for i, it := range m.settings.filtered {
		if it.ID == keep {
			m.settings.selected = i
			return
		}
	}
}

func wheelScrollLabel(cfg config.Config) string {
	n, auto := cfg.WheelScrollLines()
	if auto {
		return "auto"
	}
	return strconv.Itoa(n)
}

func wheelScrollChoices(cur string) []string {
	nums := []int{1, 2, 3, 5, 10}
	if n, err := strconv.Atoi(cur); err == nil {
		found := false
		for _, v := range nums {
			if v == n {
				found = true
				break
			}
		}
		if !found {
			nums = append(nums, n)
			sort.Ints(nums)
		}
	}
	out := make([]string, 0, len(nums)+1)
	out = append(out, "auto")
	for _, n := range nums {
		out = append(out, strconv.Itoa(n))
	}
	return out
}

func storedWheelScrollLines(value string) any {
	if value == "auto" {
		return "auto"
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return "auto"
	}
	if n < 1 {
		n = 1
	}
	if n > 100 {
		n = 100
	}
	return n
}

func boolText(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func oneOrAll(s string) string {
	if s == "all" {
		return "all"
	}
	return "one-at-a-time"
}

func thinkingValue(s string) string {
	if models.IsThinkingLevel(s) {
		return s
	}
	return "off"
}

func nextChoice(cur string, values []string) string {
	if len(values) == 0 {
		return cur
	}
	for i, v := range values {
		if v == cur {
			return values[(i+1)%len(values)]
		}
	}
	return values[0]
}

func (m Model) settingChoices(id string) []string {
	switch id {
	case "autocompact", "show-images", "block-images", "collapse-changelog", "install-telemetry", "auto-resize-images", "hide-thinking", "cache-miss-notices", "fullscreen-copy-on-select", "anthropic-extra-usage":
		return []string{"true", "false"}
	case "fullscreen-scrollbar":
		return []string{"always", "auto", "hidden"}
	case "fullscreen-wheel-scroll-lines":
		return wheelScrollChoices(m.settingCurrent(id))
	case "steering-mode", "follow-up-mode":
		return []string{"one-at-a-time", "all"}
	case "mermaid-rendering":
		return []string{"off", "final", "streaming"}
	case "cache-warming":
		return []string{"off", "streaming", "idle"}
	case "double-escape-action":
		return []string{"tree", "fork", "none"}
	case "default-project-trust":
		return []string{"ask", "always", "never"}
	case "tree-filter-mode":
		return []string{"default", "no-tools", "user-only", "labeled-only", "all"}
	case "share-destination":
		return []string{"auto", "gist", "radius"}
	case "theme":
		names := theme.NamesWith(m.themeOpts(""))
		if len(names) == 0 {
			return []string{"default", "dark", "light"}
		}
		return names
	case "thinking":
		return append([]string{}, models.ThinkingLevels...)
	case "tui-mode":
		return []string{"regular", "fullscreen"}
	case "fullscreen-exit-output":
		return []string{"transcript", "resume-hint"}
	default:
		return nil
	}
}

func (m Model) settingCurrent(id string) string {
	switch id {
	case "autocompact":
		return boolText(m.cfg.CompactionEnabled())
	case "steering-mode":
		return oneOrAll(m.cfg.SteeringMode)
	case "follow-up-mode":
		return oneOrAll(m.cfg.FollowUpMode)
	case "mermaid-rendering":
		return m.cfg.MermaidMode()
	case "show-images":
		return boolText(m.cfg.ShowImages())
	case "auto-resize-images":
		return boolText(m.cfg.AutoResize())
	case "block-images":
		return boolText(m.cfg.BlockImages())
	case "hide-thinking":
		return boolText(m.cfg.HideThinking())
	case "cache-miss-notices":
		return boolText(m.cfg.CacheMissNotices())
	case "default-project-trust":
		return m.cfg.ProjectTrustDefault()
	case "double-escape-action":
		return m.cfg.DoubleEscape()
	case "tree-filter-mode":
		return m.cfg.TreeFilter()
	case "share-destination":
		return m.cfg.ShareDestination()
	case "theme":
		return m.themeSettingLabel()
	case "thinking":
		return thinkingValue(m.cfg.Thinking)
	case "collapse-changelog":
		return boolText(m.cfg.CollapsedChangelog())
	case "install-telemetry":
		return boolText(m.cfg.InstallTelemetryEnabled())
	case "tui-mode":
		return m.cfg.TuiMode()
	case "fullscreen-exit-output":
		return m.cfg.FullscreenExit()
	case "fullscreen-copy-on-select":
		return boolText(m.cfg.CopyOnSelect())
	case "fullscreen-scrollbar":
		return m.cfg.ScrollbarMode()
	case "fullscreen-wheel-scroll-lines":
		return wheelScrollLabel(m.cfg)
	case "anthropic-extra-usage":
		return boolText(m.cfg.AnthropicExtraUsageWarning())
	case "cache-warming":
		return m.cfg.CacheWarmingMode()
	default:
		return ""
	}
}

func (m *Model) applySetting(id, value string) tea.Cmd {
	var cmd tea.Cmd
	patch := func(fn func(*config.Config)) {
		fn(&m.cfg)
		if m.engine != nil && m.engine.Opts.UserConfig != nil {
			fn(m.engine.Opts.UserConfig)
		}
	}
	switch id {
	case "autocompact":
		on := value == "true"
		patch(func(c *config.Config) { c.CompactionOn = &on })
	case "steering-mode":
		patch(func(c *config.Config) { c.SteeringMode = value })
	case "follow-up-mode":
		patch(func(c *config.Config) { c.FollowUpMode = value })
	case "mermaid-rendering":
		patch(func(c *config.Config) { c.Markdown.Mermaid = value })
	case "show-images":
		on := value == "true"
		patch(func(c *config.Config) { c.Terminal.ShowImages = &on })
	case "auto-resize-images":
		on := value == "true"
		patch(func(c *config.Config) { c.Images.AutoResize = &on })
	case "block-images":
		on := value == "true"
		patch(func(c *config.Config) { c.Images.BlockImages = &on })
	case "hide-thinking":
		on := value == "true"
		patch(func(c *config.Config) { c.HideThinkingBlock = &on })
		m.hideThinking = on
	case "cache-miss-notices":
		on := value == "true"
		patch(func(c *config.Config) { c.ShowCacheMissNotices = &on })
	case "cache-warming":
		patch(func(c *config.Config) { c.CacheWarming = value })
		if m.engine != nil {
			m.engine.CacheWarmingChanged()
		}
	case "default-project-trust":
		patch(func(c *config.Config) { c.DefaultProjectTrust = value })
	case "double-escape-action":
		patch(func(c *config.Config) { c.DoubleEscapeAction = value })
	case "tree-filter-mode":
		patch(func(c *config.Config) { c.TreeFilterMode = value })
	case "share-destination":
		patch(func(c *config.Config) { c.SessionShareDestination = value })
	case "theme":
		patch(func(c *config.Config) { c.Theme = value })
		m.loadTheme(value)
		cmd = m.syncSchemeNotify(value)
	case "thinking":
		patch(func(c *config.Config) { c.Thinking = value })
	case "collapse-changelog":
		on := value == "true"
		patch(func(c *config.Config) { c.CollapseChangelog = &on })
	case "install-telemetry":
		on := value == "true"
		patch(func(c *config.Config) { c.EnableInstallTelemetry = &on })
	case "tui-mode":
		patch(func(c *config.Config) { c.TUIMode = value })
		m.altScreen = value == "fullscreen"
		if !m.altScreen {
			m.sel = textSel{}
		}
		cmd = tuiModeScreenCmd(m.altScreen)
	case "fullscreen-exit-output":
		patch(func(c *config.Config) { c.FullscreenExitOutput = value })
	case "fullscreen-copy-on-select":
		on := value == "true"
		patch(func(c *config.Config) { c.FullscreenCopyOnSelect = &on })
	case "fullscreen-scrollbar":
		patch(func(c *config.Config) { c.FullscreenScrollbar = value })
	case "fullscreen-wheel-scroll-lines":
		patch(func(c *config.Config) { c.FullscreenWheelScrollLines = storedWheelScrollLines(value) })
	case "anthropic-extra-usage":
		on := value == "true"
		patch(func(c *config.Config) { c.SetAnthropicExtraUsageWarning(on) })
	}
	m.persistSettings()
	return cmd
}

func (m *Model) persistSettings() {
	if m.engine != nil && m.engine.Opts.UserConfig != nil {
		if m.engine.Opts.AgentDir != "" {
			_ = config.Save(m.engine.Opts.AgentDir, *m.engine.Opts.UserConfig)
		}
		m.engine.RefreshSessionConfig()
		m.cfg = m.engine.Opts.Config
		return
	}
	if m.engine != nil {
		m.engine.Opts.Config = m.cfg
		if m.engine.Opts.AgentDir != "" {
			_ = config.Save(m.engine.Opts.AgentDir, m.cfg)
			return
		}
	}
	_ = config.Save(config.DefaultConfigDir(), m.cfg)
}

func (m Model) handleSettingsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	act := m.settings.handleKey(msg, m.keys)
	if m.settings.themeMode != "" {
		return m, m.themeMenuAction(act)
	}
	switch act {
	case "cancel":
		m.settings = settingsPicker{}
		return m, nil
	case "confirm":
		it, ok := m.settings.current()
		if !ok {
			return m, nil
		}
		if it.ID == "theme" {
			m.openThemeMenu()
			return m, nil
		}
		next := nextChoice(m.settingCurrent(it.ID), m.settingChoices(it.ID))
		cmd := m.applySetting(it.ID, next)
		m.refreshSettingsItems()
		return m, cmd
	}
	return m, nil
}
