package models

import (
	"sort"
	"strings"
	"sync"
)

// ProviderSpec is a registerable provider: catalog, default API, and optional hooks.
type ProviderSpec struct {
	ID         string
	Env        []string
	BaseURL    string
	DefaultAPI string
	DefaultID  string
	Models     []Model
	// Name is the login/API-key prompt label; empty uses "<id> API key".
	Name string
	// Headers are default request headers merged in StreamFor (caller wins).
	Headers map[string]string
	// FilterModels optionally restricts catalog (e.g. GitHub Copilot).
	FilterModels func([]Model) []Model
	// RefreshModels optionally pulls a remote/dynamic catalog into store.
	RefreshModels func(store CatalogStore) error
	// RadiusGateway is the models.json oauth:radius gateway.
	// Empty on the built-in radius provider, which reads RadiusGateway() instead.
	RadiusGateway string
}

var (
	regMu     sync.Mutex
	providers = map[string]ProviderSpec{}
	regOrder  []string
)

// RegisterProvider adds or replaces a provider in the catalog registry.
func RegisterProvider(p ProviderSpec) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, ok := providers[p.ID]; !ok {
		regOrder = append(regOrder, p.ID)
	}
	providers[p.ID] = p
}

// UnregisterProvider removes a dynamically registered provider.
func UnregisterProvider(id string) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, ok := providers[id]; !ok {
		return
	}
	delete(providers, id)
	out := regOrder[:0]
	for _, existing := range regOrder {
		if existing != id {
			out = append(out, existing)
		}
	}
	regOrder = out
}

// LookupProvider returns a registered provider spec.
func LookupProvider(id string) (ProviderSpec, bool) {
	regMu.Lock()
	defer regMu.Unlock()
	p, ok := providers[id]
	return p, ok
}

// ProviderIDs returns registered provider ids in registration order.
func ProviderIDs() []string {
	regMu.Lock()
	defer regMu.Unlock()
	out := make([]string, len(regOrder))
	copy(out, regOrder)
	return out
}

// Lookup finds a catalog model by provider and id.
func Lookup(provider, id string) (Model, bool) {
	for _, m := range Catalog() {
		if m.Provider == provider && m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// CacheReadPerToken is catalog cache-read dollars per token, or 0.
func CacheReadPerToken(provider, id string) float64 {
	m, ok := Lookup(provider, id)
	if !ok || m.Cost == nil {
		return 0
	}
	return m.Cost.CacheRead / 1_000_000
}

// MaxTokens is the catalog output cap, or 0 when unknown.
func MaxTokens(provider, id string) int {
	m, ok := Lookup(provider, id)
	if !ok || m.MaxTokens <= 0 {
		return 0
	}
	return m.MaxTokens
}

// DefaultAPI is the API used when a model id is not in the catalog.
func DefaultAPI(provider string) string {
	if p, ok := LookupProvider(provider); ok && p.DefaultAPI != "" {
		return p.DefaultAPI
	}
	return ""
}

// DefaultID is the preferred model id for a provider.
func DefaultID(provider string) string {
	if p, ok := LookupProvider(provider); ok && p.DefaultID != "" {
		return p.DefaultID
	}
	return ""
}

// APIFor returns the catalog API for provider/model, else the provider default.
func APIFor(provider, id string) string {
	if m, ok := Lookup(provider, id); ok && m.API != "" {
		return m.API
	}
	return DefaultAPI(provider)
}

// Catalog is the chat model list (built-in plus overlay).
// Image and classifier rows stay out of /model and --list-models.
func Catalog() []Model {
	return modelsOfType(AllModels(), "chat")
}

// AllModels is every known model type.
func AllModels() []Model {
	regMu.Lock()
	specs := make([]ProviderSpec, 0, len(regOrder))
	for _, id := range regOrder {
		specs = append(specs, providers[id])
	}
	regMu.Unlock()

	var out []Model
	seen := map[string]bool{}
	for _, p := range specs {
		list := append([]Model(nil), p.Models...)
		list = applyOverlays(p.ID, list)
		if p.FilterModels != nil {
			list = p.FilterModels(list)
		}
		for _, m := range list {
			if m.Provider == "" {
				m.Provider = p.ID
			}
			if m.API == "" {
				m.API = p.DefaultAPI
			}
			if !KnownModelType(m.Type) {
				continue
			}
			key := m.Provider + "/" + m.ModelType() + "/" + m.ID
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, m)
		}
	}
	return out
}

// OfType returns models of one type. "chat" includes rows with no type.
func OfType(kind string) []Model {
	return modelsOfType(AllModels(), kind)
}

// ModelOfType finds one model by type, provider, and id.
func ModelOfType(kind, provider, id string) (Model, bool) {
	for _, m := range OfType(kind) {
		if m.Provider == provider && m.ID == id {
			return m, true
		}
	}
	return Model{}, false
}

// AvailableOfType returns models of one type whose provider is authenticated.
func AvailableOfType(kind string, authenticated []string) []Model {
	allow := map[string]bool{}
	for _, id := range authenticated {
		allow[id] = true
	}
	var out []Model
	for _, m := range OfType(kind) {
		if allow[m.Provider] {
			out = append(out, m)
		}
	}
	return out
}

// AllAvailable returns every model type whose provider is authenticated.
func AllAvailable(authenticated []string) []Model {
	allow := map[string]bool{}
	for _, id := range authenticated {
		allow[id] = true
	}
	var out []Model
	for _, m := range AllModels() {
		if allow[m.Provider] {
			out = append(out, m)
		}
	}
	return out
}

func modelsOfType(list []Model, kind string) []Model {
	want := Model{Type: kind}.ModelType()
	var out []Model
	for _, m := range list {
		if m.ModelType() == want {
			out = append(out, m)
		}
	}
	return out
}

// Available returns catalog entries whose provider is in authenticated.
func Available(authenticated []string) []Model {
	allow := map[string]bool{}
	for _, id := range authenticated {
		allow[id] = true
	}
	var out []Model
	for _, m := range Catalog() {
		if allow[m.Provider] {
			out = append(out, m)
		}
	}
	return out
}

// Search filters the catalog by a substring of provider/id/api/label.
func Search(q string) []Model {
	return SearchIn(Catalog(), q)
}

// SearchIn filters models by a substring of provider/id/api/label.
func SearchIn(list []Model, q string) []Model {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return list
	}
	var out []Model
	for _, m := range list {
		hay := strings.ToLower(m.Provider + "/" + m.ID + " " + m.API + " " + m.Label)
		if strings.Contains(hay, q) {
			out = append(out, m)
		}
	}
	return out
}

