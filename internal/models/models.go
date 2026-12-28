package models

import (
	"strings"

	"github.com/gobwas/glob"
)

// ThinkingLevels is the ordered set of thinking levels.
var ThinkingLevels = []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}

// IsThinkingLevel reports whether s is a known thinking level.
func IsThinkingLevel(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, l := range ThinkingLevels {
		if l == s {
			return true
		}
	}
	return false
}

// NextThinkingLevel cycles thinking levels.
func NextThinkingLevel(current string) string {
	current = strings.ToLower(strings.TrimSpace(current))
	idx := 0
	for i, l := range ThinkingLevels {
		if l == current {
			idx = i
			break
		}
	}
	return ThinkingLevels[(idx+1)%len(ThinkingLevels)]
}

// Model is a known catalog entry used by --list-models and /model.
// Type is chat, image, or classifier. Empty means chat.
type Model struct {
	Provider string `json:"provider,omitempty"`
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	// Rank places this model among similar matches. Lower sorts first; unset is 0.
	// Lookups compare rank across providers.
	Rank int `json:"rank,omitempty"`
	// Label is a short source note shown next to the model, such as "preset".
	Label   string `json:"label,omitempty"`
	Type    string `json:"type,omitempty"`
	API     string `json:"api,omitempty"`
	BaseURL string `json:"baseUrl,omitempty"`
	// Headers are models.json request headers sent for every provider.
	// A listed model replaces this map. Provider headers stay on UserJSONProvider
	// and are applied on the request, so an omitted name keeps the provider value.
	Headers       map[string]string `json:"headers,omitempty"`
	Cost          *Cost             `json:"cost,omitempty"`
	MaxTokens     int               `json:"maxTokens,omitempty"`
	ContextWindow int               `json:"contextWindow,omitempty"`
	Reasoning     *bool             `json:"reasoning,omitempty"`
	Input         []string          `json:"input,omitempty"`
	// Output is the image model's output modalities, such as image and text.
	// Chat image requests ask for text as well when this list includes it.
	Output           []string           `json:"output,omitempty"`
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap,omitempty"`
	Compat           *Compat            `json:"compat,omitempty"`
	PromptCache      *PromptCache       `json:"promptCache,omitempty"`
	InputLimits      *InputLimits       `json:"inputLimits,omitempty"`
	// SamplingParams are free-form OpenAI-compatible request fields
	// (temperature, top_p, top_k, and unknown keys). An empty map is unset.
	SamplingParams map[string]any `json:"samplingParams,omitempty"`
	// SamplingParamsByThinkingLevel overrides SamplingParams for one thinking
	// level on OpenAI-compatible APIs. Keys are thinking levels. A missing or
	// null entry leaves SamplingParams in place. Listed keys replace that
	// level; unlisted keys stay.
	SamplingParamsByThinkingLevel map[string]map[string]any `json:"samplingParamsByThinkingLevel,omitempty"`
}

// InputLimits is per-model provider input metadata from the catalog overlay.
// Only image resize is applied; other limit fields are not interpreted.
type InputLimits struct {
	Images *ImageInputLimits `json:"images,omitempty"`
}

// ImageInputLimits holds the cache-safe resize profile for new images.
type ImageInputLimits struct {
	Resize *ImageResize `json:"resize,omitempty"`
}

// ImageResize is the optional per-model image resize profile.
// Nil fields fall back to the global auto-resize edge (2000px).
type ImageResize struct {
	MaxWidth    *int `json:"maxWidth,omitempty"`
	MaxHeight   *int `json:"maxHeight,omitempty"`
	MaxBytes    *int `json:"maxBytes,omitempty"`
	JPEGQuality *int `json:"jpegQuality,omitempty"`
}

// ModelType is the catalog role. Empty and "chat" are chat models.
func (m Model) ModelType() string {
	switch strings.ToLower(strings.TrimSpace(m.Type)) {
	case "", "chat":
		return "chat"
	default:
		return strings.ToLower(strings.TrimSpace(m.Type))
	}
}

// KnownModelType reports whether a catalog type this build can store.
// Empty is chat. Anything else is skipped on refresh.
func KnownModelType(t string) bool {
	switch strings.ToLower(strings.TrimSpace(t)) {
	case "", "chat", "image", "classifier":
		return true
	default:
		return false
	}
}

// ImageResize reports the model's resize profile, or nil when unset.
func (m Model) ImageResize() *ImageResize {
	if m.InputLimits == nil || m.InputLimits.Images == nil {
		return nil
	}
	return m.InputLimits.Images.Resize
}

// PromptCache is the best-effort prompt-cache lifetime in seconds for each retention tier.
type PromptCache struct {
	Short int `json:"short,omitempty"`
	Long  int `json:"long,omitempty"`
}

