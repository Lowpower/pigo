package tui

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/models"
)

const (
	settingsModelList  = "model-thinking"
	settingsModelLevel = "model-level"
	noModelThinkingID  = "__none__"
	clearModelThinking = "__clear__"
)

var thinkingLevelDesc = map[string]string{
	"off":     "No reasoning",
	"minimal": "Very brief reasoning (~1k tokens)",
	"low":     "Light reasoning (~2k tokens)",
	"medium":  "Moderate reasoning (~8k tokens)",
	"high":    "Deep reasoning (~16k tokens)",
	"xhigh":   "Extra-high reasoning (~32k tokens)",
	"max":     "Maximum reasoning",
}

func (m *Model) openModelThinkingMenu() {
	keep := m.settings.modelKey
	m.settings.sub = settingsModelList
	m.settings.modelKey = ""
	items := m.modelThinkingItems()
	selected := ""
	if len(items) > 0 {
		selected = items[0].ID
	}
	if keep != "" && keep != noModelThinkingID {
		selected = keep
	}
	m.showSettingsSub("Per-Model Thinking Level", "Select a model to configure. Enter select · Esc back", selected, items)
}

func (m *Model) openModelLevelMenu(key string) {
	m.settings.sub = settingsModelLevel
	m.settings.modelKey = key
	mod, ok := m.modelByKey(key)
	level := ""
	title := "Thinking Level"
	if ok {
		level = m.cfg.ModelThinkingLevel(mod.Provider, mod.ID)
		title = "Thinking Level for " + mod.ID + " [" + mod.Provider + "]"
	}
	items := thinkingLevelItems(mod, level, ok)
	selected := level
	if (selected == "" || !ok) && len(items) > 0 {
		selected = items[0].ID
	}
	m.showSettingsSub(title, "Select the default thinking level for this model. Enter select · Esc back", selected, items)
}

func (m *Model) modelThinkingAction(act string) tea.Cmd {
	switch act {
	case "cancel":
		m.closeSettingsSub("model-thinking")
		return nil
	case "confirm":
		it, ok := m.settings.current()
		if !ok || it.ID == noModelThinkingID {
			return nil
		}
		m.openModelLevelMenu(it.ID)
	}
	return nil
}

func (m *Model) modelLevelAction(act string) tea.Cmd {
	switch act {
	case "cancel":
		m.openModelThinkingMenu()
		return nil
	case "confirm":
		it, ok := m.settings.current()
		if !ok {
			return nil
		}
		provider, id, ok := splitModelKey(m.settings.modelKey)
		if !ok {
			return nil
		}
		if it.ID == clearModelThinking {
			m.writeModelThinking(provider, id, "", true)
		} else {
			m.writeModelThinking(provider, id, it.ID, false)
		}
		m.openModelThinkingMenu()
	}
	return nil
}

func (m *Model) writeModelThinking(provider, id, level string, remove bool) {
	key := provider + "/" + id
	update := func(levels map[string]string) map[string]string {
		next := make(map[string]string, len(levels)+1)
		for k, v := range levels {
			if k != key {
				next[k] = v
			}
		}
		if !remove {
			next[key] = level
		}
		return next
	}
	m.cfg.ModelThinkingLevels = update(m.cfg.ModelThinkingLevels)
	if m.engine != nil && m.engine.Opts.UserConfig != nil {
		m.engine.Opts.UserConfig.ModelThinkingLevels = update(m.engine.Opts.UserConfig.ModelThinkingLevels)
	} else if m.engine != nil {
		m.engine.Opts.Config.ModelThinkingLevels = m.cfg.ModelThinkingLevels
	}
	m.persistSettings()
}

func (m Model) modelThinkingItems() []pickerItem {
	list := m.catalogModels()
	if len(list) == 0 {
		return []pickerItem{{
			ID:    noModelThinkingID,
			Label: "No models available",
			Aux:   "Log in to a provider or configure an API key first",
		}}
	}
	curProv, curID, defProv, defID := m.modelAnchor()
	picker := modelPicker{currentProv: curProv, currentID: curID, defaultProv: defProv, defaultID: defID}
	items := make([]pickerItem, 0, len(list))
	for _, mod := range list {
		key := mod.Provider + "/" + mod.ID
		meta := "[" + mod.Provider + "]"
		aux := ""
		if lvl := m.cfg.ModelThinkingLevel(mod.Provider, mod.ID); lvl != "" {
			aux = lvl
			meta += " " + lvl
		}
		items = append(items, pickerItem{ID: key, Label: mod.ID, Meta: meta, Aux: aux})
	}
	return sortModelItems(items, picker)
}

func (m Model) modelAnchor() (curProv, curID, defProv, defID string) {
	defProv = m.cfg.ResolvedProvider()
	defID = m.cfg.ResolvedModel()
	curProv, curID = defProv, defID
	if m.engine != nil && m.engine.Provider != "" {
		curProv = m.engine.Provider
	}
	if m.engine != nil {
		if id := m.engine.Opts.Config.ResolvedModel(); id != "" {
			curID = id
		}
	}
	return curProv, curID, defProv, defID
}

func (m Model) modelByKey(key string) (models.Model, bool) {
	provider, id, ok := splitModelKey(key)
	if !ok {
		return models.Model{}, false
	}
	for _, mod := range m.catalogModels() {
		if mod.Provider == provider && mod.ID == id {
			return mod, true
		}
	}
	return models.Model{}, false
}

func thinkingLevelItems(mod models.Model, active string, ok bool) []pickerItem {
	if !ok {
		return nil
	}
	levels := mod.ThinkingLevelsFor()
	items := make([]pickerItem, 0, len(levels)+1)
	for _, level := range levels {
		label := level
		if level == active {
			label = "✓ " + level
		}
		items = append(items, pickerItem{ID: level, Label: label, Aux: thinkingLevelDesc[level]})
	}
	if active != "" {
		items = append(items, pickerItem{
			ID:    clearModelThinking,
			Label: "(clear override)",
			Aux:   "Remove the saved level for this model",
		})
	}
	return items
}

func splitModelKey(key string) (provider, id string, ok bool) {
	provider, id, ok = strings.Cut(key, "/")
	if !ok || provider == "" || id == "" {
		return "", "", false
	}
	return provider, id, true
}
