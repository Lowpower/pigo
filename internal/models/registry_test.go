package models

import (
	"testing"
)

func TestLookupUsesRegisteredAPI(t *testing.T) {
	t.Setenv("PIGO_TEST_ISOLATION", "1")
	t.Cleanup(func() { UnregisterProvider("test-reg") })
	RegisterProvider(ProviderSpec{
		ID:         "test-reg",
		DefaultAPI: "test-api",
		DefaultID:  "m1",
		Models: []Model{
			{Provider: "test-reg", ID: "m1", API: "custom-api"},
		},
	})
	m, ok := Lookup("test-reg", "m1")
	if !ok {
		t.Fatal("lookup missed registered model")
	}
	if m.API != "custom-api" {
		t.Fatalf("api = %q, want custom-api", m.API)
	}
	if APIFor("test-reg", "unknown") != "test-api" {
		t.Fatalf("unknown model should use default api, got %q", APIFor("test-reg", "unknown"))
	}
}

func TestAvailableFiltersByAuthenticated(t *testing.T) {
	got := Available([]string{"anthropic"})
	if len(got) == 0 {
		t.Fatal("expected anthropic models")
	}
	for _, m := range got {
		if m.Provider != "anthropic" {
			t.Fatalf("unauthenticated provider leaked: %+v", m)
		}
	}
}

func TestPickInitialSkipsUnauthenticatedDefault(t *testing.T) {
	got := PickInitial(PickOpts{
		SavedProvider: "anthropic",
		SavedModel:    "claude-sonnet-4",
		Authenticated: []string{"openai"},
	})
	if got.Provider != "openai" || got.ID == "" {
		t.Fatalf("pick = %+v, want openai default", got)
	}
}

func TestPickInitialHonorsCLI(t *testing.T) {
	got := PickInitial(PickOpts{
		CLIProvider:   "anthropic",
		CLIModel:      "claude-haiku-4",
		Authenticated: []string{"openai"},
	})
	if got.Provider != "anthropic" || got.ID != "claude-haiku-4" {
		t.Fatalf("cli pick = %+v", got)
	}
}

func TestPickInitialUsesDefaultModelOrder(t *testing.T) {
	got := PickInitial(PickOpts{Authenticated: []string{"anthropic", "amazon-bedrock"}})
	if got.Provider != "amazon-bedrock" || got.ID != DefaultID("amazon-bedrock") || got.ID == "" {
		t.Fatalf("pick = %+v, want amazon-bedrock default", got)
	}
}

func TestPickInitialSkipsSavedModelMissingFromCatalog(t *testing.T) {
	got := PickInitial(PickOpts{
		SavedProvider: "anthropic",
		SavedModel:    "not-a-real-model",
		Authenticated: []string{"anthropic"},
	})
	if got.Provider != "anthropic" || got.ID != DefaultID("anthropic") || got.ID == "not-a-real-model" {
		t.Fatalf("pick = %+v, want anthropic default", got)
	}
}

func TestPickInitialUsesFirstAvailableWhenDefaultIsAbsent(t *testing.T) {
	t.Setenv("PIGO_TEST_ISOLATION", "1")
	const id = "zz-pick-avail"
	RegisterProvider(ProviderSpec{
		ID:         id,
		DefaultAPI: "openai-completions",
		DefaultID:  "missing-default",
		Models:     []Model{{Provider: id, ID: "custom-a", API: "openai-completions"}},
	})
	t.Cleanup(func() { UnregisterProvider(id) })
	got := PickInitial(PickOpts{Authenticated: []string{id}})
	if got.Provider != id || got.ID != "custom-a" {
		t.Fatalf("pick = %+v, want custom-a", got)
	}
}

func TestDefaultModelOrderCoversCatalogDefaults(t *testing.T) {
	seen := map[string]int{}
	for i, id := range defaultModelOrder {
		if seen[id] > 0 {
			t.Fatalf("duplicate provider %s", id)
		}
		seen[id] = i + 1
		if DefaultID(id) == "" {
			t.Fatalf("%s is in the default order with an empty default id", id)
		}
	}
	for _, id := range ProviderIDs() {
		if DefaultID(id) == "" {
			if seen[id] > 0 {
				t.Fatalf("empty default %s is in the startup order", id)
			}
			continue
		}
		if seen[id] == 0 {
			t.Errorf("provider %s is missing from defaultModelOrder", id)
		}
	}
}