// SortModelsForList orders models by provider, then rank, then id.
func SortModelsForList(list []Model) {
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Provider != list[j].Provider {
			return list[i].Provider < list[j].Provider
		}
		if list[i].Rank != list[j].Rank {
			return list[i].Rank < list[j].Rank
		}
		return list[i].ID < list[j].ID
	})
}

// PickOpts selects the initial provider/model.
type PickOpts struct {
	CLIProvider   string
	CLIModel      string
	SavedProvider string
	SavedModel    string
	Authenticated []string
}

// defaultModelOrder is the pi v1.3.0 defaultModelPerProvider key order.
// A provider is used only when that default id is actually in the catalog.
var defaultModelOrder = []string{
	"amazon-bedrock",
	"ant-ling",
	"anthropic",
	"openai",
	"azure",
	"openai-codex",
	"radius",
	"nvidia",
	"deepseek",
	"google",
	"google-vertex",
	"github-copilot",
	"openrouter",
	"vercel-ai-gateway",
	"xai",
	"groq",
	"cerebras",
	"zai",
	"zai-coding-cn",
	"mistral",
	"minimax",
	"minimax-cn",
	"moonshotai",
	"moonshotai-cn",
	"huggingface",
	"fireworks",
	"together",
	"baseten",
	"opencode",
	"opencode-go",
	"kimi-coding",
	"meta",
	"cloudflare-workers-ai",
	"cloudflare-ai-gateway",
	"qwen-token-plan",
	"qwen-token-plan-cn",
	"qwen-token-plan-individual",
	"qwen-token-plan-individual-cn",
	"xiaomi",
	"xiaomi-token-plan-cn",
	"xiaomi-token-plan-ams",
	"xiaomi-token-plan-sgp",
}

// PickInitial chooses a model: CLI, then an authenticated saved model that
// exists in the catalog, then the first authenticated default in
// defaultModelOrder, then the first available model.
func PickInitial(o PickOpts) Model {
	auth := map[string]bool{}
	for _, id := range o.Authenticated {
		auth[id] = true
	}
	if o.CLIProvider != "" {
		return resolveOrSynthetic(o.CLIProvider, o.CLIModel)
	}
	if o.SavedProvider != "" && auth[o.SavedProvider] {
		if m, ok := Lookup(o.SavedProvider, o.SavedModel); ok {
			return m
		}
	}
	avail := Available(o.Authenticated)
	for _, id := range defaultModelOrder {
		if !auth[id] {
			continue
		}
		def := DefaultID(id)
		if def == "" {
			continue
		}
		for _, m := range avail {
			if m.Provider == id && m.ID == def {
				return m
			}
		}
	}
	if len(avail) > 0 {
		return avail[0]
	}
	return Model{}
}

