package models

import (
	"math"
	"os"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/llama"
)

func refreshLlama(store CatalogStore) error {
	url := os.Getenv("LLAMA_BASE_URL")
	if url == "" {
		return nil
	}
	c, err := llama.NewClient(url, os.Getenv("LLAMA_API_KEY"))
	if err != nil {
		return err
	}
	return ApplyLlamaCatalog(c, store)
}

// ApplyLlamaCatalog replaces the llama.cpp overlay from a live router client.
func ApplyLlamaCatalog(c *llama.Client, store CatalogStore) error {
	if c == nil {
		return nil
	}
	list, err := c.List(true)
	if err != nil {
		return err
	}
	props, _ := c.Props()
	cached := llamaThinkingCache(store)
	out := make([]Model, 0, len(list))
	for _, m := range list {
		if !llama.Selectable(m, props.ModelsAutoload) {
			continue
		}
		cw := 0
		if n := llama.ContextSize(m); n > 0 && n <= int64(math.MaxInt) {
			cw = int(n)
		}
		base := llama.InferenceURL(c.ServerURL)
		clf := Model{
			Provider:      llama.ProviderID,
			ID:            m.ID,
			Type:          "classifier",
			API:           "llama-cpp-classify",
			BaseURL:       c.ServerURL,
			Input:         []string{"text"},
			ContextWindow: cw,
		}
		if llama.HasOutputModality(m, "decisions") {
			clf.API = "typesafe-system-one"
			clf.BaseURL = base
		}
		if llama.DecisionOnly(m) {
			out = append(out, clf)
			continue
		}
		chat := Model{
			Provider:      llama.ProviderID,
			ID:            m.ID,
			API:           "openai-completions",
			BaseURL:       base,
			ContextWindow: cw,
		}
		applyLlamaThinking(&chat, m, c, cached)
		out = append(out, chat, clf)
	}
	SetRemoteOverlay(llama.ProviderID, out)
	if store != nil {
		_ = store.Write(llama.ProviderID, StoreEntry{Models: out, CheckedAt: time.Now().UnixMilli()})
	}
	return nil
}

// llamaEffortLevels are Pi thinking levels above off, spelled as llama.cpp
// reasoning_effort values.
var llamaEffortLevels = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

func llamaThinkingCache(store CatalogStore) map[string]Model {
	out := map[string]Model{}
	if store != nil {
		if e, ok, err := store.Read(llama.ProviderID); err == nil && ok {
			for _, m := range e.Models {
				if m.ModelType() == "chat" {
					out[m.ID] = m
				}
			}
		}
	}
	for _, m := range remoteOverlay(llama.ProviderID) {
		if m.ModelType() == "chat" {
			out[m.ID] = m
		}
	}
	return out
}

func applyLlamaThinking(chat *Model, m llama.ModelInfo, c *llama.Client, cached map[string]Model) {
	if llama.ModelIsLoaded(m) {
		props, err := c.ModelProps(m.ID)
		if err == nil {
			applyLlamaThinkingFields(chat, llamaThinkingFromProps(props))
			return
		}
	}
	if prev, ok := cached[m.ID]; ok && llamaThinkingKnown(prev) {
		applyLlamaThinkingFields(chat, prev)
		return
	}
	off := false
	chat.Reasoning = &off
}

func llamaThinkingKnown(m Model) bool {
	return m.Reasoning != nil || len(m.ThinkingLevelMap) > 0 || (m.Compat != nil && m.Compat.ThinkingFormat != "")
}

func applyLlamaThinkingFields(chat *Model, src Model) {
	chat.Reasoning = cloneBool(src.Reasoning)
	chat.ThinkingLevelMap = cloneThinkingMap(src.ThinkingLevelMap)
	if src.Compat != nil {
		chat.Compat = cloneCompat(src.Compat)
	}
}

func llamaThinkingFromProps(props llama.ServerProps) Model {
	if llamaHasEffortLevel(props.ReasoningEffortLevels) {
		thinking := map[string]*string{}
		if llamaHasLevel(props.ReasoningEffortLevels, "none") {
			none := "none"
			thinking["off"] = &none
		}
		for _, level := range llamaEffortLevels {
			if llamaHasLevel(props.ReasoningEffortLevels, level) {
				v := level
				thinking[level] = &v
				continue
			}
			thinking[level] = nil
		}
		on := true
		return Model{
			Reasoning:        &on,
			ThinkingLevelMap: thinking,
			Compat: &Compat{
				ThinkingFormat: "chat-template",
				ChatTemplateKwargs: map[string]any{
					"enable_thinking":  map[string]any{"$var": "thinking.enabled"},
					"reasoning_effort": map[string]any{"$var": "thinking.effort"},
				},
			},
		}
	}
	if strings.Contains(props.ChatTemplate, "enable_thinking") {
		on := true
		off, medium := "off", "medium"
		return Model{
			Reasoning: &on,
			ThinkingLevelMap: map[string]*string{
				"off": &off, "minimal": nil, "low": nil, "medium": &medium, "high": nil, "xhigh": nil,
			},
			Compat: &Compat{ThinkingFormat: "qwen-chat-template"},
		}
	}
	off := false
	return Model{Reasoning: &off}
}

func llamaHasEffortLevel(levels []string) bool {
	for _, level := range llamaEffortLevels {
		if llamaHasLevel(levels, level) {
			return true
		}
	}
	return false
}

func llamaHasLevel(levels []string, want string) bool {
	for _, level := range levels {
		if level == want {
			return true
		}
	}
	return false
}

func cloneThinkingMap(in map[string]*string) map[string]*string {
	if in == nil {
		return nil
	}
	out := make(map[string]*string, len(in))
	for k, v := range in {
		if v == nil {
			out[k] = nil
			continue
		}
		s := *v
		out[k] = &s
	}
	return out
}
