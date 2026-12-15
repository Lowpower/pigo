package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/theme"
)

func TestSlashSettingsOpensMenu(t *testing.T) {
	m := New(testCfg())
	m = submit(m, "/settings")
	if !m.settingsActive() {
		t.Fatal("/settings should open the settings menu")
	}
	view := m.View()
	if !strings.Contains(view, "Auto-compact") || !strings.Contains(view, "Mermaid") {
		t.Fatalf("menu view:\n%s", view)
	}
	if strings.Contains(view, "settings dir:") {
		t.Fatalf("should not print the old path note:\n%s", view)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.settingsActive() {
		t.Fatal("esc should close settings")
	}
}

func TestSettingsEnterCyclesAndPersists(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("mermaid")})
	view := m.View()
	if !strings.Contains(view, "streaming") {
		t.Fatalf("expected current mermaid value:\n%s", view)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.MermaidMode() != "off" {
		t.Fatalf("cycle mermaid = %s", m.cfg.MermaidMode())
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.MermaidMode() != "off" {
		t.Fatalf("saved mermaid = %s", loaded.MermaidMode())
	}
}

func TestSettingsCyclesDefaultProjectTrust(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("default project trust")})
	if !strings.Contains(m.View(), "ask") {
		t.Fatalf("expected default ask:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.ProjectTrustDefault() != "always" {
		t.Fatalf("cycle = %s", m.cfg.ProjectTrustDefault())
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ProjectTrustDefault() != "always" {
		t.Fatalf("saved = %s", loaded.ProjectTrustDefault())
	}
}

func TestSettingsTogglesImages(t *testing.T) {
	tests := []struct {
		label, want string
		got         func(Model) bool
		wantVal     bool
	}{
		{"show images", `"showImages": false`, func(m Model) bool { return m.cfg.ShowImages() }, false},
		{"block images", `"blockImages": true`, func(m Model) bool { return m.cfg.BlockImages() }, true},
	}
	for _, tt := range tests {
		t.Run(tt.label, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PIGO_CODING_AGENT_DIR", dir)
			m := New(testCfg())
			m = submit(m, "/settings")
			m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tt.label)})
			m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
			if tt.got(m) != tt.wantVal {
				t.Fatalf("%s should toggle to %v", tt.label, tt.wantVal)
			}
			b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), tt.want) {
				t.Fatalf("saved: %s", b)
			}
		})
	}
}

func TestSettingsTogglesChangelogAndTelemetry(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("collapse changelog")})
	view := m.View()
	if !strings.Contains(view, "Collapse changelog") {
		t.Fatalf("menu missing collapse changelog:\n%s", view)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !m.cfg.CollapsedChangelog() {
		t.Fatal("collapse changelog should toggle on")
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("install telemetry")})
	if !strings.Contains(m.View(), "Install telemetry") {
		t.Fatalf("menu missing install telemetry:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.InstallTelemetryEnabled() {
		t.Fatal("install telemetry should toggle off")
	}

	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.CollapsedChangelog() {
		t.Fatal("saved collapseChangelog")
	}
	if loaded.InstallTelemetryEnabled() {
		t.Fatal("saved enableInstallTelemetry")
	}
}