// Compat is optional per-model wire-protocol knobs from the catalog overlay.
type Compat struct {
	ThinkingFormat         string `json:"thinkingFormat,omitempty"`
	SupportsMidConvoEffort bool   `json:"supportsMidConvoEffort,omitempty"`
	// SupportsMidConvoSystemMessages keeps later system messages in place.
	// Proxies that reject tool blocks set this without SupportsMidConvoToolChanges.
	SupportsMidConvoSystemMessages bool `json:"supportsMidConvoSystemMessages,omitempty"`
	// SupportsMidConvoToolChanges sends Anthropic tool_addition and tool_removal
	// under the inline-tools beta. It also requires SupportsMidConvoSystemMessages
	// and at least one tool on the first system message.
	SupportsMidConvoToolChanges bool `json:"supportsMidConvoToolChanges,omitempty"`
	// ForceAdaptiveThinking requires Anthropic adaptive thinking.
	// Nil leaves the model on budget thinking. False overrides a builtin true.
	ForceAdaptiveThinking           *bool  `json:"forceAdaptiveThinking,omitempty"`
	SupportsReasoningEffort         bool   `json:"supportsReasoningEffort,omitempty"`
	SupportsExplicitPromptCacheMode bool   `json:"supportsExplicitPromptCacheMode,omitempty"`
	VLLMPriority                    any    `json:"vllmPriority,omitempty"`
	ChatTemplateKwargs              any    `json:"chatTemplateKwargs,omitempty"`
	ChatTemplateArgs                any    `json:"chatTemplateArgs,omitempty"`
	SupportsLongCacheRetention      *bool  `json:"supportsLongCacheRetention,omitempty"`
	SupportsMaxOutputTokens         *bool  `json:"supportsMaxOutputTokens,omitempty"`
	SessionAffinityFormat           string `json:"sessionAffinityFormat,omitempty"`
	SendSessionAffinityHeaders      bool   `json:"sendSessionAffinityHeaders,omitempty"`
	// SupportsToolReferences enables Anthropic-style deferred tools
	// (defer_loading / tool_reference). Fireworks Messages also enable this
	// when Options.Provider is "fireworks", even if this flag is unset.
	SupportsToolReferences bool `json:"supportsToolReferences,omitempty"`
	// SupportsAdditionalTools anchors late tools with Responses additional_tools items.
	SupportsAdditionalTools bool `json:"supportsAdditionalTools,omitempty"`
	// SupportsToolSearch anchors late tools with client-executed Responses tool search.
	// Ignored when SupportsAdditionalTools is set.
	SupportsToolSearch bool `json:"supportsToolSearch,omitempty"`
	// DeferredToolsMode selects Chat Completions deferred-tool wire format.
	// "kimi" inserts a system message carrying the late tool definitions.
	DeferredToolsMode string `json:"deferredToolsMode,omitempty"`
	// SupportsStrictMode gates Chat Completions function.strict.
	// Nil or false keeps the field off. Cerebras never sends it.
	SupportsStrictMode *bool `json:"supportsStrictMode,omitempty"`
	// AllowedFallbackModels is the Anthropic server-side fallback list.
	// A non-empty list is sent as `fallbacks`. Nil or empty omits the field.
	AllowedFallbackModels []FallbackModel `json:"allowedFallbackModels,omitempty"`

	// Anthropic Messages wire switches. Nil means unset and the request
	// builder uses pi's default: eager streaming, tool cache, and temperature
	// on; empty signatures and strict tools off. False overrides a builtin true.
	SupportsEagerToolInputStreaming *bool `json:"supportsEagerToolInputStreaming,omitempty"`
	SupportsCacheControlOnTools     *bool `json:"supportsCacheControlOnTools,omitempty"`
	SupportsTemperature             *bool `json:"supportsTemperature,omitempty"`
	AllowEmptySignature             *bool `json:"allowEmptySignature,omitempty"`
	SupportsStrictTools             *bool `json:"supportsStrictTools,omitempty"`

	// OpenAI Chat Completions wire switches. Nil or empty means unset:
	// the request builder fills provider and baseUrl defaults.
	SupportsStore *bool `json:"supportsStore,omitempty"`
	// SupportsFinishReason reports whether a Chat Completions stream includes
	// finish_reason. Nil means the provider does (the strict default). False
	// infers stop or toolUse when the stream ends without one.
	SupportsFinishReason                        *bool                 `json:"supportsFinishReason,omitempty"`
	SupportsUsageInStreaming                    *bool                 `json:"supportsUsageInStreaming,omitempty"`
	SupportsDeveloperRole                       *bool                 `json:"supportsDeveloperRole,omitempty"`
	MaxTokensField                              string                `json:"maxTokensField,omitempty"`
	RequiresToolResultName                      *bool                 `json:"requiresToolResultName,omitempty"`
	RequiresAssistantAfterToolResult            *bool                 `json:"requiresAssistantAfterToolResult,omitempty"`
	RequiresThinkingAsText                      *bool                 `json:"requiresThinkingAsText,omitempty"`
	RequiresReasoningContentOnAssistantMessages *bool                 `json:"requiresReasoningContentOnAssistantMessages,omitempty"`
	OpenRouterRouting                           map[string]any        `json:"openRouterRouting,omitempty"`
	VercelGatewayRouting                        *VercelGatewayRouting `json:"vercelGatewayRouting,omitempty"`
	ZaiToolStream                               *bool                 `json:"zaiToolStream,omitempty"`
	ThinkingTokenBudgetField                    string                `json:"thinkingTokenBudgetField,omitempty"`
	SupportsThinkingTokenBudget                 *bool                 `json:"supportsThinkingTokenBudget,omitempty"`
	CacheControlFormat                          string                `json:"cacheControlFormat,omitempty"`
}

