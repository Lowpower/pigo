package models

import (
	"encoding/json"
	"sort"
	"strings"
)

// QwenTokenPlanProviderIDs are the four Token Plan catalog providers.
func QwenTokenPlanProviderIDs() []string {
	return []string{
		"qwen-token-plan",
		"qwen-token-plan-cn",
		"qwen-token-plan-individual",
		"qwen-token-plan-individual-cn",
	}
}

func qwenIndividualModelIDs() map[string]bool {
	return map[string]bool{
		"deepseek-v4-flash-0731":   true,
		"deepseek-v4-pro":          true,
		"deepseek-v4-pro-0813":     true,
		"deepseek-v4.1-flash":      true,
		"deepseek-v4.1-flash-1017": true,
		"glm-5.2":                  true,
		"glm-5.3":                  true,
		"qwen3.6-flash":            true,
		"qwen3.7-max":              true,
		"qwen3.7-plus":             true,
		"qwen3.8-flash":            true,
		"qwen3.8-max":              true,
		"qwen4-max":                true,
	}
}

func qwenIndividualProvider(id string) bool {
	return id == "qwen-token-plan-individual" || id == "qwen-token-plan-individual-cn"
}

// FromDevQwenTokenPlan converts one Alibaba Token Plan models.dev object into
// catalog rows with Qwen thinking compat. Individual providers keep the
// documented personal-plan allowlist.
func FromDevQwenTokenPlan(providerID, api string, raw []byte) ([]Model, error) {
	var keyed map[string]modelsDevModel
	if err := json.Unmarshal(raw, &keyed); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(keyed))
	for id := range keyed {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	allow := qwenIndividualModelIDs()
	out := make([]Model, 0, len(ids))
	for _, key := range ids {
		src := keyed[key]
		if src.ID == "" {
			src.ID = key
		}
		if strings.EqualFold(src.Status, "deprecated") {
			continue
		}
		if skipModelsDev(src) {
			continue
		}
		if qwenIndividualProvider(providerID) && !allow[src.ID] {
			continue
		}
		reasoning := src.Reasoning
		m := Model{
			Provider:      providerID,
			ID:            src.ID,
			Name:          src.Name,
			API:           api,
			MaxTokens:     src.Limit.Output,
			ContextWindow: src.Limit.Context,
			Reasoning:     &reasoning,
			Input:         append([]string(nil), src.Modalities.Input...),
		}
		if src.Cost != nil {
			m.Cost = &Cost{
				Input:      src.Cost.Input,
				Output:     src.Cost.Output,
				CacheRead:  src.Cost.CacheRead,
				CacheWrite: src.Cost.CacheWrite,
				Tiers:      contextCostTiers(src.Cost),
			}
		}
		applyQwenTokenPlanThinking(&m, src)
		out = append(out, m)
	}
	return out, nil
}

func applyQwenTokenPlanThinking(m *Model, src modelsDevModel) {
	if m.Reasoning == nil || !*m.Reasoning {
		return
	}
	off := false
	compat := &Compat{
		ThinkingFormat:          "qwen",
		SupportsStore:           &off,
		SupportsReasoningEffort: true,
	}
	effort := effortValues(src.ReasoningOptions)
	var levelMap map[string]*string
	switch {
	case effort != nil:
		levelMap = effortThinkingLevelMap(effort)
		if mapped, ok := levelMap["off"]; ok && mapped == nil && hasReasonOption(src.ReasoningOptions, "toggle") {
			delete(levelMap, "off")
		}
	case src.ID == "glm-5.1":
		levelMap = qwenEffortFallback()
	}
	if levelMap != nil {
		m.ThinkingLevelMap = levelMap
		m.Compat = compat
		return
	}
	compat.SupportsReasoningEffort = false
	if hasBudgetRange(src.ReasoningOptions) {
		compat.ThinkingTokenBudgetField = "thinking_budget"
	}
	m.Compat = compat
}

func qwenEffortFallback() map[string]*string {
	high, maxLevel := "high", "max"
	return map[string]*string{
		"minimal": nil,
		"low":     nil,
		"medium":  nil,
		"high":    &high,
		"xhigh":   nil,
		"max":     &maxLevel,
	}
}

func hasReasonOption(opts []modelsDevReasonOption, kind string) bool {
	for _, opt := range opts {
		if strings.EqualFold(opt.Type, kind) {
			return true
		}
	}
	return false
}

func hasBudgetRange(opts []modelsDevReasonOption) bool {
	for _, opt := range opts {
		if strings.EqualFold(opt.Type, "budget_tokens") && opt.Max != nil {
			return true
		}
	}
	return false
}
