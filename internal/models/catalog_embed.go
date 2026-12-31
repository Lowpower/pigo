package models

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// catalogJSON is the offline model catalog.
// Snapshot of https://models.dev/api.json.
// Upstream data is MIT licensed, Copyright (c) 2025 models.dev.
// Regenerate with: go run ./internal/models/cataloggen
//
//go:embed catalog.json
var catalogJSON []byte

// catalogFile is the embedded snapshot. sha256 is the models.dev api.json body.
type catalogFile struct {
	License   string             `json:"license"`
	Copyright string             `json:"copyright"`
	Source    string             `json:"source"`
	SHA256    string             `json:"sha256"`
	Providers map[string][]Model `json:"providers"`
}

func loadCatalogFile() (catalogFile, error) {
	var file catalogFile
	if err := json.Unmarshal(catalogJSON, &file); err != nil {
		return catalogFile{}, fmt.Errorf("parse embedded catalog: %w", err)
	}
	return file, nil
}

func applyEmbeddedCatalog() error {
	file, err := loadCatalogFile()
	if err != nil {
		return err
	}
	if gateway, ok := file.Providers["cloudflare-ai-gateway"]; ok {
		// models.dev lists dotted Claude ids. The Anthropic passthrough only
		// accepts dashed ids, so rewrite them when the snapshot loads.
		gateway = dashCloudflareAnthropicIDs(gateway)
		file.Providers["cloudflare-ai-gateway"] = AppendGatewayWorkersAI(gateway, file.Providers["cloudflare-workers-ai"])
	}
	for id, list := range file.Providers {
		spec, ok := LookupProvider(id)
		if !ok || len(list) == 0 {
			continue
		}
		prepared := make([]Model, len(list))
		copy(prepared, list)
		models := HideMiniMaxLegacyModels(id, prepared)
		models = EnsureAntLingOfflineDefault(id, spec, models)
		for i := range models {
			models[i].Provider = id
			if models[i].API == "" {
				models[i].API = spec.DefaultAPI
			}
			models[i] = annotateBuiltin(models[i])
		}
		spec.Models = annotateClaudeFallbacks(id, models)
		RegisterProvider(spec)
	}
	return nil
}

// openAIMidConvoEffortModels are the GPT-6 ids that accept configuration_update
// on the OpenAI Responses API. pi v1.3.0 stamps the same set.
var openAIMidConvoEffortModels = map[string]struct{}{
	"gpt-6-astra": {},
	"gpt-6-luna":  {},
	"gpt-6-sol":   {},
	"gpt-6.1-sol": {},
}

// annotateBuiltin keeps pigo policy that models.dev does not publish.
func annotateBuiltin(m Model) Model {
	if m.Provider == "anthropic" && m.PromptCache == nil {
		m.PromptCache = anthropicPromptCache()
	}
	bare := m.Compat == nil
	if openAIMidConvoEffort(m) {
		if m.Compat == nil {
			m.Compat = &Compat{}
		}
		m.Compat.SupportsMidConvoEffort = true
	}
	if m.Provider == "openai" && m.ID == "gpt-6-astra" && bare {
		if m.Compat == nil {
			m.Compat = &Compat{}
		}
		m.Compat.SupportsExplicitPromptCacheMode = true
	}
	m = annotateXiaomiThinking(m)
	m = annotateAntLingThinking(m)
	m = annotateMiniMaxEffort(m)
	m = annotateOpenCodeGoMiniMax(m)
	m = dropAnthropicDisabledOff(m)
	m = annotateMidConvoSystem(m)
	m = annotateDeepSeekFlashSystem(m)
	m = annotateClaudeMidConvoEffort(m)
	return annotateAzureFoundryChat(fillOpus55ThinkingLevels(applyOpenRouterReasoning(m, true)))
}

// pi v1.10.0 Claude mid-conversation system messages.
// Dated snapshots (-YYYYMMDD) are included. Vertex ids with @ are not.
var (
	anthropicOpusMidConvo  = regexp.MustCompile(`^claude-opus-(?:4[.-]8|5(?:[.-]5)?)(?:-\d{8})?$`)
	anthropic55MidConvo    = regexp.MustCompile(`^claude-(?:sonnet|haiku)-5[.-]5(?:-\d{8})?$`)
	anthropicFableMidConvo = regexp.MustCompile(`^claude-(?:fable|mythos)-5(?:[.-][12])?(?:-\d{8})?$`)
	anthropicOpusEffort    = regexp.MustCompile(`^claude-opus-(?:5|5[.-]5)(?:-\d{8})?$`)
	anthropic55Effort      = regexp.MustCompile(`^claude-(?:sonnet|haiku)-5[.-]5(?:-\d{8})?$`)
	anthropicFableEffort   = regexp.MustCompile(`^claude-(?:fable|mythos)-5[.-][12](?:-\d{8})?$`)
)