// VercelGatewayRouting is sent as providerOptions.gateway when only or order is set.
type VercelGatewayRouting struct {
	Only  []string `json:"only,omitempty"`
	Order []string `json:"order,omitempty"`
}

// FallbackModel is one Anthropic server-side fallback target.
type FallbackModel struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Cost     *Cost  `json:"cost,omitempty"`
}

// Cost is catalog pricing in dollars per million tokens.
// Tiers are optional prompt-length rates. A request uses the base rates when
// no tier threshold is exceeded.
type Cost struct {
	Input      float64    `json:"input,omitempty"`
	Output     float64    `json:"output,omitempty"`
	CacheRead  float64    `json:"cacheRead,omitempty"`
	CacheWrite float64    `json:"cacheWrite,omitempty"`
	Tiers      []CostTier `json:"tiers,omitempty"`
}

// CostTier is a request-wide price used when total input exceeds InputTokensAbove.
// Total input is uncached input plus cache read and cache write. Rates are
// dollars per million tokens and are not filled in from the base cost at runtime.
type CostTier struct {
	InputTokensAbove int     `json:"inputTokensAbove,omitempty"`
	Input            float64 `json:"input,omitempty"`
	Output           float64 `json:"output,omitempty"`
	CacheRead        float64 `json:"cacheRead,omitempty"`
	CacheWrite       float64 `json:"cacheWrite,omitempty"`
}

// Spec is a model plus optional thinking override (--models sonnet:high).
type Spec struct {
	Model
	Thinking string
}

// ParseSpec parses "provider/id", "id", and optional ":thinking" (--model).
func ParseSpec(s string) (provider, id, thinking string) {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, ":"); i >= 0 && IsThinkingLevel(s[i+1:]) {
		thinking = strings.ToLower(s[i+1:])
		s = s[:i]
	}
	if prov, rest, ok := strings.Cut(s, "/"); ok && prov != "" && rest != "" {
		return prov, rest, thinking
	}
	return "", s, thinking
}

func (m Model) String() string { return m.Provider + "/" + m.ID }

// ResolvePatterns maps --models patterns onto the catalog (globs + substring).
func ResolvePatterns(patterns []string) []Spec {
	return ResolvePatternsIn(patterns, Catalog())
}

// ResolvePatternsIn maps patterns onto list (same matching as ResolvePatterns).
func ResolvePatternsIn(patterns []string, list []Model) []Spec {
	if len(patterns) == 0 {
		return nil
	}
	var out []Spec
	seen := map[string]bool{}
	for _, raw := range patterns {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		_, _, thinking := ParseSpec(raw)
		pattern := raw
		if thinking != "" {
			if i := strings.LastIndex(raw, ":"); i >= 0 {
				pattern = raw[:i]
			}
		}
		g, gerr := glob.Compile(strings.ToLower(pattern))
		exactID := patternIsExactID(pattern)
		for _, m := range list {
			hay := strings.ToLower(m.Provider + "/" + m.ID)
			var match bool
			if exactID {
				match = hay == strings.ToLower(pattern)
			} else {
				match = strings.Contains(hay, strings.ToLower(pattern)) ||
					strings.Contains(strings.ToLower(m.ID), strings.ToLower(pattern))
				if gerr == nil && g.Match(hay) {
					match = true
				}
			}
			if !match {
				continue
			}
			key := m.Provider + "/" + m.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Spec{Model: m, Thinking: thinking})
		}
	}
	return out
}

// UnmatchedPatterns returns patterns that resolve to no models in list.
func UnmatchedPatterns(patterns []string, list []Model) []string {
	var out []string
	for _, raw := range patterns {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		if len(ResolvePatternsIn([]string{raw}, list)) == 0 {
			out = append(out, raw)
		}
	}
	return out
}

// patternIsExactID is a provider/id with no glob metacharacters.
// Those patterns select that one catalog row. Bare names and globs stay
// substring and glob matches.
func patternIsExactID(pattern string) bool {
	if !strings.Contains(pattern, "/") {
		return false
	}
	return !strings.ContainsAny(pattern, "*?[]")
}

// Cycle returns the next/previous catalog (or scoped) model.
func Cycle(currentProvider, currentID string, scoped []Spec, backward bool) (Spec, bool) {
	list := scoped
	if len(list) == 0 {
		for _, m := range Catalog() {
			list = append(list, Spec{Model: m})
		}
	}
	if len(list) <= 1 {
		return Spec{}, false
	}
	idx := 0
	for i, s := range list {
		if s.Provider == currentProvider && s.ID == currentID {
			idx = i
			break
		}
	}
	next := idx + 1
	if backward {
		next = idx - 1
	}
	n := len(list)
	next = (next%n + n) % n
	return list[next], true
}