func resolveOrSynthetic(provider, id string) Model {
	if id == "" {
		id = DefaultID(provider)
	}
	if m, ok := Lookup(provider, id); ok {
		return m
	}
	return Model{Provider: provider, ID: id, API: DefaultAPI(provider)}
}

func applyOverlays(providerID string, list []Model) []Model {
	var saved []Model
	replaceChat := false
	if providerID == "openrouter" {
		saved, replaceChat = openRouterUserCatalog()
	}
	if replaceChat {
		// Drop the public chat list, then put the key's rows back. Classifiers stay.
		list = withoutChat(list)
		list = mergeOverlay(providerID, list, chatModels(saved))
	}
	remote := remoteOverlay(providerID)
	// A non-empty Radius gateway snapshot replaces the public baseline.
	// Models the organization disabled are not merged back in. An empty
	// snapshot leaves the baseline in place.
	if providerID == "radius" && len(remote) > 0 {
		list = modelsInOverlay(list, remote)
	}
	list = mergeOverlay(providerID, list, remote)
	if replaceChat {
		// A models.dev overlay must not resurrect chat models the key cannot use,
		// and must not replace the key's context, max output, or price.
		list = dropChatExcept(list, chatIDSet(saved))
		list = mergeOverlay(providerID, list, chatModels(saved))
	}
	list = mergeOverlay(providerID, list, userOverlay(providerID))
	list = applyModelOverrides(providerID, list)
	return annotateClaudeFallbacks(providerID, list)
}

// modelsInOverlay keeps baseline rows whose id is in overlay.
func modelsInOverlay(list, overlay []Model) []Model {
	keep := make(map[string]struct{}, len(overlay))
	for _, m := range overlay {
		keep[overlayKey(m)] = struct{}{}
	}
	out := make([]Model, 0, len(overlay))
	for _, m := range list {
		if _, ok := keep[overlayKey(m)]; ok {
			out = append(out, m)
		}
	}
	return out
}

func withoutChat(list []Model) []Model {
	out := make([]Model, 0, len(list))
	for _, m := range list {
		if m.ModelType() == "chat" {
			continue
		}
		out = append(out, m)
	}
	return out
}

func chatModels(list []Model) []Model {
	out := make([]Model, 0, len(list))
	for _, m := range list {
		if m.ModelType() == "chat" {
			out = append(out, m)
		}
	}
	return out
}

func chatIDSet(list []Model) map[string]bool {
	allow := make(map[string]bool)
	for _, m := range list {
		if m.ModelType() == "chat" && m.ID != "" {
			allow[m.ID] = true
		}
	}
	return allow
}

func dropChatExcept(list []Model, allow map[string]bool) []Model {
	out := make([]Model, 0, len(list))
	for _, m := range list {
		if m.ModelType() == "chat" && !allow[m.ID] {
			continue
		}
		out = append(out, m)
	}
	return out
}