// anthropicFallbackIDs is the pi v1.10.0 Anthropic server-side fallback table.
var anthropicFallbackIDs = map[string][]string{
	"claude-fable-5":   {"claude-opus-4-8", "claude-opus-5"},
	"claude-fable-5-2": {"claude-opus-4-8", "claude-opus-5"},
	"claude-opus-5":    {"claude-opus-4-8"},
}

func anthropicMidConvoSystemModel(id string) bool {
	return anthropicOpusMidConvo.MatchString(id) || anthropic55MidConvo.MatchString(id) || anthropicFableMidConvo.MatchString(id)
}

// annotateMidConvoSystem stamps pi v1.3.0 mid-conversation system flags.
// The anthropic provider also gets tool changes. OpenCode and GitHub Copilot
// forward system text but reject tool_addition and tool_removal.
func annotateMidConvoSystem(m Model) Model {
	if !anthropicMidConvoSystemModel(m.ID) {
		return m
	}
	switch m.Provider {
	case "anthropic", "opencode", "github-copilot":
	default:
		return m
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	}
	m.Compat.SupportsMidConvoSystemMessages = true
	if m.Provider == "anthropic" {
		m.Compat.SupportsMidConvoToolChanges = true
	}
	return m
}

// annotateDeepSeekFlashSystem keeps later prompt updates in place.
// deepseek-v4-pro moves those messages into the leading prompt, so it stays off.
func annotateDeepSeekFlashSystem(m Model) Model {
	if m.Provider != "deepseek" || m.ID != "deepseek-flash" {
		return m
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	}
	m.Compat.SupportsMidConvoSystemMessages = true
	return m
}

func bareClaudeID(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	id = strings.TrimPrefix(id, "~")
	id = strings.TrimPrefix(id, "anthropic/")
	return id
}

func claudeMidConvoEffortID(id string) bool {
	id = bareClaudeID(id)
	return anthropicOpusEffort.MatchString(id) || anthropic55Effort.MatchString(id) || anthropicFableEffort.MatchString(id)
}

func claudeEffortProvider(m Model) bool {
	switch m.Provider {
	case "anthropic", "github-copilot", "opencode", "opencode-go", "cloudflare-ai-gateway", "vercel-ai-gateway":
		return true
	default:
		return m.API == "anthropic-messages"
	}
}

// annotateClaudeMidConvoEffort stamps pi v1.10.0 per-message effort.
// Fable 5 stays off. OpenRouter Claude remains on openai-completions.
func annotateClaudeMidConvoEffort(m Model) Model {
	if !claudeEffortProvider(m) || !claudeMidConvoEffortID(m.ID) {
		return m
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	}
	m.Compat.SupportsMidConvoEffort = true
	return m
}

func annotateClaudeFallbacks(provider string, list []Model) []Model {
	if provider != "anthropic" || len(list) == 0 {
		return list
	}
	byID := make(map[string]Model, len(list))
	for _, m := range list {
		byID[m.ID] = m
	}
	out := append([]Model(nil), list...)
	for i, m := range out {
		ids, ok := anthropicFallbackIDs[m.ID]
		if !ok {
			continue
		}
		if m.Compat != nil && len(m.Compat.AllowedFallbackModels) > 0 {
			continue
		}
		if m.Compat != nil && m.Compat.SupportsMidConvoEffort {
			kept := make([]string, 0, len(ids))
			for _, id := range ids {
				if claudeMidConvoEffortID(id) {
					kept = append(kept, id)
				}
			}
			ids = kept
		}
		fallbacks := make([]FallbackModel, 0, len(ids))
		for _, id := range ids {
			fb, ok := byID[id]
			if !ok {
				continue
			}
			fallbacks = append(fallbacks, FallbackModel{Provider: provider, Model: id, Cost: cloneCost(fb.Cost)})
		}
		if len(fallbacks) == 0 {
			continue
		}
		if m.Compat == nil {
			m.Compat = &Compat{}
		} else {
			cloned := *m.Compat
			m.Compat = &cloned
		}
		m.Compat.AllowedFallbackModels = fallbacks
		out[i] = m
	}
	return out
}