func TestSettingsCyclesShareDestination(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("session share")})
	if !strings.Contains(m.View(), "Session share destination") || !strings.Contains(m.View(), "auto") {
		t.Fatalf("menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.ShareDestination() != "gist" {
		t.Fatalf("cycle = %s", m.cfg.ShareDestination())
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ShareDestination() != "gist" {
		t.Fatalf("saved = %s", loaded.ShareDestination())
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"sessionShareDestination": "gist"`) {
		t.Fatalf("saved file: %s", b)
	}
}

func TestSettingsCyclesWheelScrollLines(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	if got := strings.Join(m.settingChoices("fullscreen-wheel-scroll-lines"), ","); got != "auto,1,2,3,5,10" {
		t.Fatalf("default choices = %s", got)
	}
	m.cfg.FullscreenWheelScrollLines = 7
	if got := strings.Join(m.settingChoices("fullscreen-wheel-scroll-lines"), ","); got != "auto,1,2,3,5,7,10" {
		t.Fatalf("custom choices = %s", got)
	}
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("wheel scrolling")})
	if !strings.Contains(m.View(), "Fullscreen wheel scrolling") || !strings.Contains(m.View(), "7") {
		t.Fatalf("menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if n, auto := m.cfg.WheelScrollLines(); auto || n != 10 {
		t.Fatalf("cycle = %d auto=%v", n, auto)
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, auto := loaded.WheelScrollLines(); auto || n != 10 {
		t.Fatalf("saved = %d auto=%v", n, auto)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"fullscreenWheelScrollLines": 10`) {
		t.Fatalf("saved file: %s", b)
	}
}

func TestSettingsCyclesScrollbarAndAnthropicWarning(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("fullscreen scrollbar")})
	if !strings.Contains(m.View(), "Fullscreen scrollbar auto") {
		t.Fatalf("expected default auto:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.ScrollbarMode() != "hidden" {
		t.Fatalf("cycle scrollbar = %s", m.cfg.ScrollbarMode())
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("warnings")})
	if !strings.Contains(m.View(), "→ Warnings configure") {
		t.Fatalf("expected warnings row:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "Anthropic extra usage true") {
		t.Fatalf("warnings menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.AnthropicExtraUsageWarning() {
		t.Fatal("warning should toggle off")
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "→ Warnings configure") {
		t.Fatalf("esc should return to settings:\n%s", m.View())
	}

	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ScrollbarMode() != "hidden" {
		t.Fatalf("saved scrollbar = %s", loaded.ScrollbarMode())
	}
	if loaded.AnthropicExtraUsageWarning() {
		t.Fatal("saved warning should be false")
	}
}

func openThemeMenu(t *testing.T, m Model) Model {
	t.Helper()
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("colour theme")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	return m
}

func TestSettingsThemeSinglePersists(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := openThemeMenu(t, New(testCfg()))
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("light")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.Theme != "light" || m.theme.Name != "light" || m.settings.themeMode != "" {
		t.Fatalf("cfg=%s theme=%s mode=%s\n%s", m.cfg.Theme, m.theme.Name, m.settings.themeMode, m.View())
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"theme": "light"`) {
		t.Fatalf("saved: %s", b)
	}
}

func TestSettingsThemeSingleModeUsesActiveSide(t *testing.T) {
	t.Setenv("COLORFGBG", "")
	m := New(testCfg())
	m.cfg.Theme = "light/dark"
	m.termColorsOK = true
	m.termColors = theme.SystemInput{AppearanceHint: "light"}
	m.loadTheme(m.cfg.Theme)
	m = openThemeMenu(t, m)
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("change mode")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.Theme != "light/dark" {
		t.Fatalf("single-mode saved early: %s", m.cfg.Theme)
	}
	view := m.View()
	if !strings.Contains(view, "Select a theme") || !strings.Contains(view, "→ light") {
		t.Fatalf("single list:\n%s", view)
	}
}

func TestSettingsThemeMenuSetsPair(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	t.Setenv("COLORFGBG", "")
	m := openThemeMenu(t, New(testCfg()))
	if m.cfg.Theme != "default" {
		t.Fatalf("opening the menu cycled theme to %s", m.cfg.Theme)
	}
	if !strings.Contains(m.View(), "automatic") {
		t.Fatalf("theme menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("automatic")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "Automatic Theme") || !strings.Contains(m.View(), "Light theme") {
		t.Fatalf("automatic menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("light")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("dark theme")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("dark")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("apply")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.Theme != "light/dark" {
		t.Fatalf("theme = %s\n%s", m.cfg.Theme, m.View())
	}
	if m.settings.themeMode != "" {
		t.Fatalf("apply left the theme menu:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "light/dark") {
		t.Fatalf("settings should show the stored pair:\n%s", m.View())
	}
	if !strings.Contains(m.termOSC, "\x1b[?2031h") || !strings.Contains(m.termOSC, "\x1b]11;?") {
		t.Fatalf("pair should keep appearance reports: %q", m.termOSC)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"theme": "light/dark"`) {
		t.Fatalf("saved: %s", b)
	}
}

func TestSettingsThemePreviewRestoresOnCancel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := openThemeMenu(t, New(testCfg()))
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("light")})
	if m.theme.Name != "light" || m.cfg.Theme != "default" {
		t.Fatalf("preview theme=%s cfg=%s", m.theme.Name, m.cfg.Theme)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.theme.Name != "default" || m.cfg.Theme != "default" {
		t.Fatalf("after cancel theme=%s cfg=%s", m.theme.Name, m.cfg.Theme)
	}
	view := m.View()
	if !strings.Contains(view, "→ Theme default") || strings.Contains(view, "Select a theme") || strings.Contains(view, "Automatic Theme") {
		t.Fatalf("expected the settings list:\n%s", view)
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err == nil {
		b, readErr := os.ReadFile(filepath.Join(dir, "settings.json"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.Contains(string(b), `"theme": "light"`) {
			t.Fatalf("preview was saved: %s", b)
		}
	}
}

func TestSettingsThemeSideCancelReturnsToAutomatic(t *testing.T) {
	t.Setenv("COLORFGBG", "")
	m := New(testCfg())
	m.cfg.Theme = "light/dark"
	m.loadTheme(m.cfg.Theme)
	m = openThemeMenu(t, m)
	if !strings.Contains(m.View(), "Automatic Theme") {
		t.Fatalf("pair should open automatic mode:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("light")})
	if m.theme.Name != "light" {
		t.Fatalf("side preview = %s", m.theme.Name)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.cfg.Theme != "light/dark" || m.theme.Name != "dark" {
		t.Fatalf("cfg=%s theme=%s", m.cfg.Theme, m.theme.Name)
	}
	if !strings.Contains(m.View(), "Automatic Theme") {
		t.Fatalf("esc should return to automatic mode:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "light/dark") || strings.Contains(m.View(), "Automatic Theme") {
		t.Fatalf("settings list:\n%s", m.View())
	}
}

func TestSettingsCyclesAddedRows(t *testing.T) {
	tests := []struct {
		query, arrow, saved string
		ok                  func(Model) bool
	}{
		{"image width", "→ Image width 80", `"imageWidthCells": 80`, func(m Model) bool { return m.cfg.ImageWidthCells() == 80 }},
		{"skill commands", "→ Skill commands false", `"enableSkillCommands": false`, func(m Model) bool { return !m.cfg.SkillCommandsEnabled() }},
		{"hardware cursor", "→ Show hardware cursor true", `"showHardwareCursor": true`, func(m Model) bool { return m.cfg.HardwareCursor() }},
		{"editor padding", "→ Editor padding 1", `"editorPaddingX": 1`, func(m Model) bool { return m.cfg.EditorPadX() == 1 }},
		{"output padding", "→ Output padding 1", `"outputPad": 1`, func(m Model) bool { return m.cfg.OutputPadN() == 1 }},
		{"autocomplete", "→ Autocomplete max items 7", `"autocompleteMaxVisible": 7`, func(m Model) bool {
			return m.cfg.AutocompleteVisible() == 7 && m.complete.maxVisible == 7
		}},
		{"clear on shrink", "→ Clear on shrink true", `"clearOnShrink": true`, func(m Model) bool { return m.cfg.ClearOnShrink() }},
		{"terminal progress", "→ Terminal progress true", `"showTerminalProgress": true`, func(m Model) bool { return m.cfg.TerminalProgress() }},
		{"quiet startup", "→ Quiet startup true", `"quietStartup": true`, func(m Model) bool { return m.cfg.QuietStartup() }},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("PIGO_CODING_AGENT_DIR", dir)
			m := New(testCfg())
			m = submit(m, "/settings")
			m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(tt.query)})
			m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
			if !tt.ok(m) {
				t.Fatalf("value after cycle:\n%s", m.View())
			}
			if !strings.Contains(m.View(), tt.arrow) {
				t.Fatalf("menu:\n%s", m.View())
			}
			b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), tt.saved) {
				t.Fatalf("saved: %s", b)
			}
		})
	}
}

func TestSettingsHTTPIdleTimeout(t *testing.T) {
	t.Cleanup(func() { ai.SetHTTPIdleTimeout(5 * time.Minute) })
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	ms := 90000
	m := New(testCfg())
	m.cfg.HTTPIdleTimeoutMs = &ms
	if httpIdleLabel(m.cfg) != "90 sec" {
		t.Fatalf("label = %s", httpIdleLabel(m.cfg))
	}
	if nextChoice("90 sec", m.settingChoices("http-idle-timeout")) != "30 sec" {
		t.Fatal("custom idle value should enter the presets")
	}
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("http idle")})
	if !strings.Contains(m.View(), "→ HTTP idle timeout 90 sec") {
		t.Fatalf("menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.HTTPIdleTimeout() != 30*time.Second {
		t.Fatalf("idle = %s", m.cfg.HTTPIdleTimeout())
	}
	if ai.CurrentHTTPIdleTimeout() != 30*time.Second {
		t.Fatalf("process idle = %s", ai.CurrentHTTPIdleTimeout())
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"httpIdleTimeoutMs": 30000`) {
		t.Fatalf("saved: %s", b)
	}
}

func TestSettingsHTTPIdleKeepsProviderTimeout(t *testing.T) {
	t.Cleanup(func() { ai.SetHTTPIdleTimeout(5 * time.Minute) })
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	timeout := 1500
	cfg := testCfg()
	cfg.Retry.Provider = &config.ProviderRetrySettings{TimeoutMs: &timeout}
	m := New(cfg)
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("http idle")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.HTTPIdleTimeout() != 0 {
		t.Fatalf("stored idle = %s", m.cfg.HTTPIdleTimeout())
	}
	if ai.CurrentHTTPIdleTimeout() != 1500*time.Millisecond {
		t.Fatalf("process idle = %s", ai.CurrentHTTPIdleTimeout())
	}
}

func TestSettingsTransportRebindsStream(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	cfg := testCfg()
	user := cfg
	m := New(cfg)
	m.engine = &runtime.Engine{
		Provider: "anthropic",
		Opts: runtime.Options{
			AgentDir:   dir,
			Config:     cfg,
			UserConfig: &user,
		},
	}
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("transport")})
	if !strings.Contains(m.View(), "→ Transport auto") {
		t.Fatalf("menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.Transport != "sse" || m.engine.BoundTransport() != "sse" || m.engine.Stream == nil {
		t.Fatalf("transport=%q bound=%q stream=%v", m.cfg.Transport, m.engine.BoundTransport(), m.engine.Stream != nil)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"transport": "sse"`) {
		t.Fatalf("saved: %s", b)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.Transport != "websocket-cached" || m.engine.BoundTransport() != "websocket-cached" {
		t.Fatalf("transport=%q bound=%q", m.cfg.Transport, m.engine.BoundTransport())
	}
}

func TestSettingsModelThinkingSubmenu(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	sessionThinking := m.cfg.Thinking
	m = submit(m, "/settings")
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("per model")})
	if !strings.Contains(m.View(), "→ Default thinking level per model none") {
		t.Fatalf("menu:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "Per-Model Thinking Level") {
		t.Fatalf("model list:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("claude-sonnet-4-5")})
	if !strings.Contains(m.View(), "→ claude-sonnet-4-5") {
		t.Fatalf("model search:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.View(), "Thinking Level for") {
		t.Fatalf("level list:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "Per-Model Thinking Level") {
		t.Fatalf("esc should return to models:\n%s", m.View())
	}
	if _, err := os.Stat(filepath.Join(dir, "settings.json")); err == nil {
		b, readErr := os.ReadFile(filepath.Join(dir, "settings.json"))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if strings.Contains(string(b), "modelThinkingLevels") {
			t.Fatalf("cancel saved an override: %s", b)
		}
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("low")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.Thinking != sessionThinking {
		t.Fatalf("session thinking changed to %q", m.cfg.Thinking)
	}
	if modelThinkingSummary(m.cfg) != "1 configured" {
		t.Fatalf("summary = %s levels=%v", modelThinkingSummary(m.cfg), m.cfg.ModelThinkingLevels)
	}
	if !strings.Contains(m.View(), "Per-Model Thinking Level") || !strings.Contains(m.View(), "low") {
		t.Fatalf("should stay on the model list:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if !strings.Contains(m.View(), "1 configured") {
		t.Fatalf("settings:\n%s", m.View())
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.ModelThinkingLevels) != 1 {
		t.Fatalf("saved levels = %v", loaded.ModelThinkingLevels)
	}
	var savedLevel string
	for key, level := range loaded.ModelThinkingLevels {
		if !strings.HasSuffix(key, "/claude-sonnet-4-5") || level != "low" {
			t.Fatalf("saved %s=%s", key, level)
		}
		savedLevel = level
	}
	if savedLevel != "low" {
		t.Fatal("missing level")
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("claude-sonnet-4-5")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("clear")})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if modelThinkingSummary(m.cfg) != "none" || m.cfg.Thinking != sessionThinking {
		t.Fatalf("after clear summary=%s thinking=%q", modelThinkingSummary(m.cfg), m.cfg.Thinking)
	}
	loaded, err = config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.ModelThinkingLevel("azure", "claude-sonnet-4-5") != "" || len(loaded.ModelThinkingLevels) != 0 {
		t.Fatalf("cleared levels = %v", loaded.ModelThinkingLevels)
	}
}