func TestBudgetTokensOverride(t *testing.T) {
	t.Cleanup(func() { SetThinkingBudgets(nil) })
	if BudgetTokens("high") != 10000 {
		t.Fatalf("default high = %d", BudgetTokens("high"))
	}
	if _, ok := ThinkingBudgetSetting("high"); ok {
		t.Fatal("unset table should not report a setting")
	}
	SetThinkingBudgets(map[string]int{"high": 42})
	if BudgetTokens("high") != 42 {
		t.Fatalf("override high = %d", BudgetTokens("high"))
	}
	if got, ok := ThinkingBudgetSetting("high"); !ok || got != 42 {
		t.Fatalf("setting high = %d ok=%v", got, ok)
	}
	if _, ok := ThinkingBudgetSetting("medium"); ok {
		t.Fatal("missing key should stay unset")
	}
	if BudgetTokens("medium") != 5120 {
		t.Fatalf("medium fell through to %d", BudgetTokens("medium"))
	}
	if BudgetTokens("off") != 0 {
		t.Fatal("off should be 0")
	}
}

func TestBuiltinCacheReadAndMaxTokens(t *testing.T) {
	sonnet, ok := Lookup("anthropic", "claude-sonnet-4-5")
	if !ok || sonnet.Cost == nil || sonnet.Cost.CacheRead <= 0 || sonnet.MaxTokens <= 0 || sonnet.ContextWindow <= 0 {
		t.Fatalf("builtin sonnet = %+v ok=%v", sonnet, ok)
	}
	gpt, ok := Lookup("openai", "gpt-4o")
	if !ok || gpt.Cost == nil || gpt.Cost.CacheRead <= 0 || gpt.MaxTokens <= 0 || gpt.ContextWindow <= 0 {
		t.Fatalf("openai gpt-4o = %+v ok=%v", gpt, ok)
	}
}

func TestOverlayMergesCostAndMaxTokens(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	SetUserOverlay("anthropic", []Model{{
		ID:        "claude-sonnet-4",
		Cost:      &Cost{CacheRead: 9.99},
		MaxTokens: 111,
	}})
	m, ok := Lookup("anthropic", "claude-sonnet-4")
	if !ok {
		t.Fatal("missing")
	}
	if m.Cost == nil || m.Cost.CacheRead != 9.99 {
		t.Fatalf("cost=%+v", m.Cost)
	}
	if m.MaxTokens != 111 {
		t.Fatalf("maxTokens=%d", m.MaxTokens)
	}
}

func TestAnthropicPromptCacheLifetime(t *testing.T) {
	m, ok := Lookup("anthropic", "claude-sonnet-4-5")
	if !ok || m.PromptCache == nil || m.PromptCache.Short != 300 || m.PromptCache.Long != 3600 {
		t.Fatalf("promptCache=%+v ok=%v", m.PromptCache, ok)
	}
	openai, ok := Lookup("openai", "gpt-4o")
	if !ok || openai.PromptCache != nil {
		t.Fatalf("openai promptCache=%+v", openai.PromptCache)
	}
}

func TestOverlayMergesPromptCache(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	SetUserOverlay("openai", []Model{{
		ID:          "gpt-4o",
		PromptCache: &PromptCache{Short: 120},
	}})
	m, ok := Lookup("openai", "gpt-4o")
	if !ok || m.PromptCache == nil || m.PromptCache.Short != 120 {
		t.Fatalf("promptCache=%+v", m.PromptCache)
	}
}