func cloneCost(in *Cost) *Cost {
	if in == nil {
		return nil
	}
	out := *in
	if in.Tiers != nil {
		out.Tiers = append([]CostTier(nil), in.Tiers...)
	}
	return &out
}

// hiddenMiniMaxModelIDs are the older MiniMax direct-provider rows pi keeps
// off the builtin catalog. User models.json entries still overlay them.
var hiddenMiniMaxModelIDs = map[string]struct{}{
	"MiniMax-M2":             {},
	"MiniMax-M2.1":           {},
	"MiniMax-M2.5":           {},
	"MiniMax-M2.5-highspeed": {},
}

// HideMiniMaxLegacyModels drops the hidden MiniMax ids from a builtin list.
func HideMiniMaxLegacyModels(provider string, list []Model) []Model {
	if provider != "minimax" && provider != "minimax-cn" {
		return list
	}
	out := make([]Model, 0, len(list))
	for _, m := range list {
		if _, hidden := hiddenMiniMaxModelIDs[m.ID]; hidden {
			continue
		}
		out = append(out, m)
	}
	return out
}

// EnsureAntLingOfflineDefault keeps the current ant-ling DefaultID resolvable
// when models.dev no longer lists it. Issue 573 owns switching that default.
func EnsureAntLingOfflineDefault(provider string, spec ProviderSpec, list []Model) []Model {
	if provider != "ant-ling" || spec.DefaultID == "" {
		return list
	}
	for _, m := range list {
		if m.ID == spec.DefaultID {
			return list
		}
	}
	reasoning := true
	return append(list, Model{
		Provider:      provider,
		ID:            spec.DefaultID,
		Name:          spec.DefaultID,
		API:           spec.DefaultAPI,
		ContextWindow: 262144,
		MaxTokens:     32768,
		Reasoning:     &reasoning,
		Input:         []string{"text"},
	})
}

// annotateMiniMaxEffort sends adaptive thinking with output_config.effort.
// pi v1.10.0 stamps forceAdaptiveThinking on MiniMax rows that publish effort.
func annotateMiniMaxEffort(m Model) Model {
	if m.Provider != "minimax" && m.Provider != "minimax-cn" {
		return m
	}
	if len(m.ThinkingLevelMap) == 0 {
		return m
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	} else {
		cloned := *m.Compat
		m.Compat = &cloned
	}
	on := true
	m.Compat.ForceAdaptiveThinking = &on
	return m
}

// annotateAntLingThinking limits Ling models to off and high.
// Thinking is toggled with thinking.type; reasoning_effort is ignored.
func annotateAntLingThinking(m Model) Model {
	if m.Provider != "ant-ling" {
		return m
	}
	if m.Reasoning == nil || !*m.Reasoning {
		return m
	}
	off, high := "off", "high"
	m.ThinkingLevelMap = map[string]*string{
		"off":     &off,
		"minimal": nil,
		"low":     nil,
		"medium":  nil,
		"high":    &high,
		"xhigh":   nil,
		"max":     nil,
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	} else {
		cloned := *m.Compat
		m.Compat = &cloned
	}
	m.Compat.ThinkingFormat = "deepseek"
	m.Compat.SupportsReasoningEffort = false
	return m
}

// annotateXiaomiThinking limits MiMo to the documented on/off toggle.
// pi v1.3.0 exposes only off and high and sends thinking.type, not reasoning_effort.
func annotateXiaomiThinking(m Model) Model {
	switch m.Provider {
	case "xiaomi", "xiaomi-token-plan-cn", "xiaomi-token-plan-ams", "xiaomi-token-plan-sgp":
	default:
		return m
	}
	if m.Reasoning == nil || !*m.Reasoning {
		return m
	}
	off, high := "off", "high"
	m.ThinkingLevelMap = map[string]*string{
		"off":     &off,
		"minimal": nil,
		"low":     nil,
		"medium":  nil,
		"high":    &high,
		"xhigh":   nil,
		"max":     nil,
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	}
	m.Compat.ThinkingFormat = "deepseek"
	m.Compat.SupportsReasoningEffort = false
	replay := true
	m.Compat.RequiresReasoningContentOnAssistantMessages = &replay
	return m
}

// annotateOpenCodeGoMiniMax routes MiniMax M2.7 through Anthropic Messages.
// OpenCode Go rejects that model on the OpenAI-compatible protocol.
func annotateOpenCodeGoMiniMax(m Model) Model {
	if m.Provider == "opencode-go" && m.ID == "minimax-m2.7" {
		m.API = "anthropic-messages"
	}
	return m
}