func mergeOverlay(providerID string, base, extra []Model) []Model {
	if len(extra) == 0 {
		return base
	}
	out := append([]Model(nil), base...)
	idx := map[string]int{}
	for i, m := range out {
		idx[overlayKey(m)] = i
	}
	for _, m := range extra {
		if i, ok := idx[overlayKey(m)]; ok {
			if m.API != "" {
				out[i].API = m.API
			}
			if m.BaseURL != "" {
				out[i].BaseURL = m.BaseURL
			}
			if m.Cost != nil {
				out[i].Cost = m.Cost
			}
			if m.MaxTokens > 0 {
				out[i].MaxTokens = m.MaxTokens
			}
			if m.PromptCache != nil {
				out[i].PromptCache = m.PromptCache
			}
			if m.Compat != nil {
				out[i].Compat = mergeCompat(out[i].Compat, m.Compat)
			}
			if m.InputLimits != nil {
				out[i].InputLimits = mergeInputLimits(out[i].InputLimits, m.InputLimits)
			}
			if m.Name != "" {
				out[i].Name = m.Name
			}
			if m.Rank != 0 {
				out[i].Rank = m.Rank
			}
			if m.Label != "" {
				out[i].Label = m.Label
			}
			if m.ContextWindow > 0 {
				out[i].ContextWindow = m.ContextWindow
			}
			if m.Reasoning != nil {
				out[i].Reasoning = m.Reasoning
			}
			if len(m.Input) > 0 {
				out[i].Input = m.Input
			}
			if len(m.Output) > 0 {
				out[i].Output = m.Output
			}
			if len(m.ThinkingLevelMap) > 0 {
				out[i].ThinkingLevelMap = m.ThinkingLevelMap
			}
			if len(m.SamplingParams) > 0 {
				out[i].SamplingParams = MergeSamplingParams(out[i].SamplingParams, m.SamplingParams)
			}
			if len(m.SamplingParamsByThinkingLevel) > 0 {
				out[i].SamplingParamsByThinkingLevel = mergeSamplingByLevel(out[i].SamplingParamsByThinkingLevel, m.SamplingParamsByThinkingLevel)
			}
			if len(m.Headers) > 0 {
				out[i].Headers = cloneHeaders(m.Headers)
			}
			out[i] = annotateBuiltin(fillOpus55ThinkingLevels(out[i]))
			continue
		}
		m.SamplingParams = MergeSamplingParams(nil, m.SamplingParams)
		m.SamplingParamsByThinkingLevel = mergeSamplingByLevel(nil, m.SamplingParamsByThinkingLevel)
		if m.Provider == "" {
			m.Provider = providerID
		}
		if len(m.ThinkingLevelMap) == 0 {
			m = applyOpenRouterReasoning(m, false)
		} else {
			m = ensureOpenRouterFormat(m)
		}
		m = annotateBuiltin(fillOpus55ThinkingLevels(m))
		idx[overlayKey(m)] = len(out)
		out = append(out, m)
	}
	return out
}

func overlayKey(m Model) string {
	return m.ModelType() + "\x00" + m.ID
}