func TestOverlayForceAdaptiveThinkingFalse(t *testing.T) {
	on := true
	off := false
	RegisterProvider(ProviderSpec{
		ID: "adapt-merge", DefaultAPI: "anthropic-messages", DefaultID: "m",
		Models: []Model{{
			Provider: "adapt-merge", ID: "m",
			Compat: &Compat{ForceAdaptiveThinking: &on, ThinkingFormat: "keep"},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("adapt-merge")
	})
	SetUserOverlay("adapt-merge", []Model{{
		ID:     "m",
		Compat: &Compat{ForceAdaptiveThinking: &off},
	}})
	m, ok := Lookup("adapt-merge", "m")
	if !ok || m.Compat == nil || m.Compat.ForceAdaptiveThinking == nil || *m.Compat.ForceAdaptiveThinking {
		t.Fatalf("forceAdaptiveThinking = %+v ok=%v", m.Compat, ok)
	}
	if m.Compat.ThinkingFormat != "keep" {
		t.Fatalf("thinking format lost: %+v", m.Compat)
	}
}

func TestOverlayMergesFallbackAndStrict(t *testing.T) {
	on := true
	RegisterProvider(ProviderSpec{
		ID: "compat-merge", DefaultAPI: "anthropic-messages", DefaultID: "m",
		Models: []Model{{
			Provider: "compat-merge", ID: "m",
			Compat: &Compat{ThinkingFormat: "zai"},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("compat-merge")
	})
	SetUserOverlay("compat-merge", []Model{{
		ID: "m",
		Compat: &Compat{
			SupportsStrictMode:    &on,
			AllowedFallbackModels: []FallbackModel{},
		},
	}})
	m, ok := Lookup("compat-merge", "m")
	if !ok || m.Compat == nil || m.Compat.SupportsStrictMode == nil || !*m.Compat.SupportsStrictMode {
		t.Fatalf("strict = %+v ok=%v", m.Compat, ok)
	}
	if m.Compat.AllowedFallbackModels == nil || len(m.Compat.AllowedFallbackModels) != 0 {
		t.Fatalf("fallbacks = %#v", m.Compat.AllowedFallbackModels)
	}
	if m.Compat.ThinkingFormat != "zai" {
		t.Fatalf("thinking format lost: %+v", m.Compat)
	}
}

func TestOverlayMergesOpenAICompatFlags(t *testing.T) {
	off := false
	on := true
	RegisterProvider(ProviderSpec{
		ID: "oai-compat-merge", DefaultAPI: "openai-completions", DefaultID: "m",
		Models: []Model{{
			Provider: "oai-compat-merge", ID: "m",
			Compat: &Compat{
				ThinkingFormat:           "keep",
				SupportsStore:            &on,
				MaxTokensField:           "max_completion_tokens",
				OpenRouterRouting:        map[string]any{"only": []any{"keep"}},
				CacheControlFormat:       "anthropic",
				ThinkingTokenBudgetField: "thinking_token_budget",
			},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("oai-compat-merge")
	})
	SetUserOverlay("oai-compat-merge", []Model{{
		ID: "m",
		Compat: &Compat{
			SupportsStore:                               &off,
			SupportsUsageInStreaming:                    &off,
			SupportsDeveloperRole:                       &off,
			MaxTokensField:                              "max_tokens",
			RequiresToolResultName:                      &on,
			RequiresAssistantAfterToolResult:            &on,
			RequiresThinkingAsText:                      &on,
			RequiresReasoningContentOnAssistantMessages: &off,
			OpenRouterRouting:                           map[string]any{},
			VercelGatewayRouting:                        &VercelGatewayRouting{Only: []string{"bedrock"}, Order: []string{"anthropic"}},
			ZaiToolStream:                               &on,
			SupportsThinkingTokenBudget:                 &on,
		},
	}})
	m, ok := Lookup("oai-compat-merge", "m")
	if !ok || m.Compat == nil {
		t.Fatalf("compat missing ok=%v", ok)
	}
	c := m.Compat
	if c.ThinkingFormat != "keep" {
		t.Fatalf("thinking format lost: %+v", c)
	}
	if c.SupportsStore == nil || *c.SupportsStore {
		t.Fatalf("supportsStore = %v", c.SupportsStore)
	}
	if c.SupportsUsageInStreaming == nil || *c.SupportsUsageInStreaming {
		t.Fatalf("supportsUsageInStreaming = %v", c.SupportsUsageInStreaming)
	}
	if c.SupportsDeveloperRole == nil || *c.SupportsDeveloperRole {
		t.Fatalf("supportsDeveloperRole = %v", c.SupportsDeveloperRole)
	}
	if c.MaxTokensField != "max_tokens" {
		t.Fatalf("maxTokensField = %q", c.MaxTokensField)
	}
	if c.RequiresToolResultName == nil || !*c.RequiresToolResultName {
		t.Fatalf("requiresToolResultName = %v", c.RequiresToolResultName)
	}
	if c.RequiresAssistantAfterToolResult == nil || !*c.RequiresAssistantAfterToolResult {
		t.Fatalf("requiresAssistantAfterToolResult = %v", c.RequiresAssistantAfterToolResult)
	}
	if c.RequiresThinkingAsText == nil || !*c.RequiresThinkingAsText {
		t.Fatalf("requiresThinkingAsText = %v", c.RequiresThinkingAsText)
	}
	if c.RequiresReasoningContentOnAssistantMessages == nil || *c.RequiresReasoningContentOnAssistantMessages {
		t.Fatalf("requiresReasoningContent = %v", c.RequiresReasoningContentOnAssistantMessages)
	}
	if c.OpenRouterRouting == nil || len(c.OpenRouterRouting) != 0 {
		t.Fatalf("openRouterRouting = %#v, want empty object", c.OpenRouterRouting)
	}
	if c.VercelGatewayRouting == nil || len(c.VercelGatewayRouting.Only) != 1 || c.VercelGatewayRouting.Only[0] != "bedrock" {
		t.Fatalf("vercel = %#v", c.VercelGatewayRouting)
	}
	if len(c.VercelGatewayRouting.Order) != 1 || c.VercelGatewayRouting.Order[0] != "anthropic" {
		t.Fatalf("vercel order = %#v", c.VercelGatewayRouting)
	}
	if c.ZaiToolStream == nil || !*c.ZaiToolStream {
		t.Fatalf("zaiToolStream = %v", c.ZaiToolStream)
	}
	if c.ThinkingTokenBudgetField != "thinking_token_budget" {
		t.Fatalf("thinkingTokenBudgetField cleared: %q", c.ThinkingTokenBudgetField)
	}
	if c.SupportsThinkingTokenBudget == nil || !*c.SupportsThinkingTokenBudget {
		t.Fatalf("supportsThinkingTokenBudget = %v", c.SupportsThinkingTokenBudget)
	}
	if c.CacheControlFormat != "anthropic" {
		t.Fatalf("cacheControlFormat cleared: %q", c.CacheControlFormat)
	}
}

func TestOverlayKeepsSupportsFinishReason(t *testing.T) {
	off := false
	on := true
	RegisterProvider(ProviderSpec{
		ID: "finish-merge", DefaultAPI: "openai-completions", DefaultID: "m",
		Models: []Model{{
			Provider: "finish-merge", ID: "m",
			Compat: &Compat{ThinkingFormat: "keep", SupportsFinishReason: &on},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("finish-merge")
	})
	SetUserOverlay("finish-merge", []Model{{
		ID:     "m",
		Compat: &Compat{SupportsFinishReason: &off},
	}})
	m, ok := Lookup("finish-merge", "m")
	if !ok || m.Compat == nil || m.Compat.SupportsFinishReason == nil || *m.Compat.SupportsFinishReason {
		t.Fatalf("supportsFinishReason = %+v ok=%v", m.Compat, ok)
	}
	if m.Compat.ThinkingFormat != "keep" {
		t.Fatalf("thinking format lost: %+v", m.Compat)
	}

	SetUserOverlay("finish-merge", []Model{{
		ID:     "m",
		Compat: &Compat{SupportsFinishReason: &on},
	}})
	m, ok = Lookup("finish-merge", "m")
	if !ok || m.Compat == nil || m.Compat.SupportsFinishReason == nil || !*m.Compat.SupportsFinishReason {
		t.Fatalf("re-overlay supportsFinishReason = %+v ok=%v", m.Compat, ok)
	}
}

func TestOverlayMergesImageResizeOntoExistingModel(t *testing.T) {
	height := 800
	quality := 70
	width := 1568
	on := true
	RegisterProvider(ProviderSpec{
		ID: "resize-merge", DefaultAPI: "openai-completions", DefaultID: "vision",
		Models: []Model{{
			Provider: "resize-merge", ID: "vision",
			Compat: &Compat{ThinkingFormat: "zai"},
			InputLimits: &InputLimits{Images: &ImageInputLimits{Resize: &ImageResize{
				MaxHeight:   &height,
				JPEGQuality: &quality,
			}}},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("resize-merge")
	})
	SetUserOverlay("resize-merge", []Model{
		{
			ID: "vision",
			Compat: &Compat{
				SupportsStrictMode: &on,
			},
			InputLimits: &InputLimits{Images: &ImageInputLimits{Resize: &ImageResize{
				MaxWidth: &width,
			}}},
		},
		{
			ID: "fresh",
			InputLimits: &InputLimits{Images: &ImageInputLimits{Resize: &ImageResize{
				MaxWidth: &width,
				MaxBytes: &height,
			}}},
		},
	})

	m, ok := Lookup("resize-merge", "vision")
	if !ok || m.InputLimits == nil || m.InputLimits.Images == nil || m.InputLimits.Images.Resize == nil {
		t.Fatalf("resize profile missing: %+v ok=%v", m.InputLimits, ok)
	}
	got := m.InputLimits.Images.Resize
	if got.MaxWidth == nil || *got.MaxWidth != 1568 {
		t.Fatalf("maxWidth = %v", got.MaxWidth)
	}
	if got.MaxHeight == nil || *got.MaxHeight != 800 {
		t.Fatalf("maxHeight = %v", got.MaxHeight)
	}
	if got.JPEGQuality == nil || *got.JPEGQuality != 70 {
		t.Fatalf("jpegQuality = %v", got.JPEGQuality)
	}
	if got.MaxBytes != nil {
		t.Fatalf("maxBytes = %v, want unset", got.MaxBytes)
	}
	if m.Compat == nil || m.Compat.ThinkingFormat != "zai" {
		t.Fatalf("compat thinking format lost: %+v", m.Compat)
	}
	if m.Compat.SupportsStrictMode == nil || !*m.Compat.SupportsStrictMode {
		t.Fatalf("strict = %+v", m.Compat)
	}

	fresh, ok := Lookup("resize-merge", "fresh")
	if !ok || fresh.InputLimits == nil || fresh.InputLimits.Images == nil || fresh.InputLimits.Images.Resize == nil {
		t.Fatalf("new model profile = %+v ok=%v", fresh.InputLimits, ok)
	}
	if fresh.InputLimits.Images.Resize.MaxWidth == nil || *fresh.InputLimits.Images.Resize.MaxWidth != 1568 {
		t.Fatalf("fresh maxWidth = %v", fresh.InputLimits.Images.Resize.MaxWidth)
	}
	if fresh.InputLimits.Images.Resize.MaxBytes == nil || *fresh.InputLimits.Images.Resize.MaxBytes != 800 {
		t.Fatalf("fresh maxBytes = %v", fresh.InputLimits.Images.Resize.MaxBytes)
	}
}

func TestOverlayWithoutImageResizeKeepsExistingProfile(t *testing.T) {
	width := 1024
	RegisterProvider(ProviderSpec{
		ID: "resize-keep", DefaultAPI: "openai-completions", DefaultID: "vision",
		Models: []Model{{
			Provider: "resize-keep", ID: "vision",
			Compat: &Compat{ThinkingFormat: "openai"},
			InputLimits: &InputLimits{Images: &ImageInputLimits{Resize: &ImageResize{
				MaxWidth: &width,
			}}},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("resize-keep")
	})
	SetUserOverlay("resize-keep", []Model{{
		ID:        "vision",
		MaxTokens: 1234,
	}})
	m, ok := Lookup("resize-keep", "vision")
	if !ok || m.MaxTokens != 1234 {
		t.Fatalf("maxTokens = %d ok=%v", m.MaxTokens, ok)
	}
	if m.InputLimits == nil || m.InputLimits.Images == nil || m.InputLimits.Images.Resize == nil ||
		m.InputLimits.Images.Resize.MaxWidth == nil || *m.InputLimits.Images.Resize.MaxWidth != 1024 {
		t.Fatalf("profile cleared: %+v", m.InputLimits)
	}
	if m.Compat == nil || m.Compat.ThinkingFormat != "openai" {
		t.Fatalf("compat = %+v", m.Compat)
	}
}

func TestOverlayMergesDeferredToolCompat(t *testing.T) {
	RegisterProvider(ProviderSpec{
		ID: "defer-merge", DefaultAPI: "openai-responses", DefaultID: "m",
		Models: []Model{{
			Provider: "defer-merge", ID: "m",
			Compat: &Compat{ThinkingFormat: "keep"},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("defer-merge")
	})
	SetUserOverlay("defer-merge", []Model{{
		ID: "m",
		Compat: &Compat{
			SupportsAdditionalTools: true,
			SupportsToolSearch:      true,
			DeferredToolsMode:       "kimi",
		},
	}})
	m, ok := Lookup("defer-merge", "m")
	if !ok || m.Compat == nil {
		t.Fatalf("compat = %+v ok=%v", m.Compat, ok)
	}
	if !m.Compat.SupportsAdditionalTools || !m.Compat.SupportsToolSearch || m.Compat.DeferredToolsMode != "kimi" {
		t.Fatalf("deferred compat = %+v", m.Compat)
	}
	if m.Compat.ThinkingFormat != "keep" {
		t.Fatalf("thinking format lost: %+v", m.Compat)
	}
}

func TestOverlayMergesSamplingParams(t *testing.T) {
	RegisterProvider(ProviderSpec{
		ID: "samp-merge", DefaultAPI: "openai-completions", DefaultID: "m",
		Models: []Model{{
			Provider: "samp-merge", ID: "m",
			SamplingParams: map[string]any{
				"temperature": 1,
				"top_p":       0.95,
				"top_k":       0,
			},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("samp-merge")
	})
	SetRemoteOverlay("samp-merge", []Model{{
		ID: "m",
		SamplingParams: map[string]any{
			"top_p":              0.8,
			"repetition_penalty": 1.1,
		},
	}})
	SetUserOverlay("samp-merge", []Model{
		{
			ID: "m",
			SamplingParams: map[string]any{
				"top_p": 0.9,
			},
		},
		{
			ID: "fresh",
			SamplingParams: map[string]any{
				"top_k":       0,
				"min_p":       nil,
				"dry_allowed": false,
			},
		},
		{
			ID:             "empty-only",
			SamplingParams: map[string]any{},
		},
	})

	m, ok := Lookup("samp-merge", "m")
	if !ok {
		t.Fatal("missing m")
	}
	if m.SamplingParams["temperature"] != 1 {
		t.Fatalf("temperature = %#v", m.SamplingParams["temperature"])
	}
	if m.SamplingParams["top_p"] != 0.9 {
		t.Fatalf("top_p = %#v, want user override 0.9", m.SamplingParams["top_p"])
	}
	if m.SamplingParams["top_k"] != 0 {
		t.Fatalf("top_k = %#v, want 0", m.SamplingParams["top_k"])
	}
	if m.SamplingParams["repetition_penalty"] != 1.1 {
		t.Fatalf("repetition_penalty = %#v", m.SamplingParams["repetition_penalty"])
	}

	fresh, ok := Lookup("samp-merge", "fresh")
	if !ok || fresh.SamplingParams["top_k"] != 0 || fresh.SamplingParams["dry_allowed"] != false {
		t.Fatalf("fresh = %#v ok=%v", fresh.SamplingParams, ok)
	}
	if _, present := fresh.SamplingParams["min_p"]; !present {
		t.Fatal("null min_p was dropped")
	}
	empty, ok := Lookup("samp-merge", "empty-only")
	if !ok {
		t.Fatal("empty-only model missing")
	}
	if len(empty.SamplingParams) != 0 {
		t.Fatalf("empty samplingParams = %#v", empty.SamplingParams)
	}

	SetUserOverlay("samp-merge", []Model{{
		ID:             "m",
		SamplingParams: map[string]any{},
	}})
	kept, ok := Lookup("samp-merge", "m")
	if !ok || kept.SamplingParams["temperature"] != 1 || kept.SamplingParams["top_p"] != 0.8 || kept.SamplingParams["top_k"] != 0 {
		t.Fatalf("empty object cleared params: %#v ok=%v", kept.SamplingParams, ok)
	}
}

func TestOverlayMergesSamplingParamsByThinkingLevel(t *testing.T) {
	RegisterProvider(ProviderSpec{
		ID: "samp-level", DefaultAPI: "openai-completions", DefaultID: "m",
		Models: []Model{{
			Provider: "samp-level", ID: "m",
			SamplingParams: map[string]any{
				"temperature": 1,
				"top_p":       0.95,
			},
			SamplingParamsByThinkingLevel: map[string]map[string]any{
				"off":  {"temperature": 0.7, "top_p": 0.8, "top_k": 0},
				"high": {"temperature": 0.3},
			},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("samp-level")
	})
	SetUserOverlay("samp-level", []Model{
		{
			ID: "m",
			SamplingParamsByThinkingLevel: map[string]map[string]any{
				"off": {"top_p": 0.5},
				"low": {"temperature": 0.2, "min_p": nil},
			},
		},
		{
			ID: "fresh",
			SamplingParamsByThinkingLevel: map[string]map[string]any{
				"high": {"temperature": 0.4, "top_k": 0},
			},
		},
		{
			ID:                            "empty-only",
			SamplingParams:                map[string]any{},
			SamplingParamsByThinkingLevel: map[string]map[string]any{},
		},
	})

	m, ok := Lookup("samp-level", "m")
	if !ok {
		t.Fatal("missing m")
	}
	off := m.SamplingParamsByThinkingLevel["off"]
	if off["temperature"] != 0.7 || off["top_p"] != 0.5 || off["top_k"] != 0 {
		t.Fatalf("off = %#v", off)
	}
	if m.SamplingParamsByThinkingLevel["high"]["temperature"] != 0.3 {
		t.Fatalf("high = %#v", m.SamplingParamsByThinkingLevel["high"])
	}
	low := m.SamplingParamsByThinkingLevel["low"]
	if low["temperature"] != 0.2 {
		t.Fatalf("low = %#v", low)
	}
	if _, present := low["min_p"]; !present {
		t.Fatal("null min_p was dropped")
	}

	fresh, ok := Lookup("samp-level", "fresh")
	if !ok || fresh.SamplingParamsByThinkingLevel["high"]["temperature"] != 0.4 || fresh.SamplingParamsByThinkingLevel["high"]["top_k"] != 0 {
		t.Fatalf("fresh = %#v ok=%v", fresh.SamplingParamsByThinkingLevel, ok)
	}
	empty, ok := Lookup("samp-level", "empty-only")
	if !ok || len(empty.SamplingParamsByThinkingLevel) != 0 {
		t.Fatalf("empty map = %#v ok=%v", empty.SamplingParamsByThinkingLevel, ok)
	}

	SetUserOverlay("samp-level", []Model{{
		ID: "m",
		SamplingParamsByThinkingLevel: map[string]map[string]any{
			"off": {},
		},
	}})
	kept, ok := Lookup("samp-level", "m")
	if !ok {
		t.Fatal("missing m after empty level")
	}
	keptOff := kept.SamplingParamsByThinkingLevel["off"]
	if keptOff["temperature"] != 0.7 || keptOff["top_p"] != 0.8 || keptOff["top_k"] != 0 {
		t.Fatalf("empty level cleared off: %#v", keptOff)
	}
	if kept.SamplingParamsByThinkingLevel["high"]["temperature"] != 0.3 {
		t.Fatalf("high dropped: %#v", kept.SamplingParamsByThinkingLevel["high"])
	}
}

func TestOverlayMergesAnthropicCompatFlags(t *testing.T) {
	on := true
	off := false
	RegisterProvider(ProviderSpec{
		ID: "ant-compat-merge", DefaultAPI: "anthropic-messages", DefaultID: "m",
		Models: []Model{
			{
				Provider: "ant-compat-merge", ID: "m",
				Compat: &Compat{
					ThinkingFormat:                  "keep",
					SupportsEagerToolInputStreaming: &on,
					SupportsCacheControlOnTools:     &on,
					SupportsTemperature:             &on,
					AllowEmptySignature:             &on,
					SupportsStrictTools:             &on,
				},
			},
			{
				Provider: "ant-compat-merge", ID: "keep",
				Compat: &Compat{
					SupportsEagerToolInputStreaming: &on,
					SupportsCacheControlOnTools:     &on,
					SupportsTemperature:             &on,
					AllowEmptySignature:             &on,
					SupportsStrictTools:             &on,
				},
			},
		},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("ant-compat-merge")
	})
	SetUserOverlay("ant-compat-merge", []Model{{
		ID: "m",
		Compat: &Compat{
			SupportsEagerToolInputStreaming: &off,
			SupportsCacheControlOnTools:     &off,
			SupportsTemperature:             &off,
			AllowEmptySignature:             &off,
			SupportsStrictTools:             &off,
		},
	}})
	m, ok := Lookup("ant-compat-merge", "m")
	if !ok || m.Compat == nil {
		t.Fatalf("compat = %+v ok=%v", m.Compat, ok)
	}
	if m.Compat.ThinkingFormat != "keep" {
		t.Fatalf("thinking format lost: %+v", m.Compat)
	}
	if m.Compat.SupportsEagerToolInputStreaming == nil || *m.Compat.SupportsEagerToolInputStreaming {
		t.Fatalf("eager = %v", m.Compat.SupportsEagerToolInputStreaming)
	}
	if m.Compat.SupportsCacheControlOnTools == nil || *m.Compat.SupportsCacheControlOnTools {
		t.Fatalf("tool cache = %v", m.Compat.SupportsCacheControlOnTools)
	}
	if m.Compat.SupportsTemperature == nil || *m.Compat.SupportsTemperature {
		t.Fatalf("temperature = %v", m.Compat.SupportsTemperature)
	}
	if m.Compat.AllowEmptySignature == nil || *m.Compat.AllowEmptySignature {
		t.Fatalf("empty signature = %v", m.Compat.AllowEmptySignature)
	}
	if m.Compat.SupportsStrictTools == nil || *m.Compat.SupportsStrictTools {
		t.Fatalf("strict tools = %v", m.Compat.SupportsStrictTools)
	}

	SetUserOverlay("ant-compat-merge", []Model{{
		ID:     "keep",
		Compat: &Compat{SupportsStrictTools: &off},
	}})
	kept, ok := Lookup("ant-compat-merge", "keep")
	if !ok || kept.Compat == nil {
		t.Fatalf("kept = %+v ok=%v", kept.Compat, ok)
	}
	if kept.Compat.SupportsStrictTools == nil || *kept.Compat.SupportsStrictTools {
		t.Fatalf("strict tools = %v", kept.Compat.SupportsStrictTools)
	}
	if kept.Compat.SupportsEagerToolInputStreaming == nil || !*kept.Compat.SupportsEagerToolInputStreaming ||
		kept.Compat.SupportsCacheControlOnTools == nil || !*kept.Compat.SupportsCacheControlOnTools ||
		kept.Compat.SupportsTemperature == nil || !*kept.Compat.SupportsTemperature ||
		kept.Compat.AllowEmptySignature == nil || !*kept.Compat.AllowEmptySignature {
		t.Fatalf("unset overlay cleared flags: %+v", kept.Compat)
	}
}