// dropAnthropicDisabledOff keeps off available on Haiku 5.5 and Opus 5.
// Those models accept thinking disabled. Opus 5.5 keeps a null off entry.
func dropAnthropicDisabledOff(m Model) Model {
	if m.API != "anthropic-messages" || !anthropicDisabledOffModel(m.ID) {
		return m
	}
	mapped, ok := m.ThinkingLevelMap["off"]
	if !ok || mapped != nil {
		return m
	}
	next := make(map[string]*string, len(m.ThinkingLevelMap)-1)
	for k, v := range m.ThinkingLevelMap {
		if k == "off" {
			continue
		}
		next[k] = v
	}
	m.ThinkingLevelMap = next
	return m
}

func anthropicDisabledOffModel(id string) bool {
	id = strings.TrimPrefix(id, "anthropic/")
	switch id {
	case "claude-haiku-5-5", "claude-haiku-5.5", "claude-opus-5":
		return true
	default:
		return false
	}
}

// dashCloudflareAnthropicIDs rewrites anthropic/claude-opus-5.5 to
// anthropic/claude-opus-5-5. workers-ai/ and openai/ rows stay dotted.
func dashCloudflareAnthropicIDs(list []Model) []Model {
	for i := range list {
		if strings.HasPrefix(list[i].ID, "anthropic/") {
			list[i].ID = strings.ReplaceAll(list[i].ID, ".", "-")
		}
	}
	return list
}

// annotateAzureFoundryChat routes the one built-in Foundry chat model.
// pi v1.3.0 keeps every other Azure row on the Responses API. The thinking
// map drops levels Foundry rejects, and ClampThinking then sends max as high.
// models.dev does not publish this split, so cataloggen must not wipe it.
func annotateAzureFoundryChat(m Model) Model {
	if m.Provider != "azure" || m.ID != "deepseek-v4-pro" {
		return m
	}
	m.API = "openai-completions"
	low, medium, high := "low", "medium", "high"
	m.ThinkingLevelMap = map[string]*string{
		"minimal": nil,
		"low":     &low,
		"medium":  &medium,
		"high":    &high,
		"xhigh":   nil,
		"max":     nil,
	}
	if m.Compat == nil {
		m.Compat = &Compat{}
	}
	off := false
	m.Compat.SupportsDeveloperRole = &off
	m.Compat.SupportsLongCacheRetention = &off
	return m
}

// openAIMidConvoEffort reports whether this builtin row should keep the prompt
// cache across thinking-level changes. Only the openai provider's Responses
// models are marked; Azure, Codex, and proxies stay off.
func openAIMidConvoEffort(m Model) bool {
	if m.Provider != "openai" {
		return false
	}
	if m.API != "" && m.API != "openai-responses" {
		return false
	}
	_, ok := openAIMidConvoEffortModels[m.ID]
	return ok
}

// AppendGatewayWorkersAI copies the Workers AI catalog onto the AI Gateway
// under the workers-ai/ prefix. models.dev omits those gateway rows; pi keeps
// them by mirroring, and serves them through openai-completions.
func AppendGatewayWorkersAI(gateway, workers []Model) []Model {
	if len(workers) == 0 {
		return gateway
	}
	seen := make(map[string]struct{}, len(gateway)+len(workers))
	out := make([]Model, 0, len(gateway)+len(workers))
	for _, m := range gateway {
		seen[m.ID] = struct{}{}
		out = append(out, m)
	}
	for _, src := range workers {
		id := "workers-ai/" + src.ID
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		m := src
		m.Provider = "cloudflare-ai-gateway"
		m.ID = id
		m.API = "openai-completions"
		m.BaseURL = ""
		m.Input = append([]string(nil), src.Input...)
		if src.ThinkingLevelMap != nil {
			cloned := make(map[string]*string, len(src.ThinkingLevelMap))
			for k, v := range src.ThinkingLevelMap {
				cloned[k] = v
			}
			m.ThinkingLevelMap = cloned
		}
		out = append(out, m)
	}
	return out
}

// CatalogDefaultOK reports whether providerID's default model is in list
// with a non-zero context window and max tokens.
func CatalogDefaultOK(providerID, defaultID string, list []Model) error {
	for _, m := range list {
		if m.ID != defaultID {
			continue
		}
		if m.ContextWindow <= 0 || m.MaxTokens <= 0 {
			return fmt.Errorf("%s/%s contextWindow=%d maxTokens=%d", providerID, defaultID, m.ContextWindow, m.MaxTokens)
		}
		return nil
	}
	return fmt.Errorf("%s default %q is not in the catalog", providerID, defaultID)
}