// MergeSamplingParams overlays extra onto base, one key at a time.
// An empty extra leaves base unchanged. The result is nil when nothing is set.
// Zero, false, and null values are kept.
func MergeSamplingParams(base, extra map[string]any) map[string]any {
	if len(extra) == 0 {
		return cloneSamplingParams(base)
	}
	out := cloneSamplingParams(base)
	if out == nil {
		out = make(map[string]any, len(extra))
	}
	for k, v := range extra {
		out[k] = v
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneSamplingParams(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// mergeSamplingByLevel overlays extra onto base, one thinking level at a time.
// An empty extra leaves base unchanged. Inside a level, keys merge the same
// way as MergeSamplingParams: an empty object does not clear that level, and
// levels present only on base stay.
func mergeSamplingByLevel(base, extra map[string]map[string]any) map[string]map[string]any {
	if len(extra) == 0 {
		return cloneSamplingByLevel(base)
	}
	out := cloneSamplingByLevel(base)
	if out == nil {
		out = make(map[string]map[string]any, len(extra))
	}
	for level, params := range extra {
		merged := MergeSamplingParams(out[level], params)
		if len(merged) == 0 {
			continue
		}
		out[level] = merged
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cloneSamplingByLevel(in map[string]map[string]any) map[string]map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string]any, len(in))
	for level, params := range in {
		cloned := cloneSamplingParams(params)
		if len(cloned) == 0 {
			continue
		}
		out[level] = cloned
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeCompat(base, extra *Compat) *Compat {
	if extra == nil {
		return base
	}
	if base == nil {
		c := *extra
		cloneCompatPointers(&c, extra)
		return &c
	}
	out := *base
	if extra.SupportsStrictMode != nil {
		out.SupportsStrictMode = cloneBool(extra.SupportsStrictMode)
	}
	if extra.ForceAdaptiveThinking != nil {
		out.ForceAdaptiveThinking = cloneBool(extra.ForceAdaptiveThinking)
	}
	mergeAnthropicCompat(&out, extra)
	if extra.AllowedFallbackModels != nil {
		out.AllowedFallbackModels = cloneFallbacks(extra.AllowedFallbackModels)
	}
	mergeOpenAICompat(&out, extra)
	if extra.SupportsMidConvoEffort {
		out.SupportsMidConvoEffort = true
	}
	if extra.SupportsMidConvoSystemMessages {
		out.SupportsMidConvoSystemMessages = true
	}
	if extra.SupportsMidConvoToolChanges {
		out.SupportsMidConvoToolChanges = true
	}
	if extra.SupportsAdditionalTools {
		out.SupportsAdditionalTools = true
	}
	if extra.SupportsToolSearch {
		out.SupportsToolSearch = true
	}
	if mode := strings.TrimSpace(extra.DeferredToolsMode); mode != "" {
		out.DeferredToolsMode = mode
	}
	return &out
}

// cloneCompatPointers copies pointer and map fields so the result does not
// alias the overlay value. Callers pass the struct that was copied from extra.
func cloneCompatPointers(out, extra *Compat) {
	out.SupportsStrictMode = cloneBool(extra.SupportsStrictMode)
	out.ForceAdaptiveThinking = cloneBool(extra.ForceAdaptiveThinking)
	out.AllowedFallbackModels = cloneFallbacks(extra.AllowedFallbackModels)
	out.SupportsStore = cloneBool(extra.SupportsStore)
	out.SupportsFinishReason = cloneBool(extra.SupportsFinishReason)
	out.SupportsUsageInStreaming = cloneBool(extra.SupportsUsageInStreaming)
	out.SupportsDeveloperRole = cloneBool(extra.SupportsDeveloperRole)
	out.RequiresToolResultName = cloneBool(extra.RequiresToolResultName)
	out.RequiresAssistantAfterToolResult = cloneBool(extra.RequiresAssistantAfterToolResult)
	out.RequiresThinkingAsText = cloneBool(extra.RequiresThinkingAsText)
	out.RequiresReasoningContentOnAssistantMessages = cloneBool(extra.RequiresReasoningContentOnAssistantMessages)
	out.OpenRouterRouting = cloneAnyMap(extra.OpenRouterRouting)
	out.VercelGatewayRouting = cloneVercelRouting(extra.VercelGatewayRouting)
	out.ZaiToolStream = cloneBool(extra.ZaiToolStream)
	out.SupportsThinkingTokenBudget = cloneBool(extra.SupportsThinkingTokenBudget)
	out.SupportsEagerToolInputStreaming = cloneBool(extra.SupportsEagerToolInputStreaming)
	out.SupportsCacheControlOnTools = cloneBool(extra.SupportsCacheControlOnTools)
	out.SupportsTemperature = cloneBool(extra.SupportsTemperature)
	out.AllowEmptySignature = cloneBool(extra.AllowEmptySignature)
	out.SupportsStrictTools = cloneBool(extra.SupportsStrictTools)
}

// mergeAnthropicCompat overlays Anthropic Messages switches that extra sets.
// An unset pointer leaves the catalog value, including an explicit false.
func mergeAnthropicCompat(out, extra *Compat) {
	if extra.SupportsEagerToolInputStreaming != nil {
		out.SupportsEagerToolInputStreaming = cloneBool(extra.SupportsEagerToolInputStreaming)
	}
	if extra.SupportsCacheControlOnTools != nil {
		out.SupportsCacheControlOnTools = cloneBool(extra.SupportsCacheControlOnTools)
	}
	if extra.SupportsTemperature != nil {
		out.SupportsTemperature = cloneBool(extra.SupportsTemperature)
	}
	if extra.AllowEmptySignature != nil {
		out.AllowEmptySignature = cloneBool(extra.AllowEmptySignature)
	}
	if extra.SupportsStrictTools != nil {
		out.SupportsStrictTools = cloneBool(extra.SupportsStrictTools)
	}
}

// mergeOpenAICompat overlays Chat Completions switches that extra sets.
// An unset pointer, empty string, or nil map leaves the catalog value.
func mergeOpenAICompat(out, extra *Compat) {
	if extra.SupportsStore != nil {
		out.SupportsStore = cloneBool(extra.SupportsStore)
	}
	if extra.SupportsFinishReason != nil {
		out.SupportsFinishReason = cloneBool(extra.SupportsFinishReason)
	}
	if extra.SupportsUsageInStreaming != nil {
		out.SupportsUsageInStreaming = cloneBool(extra.SupportsUsageInStreaming)
	}
	if extra.SupportsDeveloperRole != nil {
		out.SupportsDeveloperRole = cloneBool(extra.SupportsDeveloperRole)
	}
	if extra.MaxTokensField != "" {
		out.MaxTokensField = extra.MaxTokensField
	}
	if extra.RequiresToolResultName != nil {
		out.RequiresToolResultName = cloneBool(extra.RequiresToolResultName)
	}
	if extra.RequiresAssistantAfterToolResult != nil {
		out.RequiresAssistantAfterToolResult = cloneBool(extra.RequiresAssistantAfterToolResult)
	}
	if extra.RequiresThinkingAsText != nil {
		out.RequiresThinkingAsText = cloneBool(extra.RequiresThinkingAsText)
	}
	if extra.RequiresReasoningContentOnAssistantMessages != nil {
		out.RequiresReasoningContentOnAssistantMessages = cloneBool(extra.RequiresReasoningContentOnAssistantMessages)
	}
	if extra.OpenRouterRouting != nil {
		out.OpenRouterRouting = cloneAnyMap(extra.OpenRouterRouting)
	}
	if extra.VercelGatewayRouting != nil {
		out.VercelGatewayRouting = cloneVercelRouting(extra.VercelGatewayRouting)
	}
	if extra.ZaiToolStream != nil {
		out.ZaiToolStream = cloneBool(extra.ZaiToolStream)
	}
	if extra.ThinkingTokenBudgetField != "" {
		out.ThinkingTokenBudgetField = extra.ThinkingTokenBudgetField
	}
	if extra.SupportsThinkingTokenBudget != nil {
		out.SupportsThinkingTokenBudget = cloneBool(extra.SupportsThinkingTokenBudget)
	}
	if extra.CacheControlFormat != "" {
		out.CacheControlFormat = extra.CacheControlFormat
	}
}

func cloneAnyMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneVercelRouting(in *VercelGatewayRouting) *VercelGatewayRouting {
	if in == nil {
		return nil
	}
	out := *in
	if in.Only != nil {
		out.Only = append([]string(nil), in.Only...)
	}
	if in.Order != nil {
		out.Order = append([]string(nil), in.Order...)
	}
	return &out
}

func mergeInputLimits(base, extra *InputLimits) *InputLimits {
	if extra == nil {
		return base
	}
	var baseImages *ImageInputLimits
	if base != nil {
		baseImages = base.Images
	}
	out := &InputLimits{}
	if extra.Images != nil {
		out.Images = mergeImageInputLimits(baseImages, extra.Images)
		return out
	}
	out.Images = cloneImageInputLimits(baseImages)
	return out
}

func mergeImageInputLimits(base, extra *ImageInputLimits) *ImageInputLimits {
	if extra == nil {
		return cloneImageInputLimits(base)
	}
	var baseResize *ImageResize
	if base != nil {
		baseResize = base.Resize
	}
	out := &ImageInputLimits{}
	if extra.Resize != nil {
		out.Resize = mergeImageResize(baseResize, extra.Resize)
		return out
	}
	out.Resize = cloneImageResize(baseResize)
	return out
}

func mergeImageResize(base, extra *ImageResize) *ImageResize {
	if extra == nil {
		return cloneImageResize(base)
	}
	if base == nil {
		return cloneImageResize(extra)
	}
	out := ImageResize{
		MaxWidth:    cloneInt(base.MaxWidth),
		MaxHeight:   cloneInt(base.MaxHeight),
		MaxBytes:    cloneInt(base.MaxBytes),
		JPEGQuality: cloneInt(base.JPEGQuality),
	}
	if extra.MaxWidth != nil {
		out.MaxWidth = cloneInt(extra.MaxWidth)
	}
	if extra.MaxHeight != nil {
		out.MaxHeight = cloneInt(extra.MaxHeight)
	}
	if extra.MaxBytes != nil {
		out.MaxBytes = cloneInt(extra.MaxBytes)
	}
	if extra.JPEGQuality != nil {
		out.JPEGQuality = cloneInt(extra.JPEGQuality)
	}
	return &out
}

func cloneImageInputLimits(in *ImageInputLimits) *ImageInputLimits {
	if in == nil {
		return nil
	}
	return &ImageInputLimits{Resize: cloneImageResize(in.Resize)}
}

func cloneImageResize(in *ImageResize) *ImageResize {
	if in == nil {
		return nil
	}
	return &ImageResize{
		MaxWidth:    cloneInt(in.MaxWidth),
		MaxHeight:   cloneInt(in.MaxHeight),
		MaxBytes:    cloneInt(in.MaxBytes),
		JPEGQuality: cloneInt(in.JPEGQuality),
	}
}

func cloneInt(v *int) *int {
	if v == nil {
		return nil
	}
	n := *v
	return &n
}

func cloneBool(v *bool) *bool {
	if v == nil {
		return nil
	}
	b := *v
	return &b
}

func cloneFallbacks(in []FallbackModel) []FallbackModel {
	if in == nil {
		return nil
	}
	out := make([]FallbackModel, len(in))
	copy(out, in)
	return out
}
