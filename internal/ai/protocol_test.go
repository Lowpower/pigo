package ai

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"google.golang.org/genai"
)

func TestGuessOpenCodeAPI(t *testing.T) {
	cases := map[string]string{
		"claude-sonnet-4":   "anthropic-messages",
		"gemini-2.5-flash":  "google-generative-ai",
		"gpt-5":             "openai-responses",
		"gpt-5-mini":        "openai-responses",
		"gpt-4o":            "openai-responses",
		"o3-mini":           "openai-responses",
		"gpt-5.3-codex":     "openai-responses",
		"deepseek-v4-flash": "openai-completions",
		"qwen-2.5":          "openai-completions",
	}
	for model, want := range cases {
		if got := guessOpenCodeAPI(model); got != want {
			t.Errorf("guessOpenCodeAPI(%q) = %q, want %q", model, got, want)
		}
	}
}

func TestGuessOpenCodeGoAPIIncludesGoogle(t *testing.T) {
	if got := guessOpenCodeGoAPI("gemini-2.5-pro"); got != "google-generative-ai" {
		t.Fatalf("got %q", got)
	}
	if got := guessOpenCodeGoAPI("gpt-5"); got != "openai-responses" {
		t.Fatalf("got %q", got)
	}
}

func TestGuessCloudflareAndFireworksAPI(t *testing.T) {
	if got := guessCloudflareGatewayAPI("claude-sonnet-4"); got != "anthropic-messages" {
		t.Fatalf("cf claude = %q", got)
	}
	if got := guessCloudflareGatewayAPI("gpt-5"); got != "openai-responses" {
		t.Fatalf("cf gpt-5 = %q", got)
	}
	if got := guessCloudflareGatewayAPI("llama-3"); got != "openai-completions" {
		t.Fatalf("cf llama = %q", got)
	}
	if got := guessFireworksAPI("accounts/fireworks/models/claude-sonnet"); got != "anthropic-messages" {
		t.Fatalf("fw claude = %q", got)
	}
	if got := guessFireworksAPI("accounts/fireworks/models/llama-3"); got != "openai-completions" {
		t.Fatalf("fw llama = %q", got)
	}
}

func TestClampPromptCacheKey(t *testing.T) {
	if got := clampPromptCacheKey("abc"); got != "abc" {
		t.Fatalf("%q", got)
	}
	long := strings.Repeat("x", 80)
	if got := clampPromptCacheKey(long); got != strings.Repeat("x", 64) {
		t.Fatalf("len=%d", len(got))
	}
}

func TestAzureDeploymentNameAndAPIVersion(t *testing.T) {
	t.Setenv("AZURE_OPENAI_DEPLOYMENT_NAME_MAP", "")
	t.Setenv("AZURE_OPENAI_API_VERSION", "")
	if got := azureDeploymentName("gpt-4"); got != "gpt-4" {
		t.Fatalf("%q", got)
	}
	if got := azureAPIVersion(); got != "v1" {
		t.Fatalf("default api-version = %q", got)
	}
	t.Setenv("AZURE_OPENAI_API_VERSION", "2024-12-01-preview")
	if got := azureAPIVersion(); got != "2024-12-01-preview" {
		t.Fatalf("%q", got)
	}
	t.Setenv("AZURE_OPENAI_DEPLOYMENT_NAME_MAP", "gpt-4=dep-a,gpt-4o=dep-b")
	if got := azureDeploymentName("gpt-4"); got != "dep-a" {
		t.Fatalf("csv map = %q", got)
	}
	t.Setenv("AZURE_OPENAI_DEPLOYMENT_NAME_MAP", `{"gpt-4":"json-dep"}`)
	if got := azureDeploymentName("gpt-4"); got != "json-dep" {
		t.Fatalf("json map = %q", got)
	}
}

func TestBuildAnthropicRequestCacheThinkingAndTools(t *testing.T) {
	body, err := buildAnthropicRequest(Context{
		System:   "sys",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []Tool{{Name: "read", Description: "r", Parameters: map[string]any{"type": "object"}}},
	}, Options{Model: "claude-sonnet-4", Thinking: "high", MaxTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	sys, _ := req["system"].([]any)
	if len(sys) != 1 {
		t.Fatalf("system = %#v", req["system"])
	}
	sys0, _ := sys[0].(map[string]any)
	if _, ok := sys0["cache_control"]; !ok {
		t.Fatalf("system missing cache_control: %#v", sys0)
	}
	msgs, _ := req["messages"].([]any)
	last, _ := msgs[len(msgs)-1].(map[string]any)
	content, _ := last["content"].([]any)
	lastBlock, _ := content[len(content)-1].(map[string]any)
	if _, ok := lastBlock["cache_control"]; !ok {
		t.Fatalf("last user missing cache_control: %#v", lastBlock)
	}
	tools, _ := req["tools"].([]any)
	tool, _ := tools[len(tools)-1].(map[string]any)
	if _, ok := tool["cache_control"]; !ok {
		t.Fatalf("last tool missing cache_control: %#v", tool)
	}
	if _, ok := req["tool_choice"]; !ok {
		t.Fatal("missing tool_choice")
	}
	thinking, _ := req["thinking"].(map[string]any)
	if thinking["type"] != "enabled" {
		t.Fatalf("thinking = %#v", thinking)
	}
}

func TestBuildAnthropicRequestCacheRetentionNone(t *testing.T) {
	body, err := buildAnthropicRequest(Context{
		System:   "sys",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []Tool{{Name: "read", Description: "r", Parameters: map[string]any{"type": "object"}}},
	}, Options{Model: "claude-sonnet-4", CacheRetention: "none", MaxTokens: 100})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "cache_control") {
		t.Fatalf("cacheRetention none still wrote cache_control: %s", body)
	}

	kept, err := buildAnthropicRequest(Context{
		System:   "sys",
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, Options{Model: "claude-sonnet-4", CacheRetention: "short"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(kept), "cache_control") {
		t.Fatal("short retention dropped cache_control")
	}
}

func TestBuildAnthropicRequestAdaptiveThinking(t *testing.T) {
	t.Cleanup(func() { models.SetThinkingBudgets(nil) })
	models.SetThinkingBudgets(map[string]int{"low": 0})
	body, err := buildAnthropicRequest(Context{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, Options{Model: "claude-sonnet-4", Thinking: "low"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	thinking, _ := req["thinking"].(map[string]any)
	if thinking["type"] != "adaptive" {
		t.Fatalf("thinking = %#v, want adaptive when budget is 0", thinking)
	}
}

func TestAnthropicRedactedThinkingReplay(t *testing.T) {
	wire := AnthropicWireMessages([]Message{{
		Assistant: &AssistantMessage{Content: []*Content{{
			Type: KindThinking, Redacted: true, ThinkingSignature: "opaque-sig", Thinking: "[Reasoning redacted]",
		}}},
	}})
	blocks, _ := wire[0]["content"].([]map[string]any)
	if len(blocks) != 1 || blocks[0]["type"] != "redacted_thinking" || blocks[0]["data"] != "opaque-sig" {
		t.Fatalf("replay = %#v", wire[0]["content"])
	}
}

func TestBuildOpenAIRequestReasoningCacheStore(t *testing.T) {
	body, err := buildOpenAIRequest(Context{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, Options{Model: "gpt-4o", Thinking: "high", SessionID: "sess-1"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	if req["reasoning_effort"] != "high" {
		t.Fatalf("reasoning_effort = %#v", req["reasoning_effort"])
	}
	if req["prompt_cache_key"] != "sess-1" {
		t.Fatalf("prompt_cache_key = %#v", req["prompt_cache_key"])
	}
	if req["store"] != false {
		t.Fatalf("store = %#v", req["store"])
	}
}

func TestOpenAIWireToolResultImages(t *testing.T) {
	wire := OpenAIWireMessages([]Message{{
		Role: RoleToolResult, ToolCallID: "c1", ToolName: "read",
		Images:  []ImageContent{{Type: "image", Data: "AAA", MimeType: "image/png"}},
		Content: "ok",
	}})
	content, _ := wire[0]["content"].([]map[string]any)
	if len(content) != 2 || content[1]["type"] != "image_url" {
		t.Fatalf("tool result = %#v", wire[0]["content"])
	}
}

func TestBuildMistralRequestReasoningAndCache(t *testing.T) {
	body, err := buildMistralRequest(Context{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, Options{Model: "codestral-latest", Thinking: "high", SessionID: "sess-9"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	if req["prompt_cache_key"] != "sess-9" {
		t.Fatalf("prompt_cache_key = %#v", req["prompt_cache_key"])
	}
}

func TestBuildMistralRequestReasoningFields(t *testing.T) {
	const provider = "mistral-fields"
	models.RegisterProvider(models.ProviderSpec{
		ID: provider, DefaultAPI: "mistral-conversations",
		Models: []models.Model{
			{Provider: provider, ID: "mapped", API: "mistral-conversations", Reasoning: boolPtrAI(true), ThinkingLevelMap: map[string]*string{
				"high": strPtrAI("max"), "off": strPtrAI("none"),
			}},
			{Provider: provider, ID: "off-null", API: "mistral-conversations", Reasoning: boolPtrAI(true), ThinkingLevelMap: map[string]*string{
				"high": strPtrAI("high"), "off": nil,
			}},
			{Provider: provider, ID: "reason", API: "mistral-conversations", Reasoning: boolPtrAI(true)},
			{Provider: provider, ID: "plain", API: "mistral-conversations", Reasoning: boolPtrAI(false)},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider(provider) })

	cases := []struct {
		name   string
		opts   Options
		effort string
		mode   string
	}{
		{name: "mapped high", opts: Options{Provider: provider, Model: "mapped", Thinking: "high"}, effort: "max"},
		{name: "mapped off", opts: Options{Provider: provider, Model: "mapped", Thinking: "off"}, effort: "none"},
		{name: "off null", opts: Options{Provider: provider, Model: "off-null", Thinking: "off"}},
		{name: "reason high", opts: Options{Provider: provider, Model: "reason", Thinking: "high"}, mode: "reasoning"},
		{name: "reason off", opts: Options{Provider: provider, Model: "reason", Thinking: "off"}},
		{name: "plain high", opts: Options{Provider: provider, Model: "plain", Thinking: "high"}},
		{name: "plain off", opts: Options{Provider: provider, Model: "plain", Thinking: "off"}},
		{name: "unknown high", opts: Options{Model: "unlisted", Thinking: "high"}, effort: "high"},
		{name: "unknown off", opts: Options{Model: "unlisted", Thinking: "off"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body, err := buildMistralRequest(Context{
				Messages: []Message{{Role: RoleUser, Content: "hi"}},
			}, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			var req map[string]any
			if err := json.Unmarshal(body, &req); err != nil {
				t.Fatal(err)
			}
			gotEffort, _ := req["reasoning_effort"].(string)
			gotMode, _ := req["prompt_mode"].(string)
			if gotEffort != tc.effort || gotMode != tc.mode {
				t.Fatalf("reasoning_effort=%q prompt_mode=%q, want effort=%q mode=%q", gotEffort, gotMode, tc.effort, tc.mode)
			}
			if tc.effort == "" {
				if _, ok := req["reasoning_effort"]; ok {
					t.Fatalf("reasoning_effort present: %#v", req["reasoning_effort"])
				}
			}
			if tc.mode == "" {
				if _, ok := req["prompt_mode"]; ok {
					t.Fatalf("prompt_mode present: %#v", req["prompt_mode"])
				}
			}
		})
	}
}

func TestPigoMessagesOptionsIncludesSessionAndToolChoice(t *testing.T) {
	got := pigoMessagesOptions(Options{
		MaxTokens: 10, Thinking: "low", SessionID: "s1", CacheRetention: "short", ToolChoice: "auto",
	})
	if got["sessionId"] != "s1" || got["cacheRetention"] != "short" || got["toolChoice"] != "auto" || got["reasoning"] != "low" {
		t.Fatalf("%#v", got)
	}
}

func TestThinkingLevelMapWireValues(t *testing.T) {
	models.RegisterProvider(models.ProviderSpec{
		ID: "map-wire", DefaultAPI: "openai-completions", DefaultID: "custom",
		Models: []models.Model{
			{Provider: "map-wire", ID: "custom", Compat: &models.Compat{SupportsReasoningEffort: true}, ThinkingLevelMap: map[string]*string{
				"xhigh": strPtrAI("max"), "minimal": nil, "low": strPtrAI("medium"),
			}},
			{Provider: "map-wire", ID: "off-none", ThinkingLevelMap: map[string]*string{"off": strPtrAI("none")}},
			{Provider: "map-wire", ID: "off-null", ThinkingLevelMap: map[string]*string{"off": nil}},
			{Provider: "map-wire", ID: "plain"},
			{Provider: "map-wire", ID: "router", Compat: &models.Compat{ThinkingFormat: "openrouter"}},
			{Provider: "map-wire", ID: "router-off", Compat: &models.Compat{ThinkingFormat: "openrouter"}, ThinkingLevelMap: map[string]*string{"off": nil}},
			{Provider: "map-wire", ID: "router-none", Compat: &models.Compat{ThinkingFormat: "openrouter"}, ThinkingLevelMap: map[string]*string{"off": strPtrAI("disabled")}},
			{Provider: "map-wire", ID: "gemini-4-argon", ThinkingLevelMap: map[string]*string{"xhigh": strPtrAI("max")}},
			{Provider: "map-wire", ID: "adaptive", Compat: &models.Compat{ForceAdaptiveThinking: boolPtrAI(true)}, ThinkingLevelMap: map[string]*string{
				"minimal": nil, "low": strPtrAI("max"),
			}},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider("map-wire") })

	body := func(id, level string) map[string]any {
		t.Helper()
		raw, err := buildOpenAIRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
			Options{Provider: "map-wire", Model: id, Thinking: level})
		if err != nil {
			t.Fatal(err)
		}
		var req map[string]any
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		return req
	}

	if body("custom", "xhigh")["reasoning_effort"] != "max" {
		t.Fatalf("xhigh = %#v", body("custom", "xhigh")["reasoning_effort"])
	}
	if body("custom", "low")["reasoning_effort"] != "medium" {
		t.Fatalf("low = %#v", body("custom", "low")["reasoning_effort"])
	}
	if body("custom", "minimal")["reasoning_effort"] != "medium" {
		t.Fatalf("minimal = %#v", body("custom", "minimal")["reasoning_effort"])
	}
	if _, ok := body("custom", "off")["reasoning_effort"]; ok {
		t.Fatalf("off should omit reasoning_effort: %#v", body("custom", "off"))
	}
	if body("off-none", "off")["reasoning_effort"] != "none" {
		t.Fatalf("off map = %#v", body("off-none", "off")["reasoning_effort"])
	}
	if _, ok := body("off-null", "off")["reasoning_effort"]; ok {
		t.Fatalf("off null = %#v", body("off-null", "off"))
	}
	if body("plain", "high")["reasoning_effort"] != "high" {
		t.Fatalf("plain high = %#v", body("plain", "high")["reasoning_effort"])
	}
	if _, ok := body("plain", "off")["reasoning_effort"]; ok {
		t.Fatalf("plain off = %#v", body("plain", "off"))
	}

	router := body("router", "off")
	reasoning, _ := router["reasoning"].(map[string]any)
	if reasoning["effort"] != "none" {
		t.Fatalf("unmapped openrouter off = %#v", router["reasoning"])
	}
	routerOff := body("router-off", "off")
	if _, ok := routerOff["reasoning"]; ok {
		t.Fatalf("openrouter off:null = %#v", routerOff["reasoning"])
	}
	routerNone := body("router-none", "off")
	reasoning, _ = routerNone["reasoning"].(map[string]any)
	if reasoning["effort"] != "disabled" {
		t.Fatalf("openrouter off map = %#v", routerNone["reasoning"])
	}

	if reasoningEffort(Options{Provider: "map-wire", Model: "custom", Thinking: "xhigh"}) != "max" {
		t.Fatal("shared effort should be max")
	}
	if reasoningEffort(Options{Provider: "map-wire", Model: "plain", Thinking: "high"}) != "high" {
		t.Fatal("unmapped effort changed")
	}
	if reasoningEffort(Options{Provider: "map-wire", Model: "plain", Thinking: "off"}) != "" {
		t.Fatal("unmapped off should omit")
	}

	cfg := googleThinkingConfig(Options{Provider: "map-wire", Model: "gemini-4-argon", Thinking: "xhigh", ThinkingBudget: 10000})
	if cfg == nil || string(cfg.ThinkingLevel) != "max" || cfg.ThinkingBudget != nil {
		t.Fatalf("google mapped level = %+v", cfg)
	}
	cfg = googleThinkingConfig(Options{Provider: "map-wire", Model: "plain", Thinking: "low"})
	if cfg != nil {
		t.Fatalf("budget model without a budget = %+v", cfg)
	}

	raw, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "map-wire", Model: "adaptive", Thinking: "minimal"})
	if err != nil {
		t.Fatal(err)
	}
	var ant map[string]any
	if err := json.Unmarshal(raw, &ant); err != nil {
		t.Fatal(err)
	}
	oc, _ := ant["output_config"].(map[string]any)
	if oc["effort"] != "max" {
		t.Fatalf("anthropic clamped effort = %#v", ant["output_config"])
	}

	fields := bedrockThinkingFields(Options{Provider: "map-wire", Model: "custom", Thinking: "minimal"})
	thinking, _ := fields["thinking"].(map[string]any)
	if thinking["budget_tokens"] != models.BudgetTokens("low") {
		t.Fatalf("bedrock clamped budget = %#v", fields)
	}
	if bedrockThinkingFields(Options{Provider: "map-wire", Model: "off-null", Thinking: "off"}) != nil {
		t.Fatal("bedrock off:null should omit thinking")
	}
}

func strPtrAI(v string) *string { return &v }

func boolPtrAI(v bool) *bool { return &v }

func TestOpenRouterMetadataWire(t *testing.T) {
	step, ok := models.Lookup("openrouter", "google/gemini-3.1-pro-preview")
	if !ok {
		t.Fatal("missing mandatory model")
	}
	body := openRouterBody(t, step.ID, "off")
	if _, ok := body["reasoning"]; ok {
		t.Fatalf("mandatory off sent reasoning: %#v", body["reasoning"])
	}
	if _, ok := body["reasoning_effort"]; ok {
		t.Fatalf("mandatory off sent reasoning_effort: %#v", body["reasoning_effort"])
	}
	on := openRouterBody(t, step.ID, "low")
	reasoning, _ := on["reasoning"].(map[string]any)
	if reasoning["effort"] != "low" {
		t.Fatalf("mandatory low = %#v", on["reasoning"])
	}

	glm := openRouterBody(t, "z-ai/glm-5.2", "off")
	reasoning, _ = glm["reasoning"].(map[string]any)
	if reasoning["effort"] != "none" {
		t.Fatalf("optional off = %#v", glm["reasoning"])
	}
	high := openRouterBody(t, "z-ai/glm-5.2", "low")
	reasoning, _ = high["reasoning"].(map[string]any)
	if reasoning["effort"] != "high" {
		t.Fatalf("glm clamped low = %#v", high["reasoning"])
	}
}

func openRouterBody(t *testing.T, id, level string) map[string]any {
	t.Helper()
	raw, err := buildOpenAIRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "openrouter", Model: id, Thinking: level})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(raw, &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestLlamaChatTemplateThinkingRequest(t *testing.T) {
	on := true
	low, medium, xhigh, none := "low", "medium", "xhigh", "none"
	models.RegisterProvider(models.ProviderSpec{
		ID: "llama-think", DefaultAPI: "openai-completions", DefaultID: "qwen",
		Models: []models.Model{
			{
				Provider: "llama-think", ID: "qwen", Reasoning: &on,
				ThinkingLevelMap: map[string]*string{
					"minimal": nil, "low": &low, "medium": &medium, "high": nil, "xhigh": &xhigh, "max": nil,
				},
				Compat: &models.Compat{
					ThinkingFormat: "chat-template",
					ChatTemplateKwargs: map[string]any{
						"enable_thinking":  map[string]any{"$var": "thinking.enabled"},
						"reasoning_effort": map[string]any{"$var": "thinking.effort"},
					},
				},
			},
			{
				Provider: "llama-think", ID: "none-off", Reasoning: &on,
				ThinkingLevelMap: map[string]*string{
					"off": &none, "minimal": nil, "low": &low, "medium": nil, "high": nil, "xhigh": nil, "max": nil,
				},
				Compat: &models.Compat{
					ThinkingFormat: "chat-template",
					ChatTemplateKwargs: map[string]any{
						"enable_thinking":  map[string]any{"$var": "thinking.enabled"},
						"reasoning_effort": map[string]any{"$var": "thinking.effort"},
					},
				},
			},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider("llama-think") })

	body := func(id, level string) map[string]any {
		t.Helper()
		raw, err := buildOpenAIRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
			Options{Provider: "llama-think", Model: id, Thinking: level})
		if err != nil {
			t.Fatal(err)
		}
		var req map[string]any
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		return req
	}

	mediumReq := body("qwen", "medium")
	if _, ok := mediumReq["reasoning_effort"]; ok {
		t.Fatalf("top-level reasoning_effort = %#v", mediumReq["reasoning_effort"])
	}
	kwargs, _ := mediumReq["chat_template_kwargs"].(map[string]any)
	if kwargs["enable_thinking"] != true || kwargs["reasoning_effort"] != "medium" {
		t.Fatalf("medium kwargs = %#v", mediumReq["chat_template_kwargs"])
	}

	offReq := body("qwen", "off")
	if _, ok := offReq["reasoning_effort"]; ok {
		t.Fatalf("off top-level reasoning_effort = %#v", offReq["reasoning_effort"])
	}
	offKwargs, _ := offReq["chat_template_kwargs"].(map[string]any)
	if offKwargs["enable_thinking"] != false {
		t.Fatalf("off kwargs = %#v", offReq["chat_template_kwargs"])
	}
	if _, ok := offKwargs["reasoning_effort"]; ok {
		t.Fatalf("off should omit reasoning_effort: %#v", offKwargs)
	}

	noneReq := body("none-off", "off")
	noneKwargs, _ := noneReq["chat_template_kwargs"].(map[string]any)
	if noneKwargs["enable_thinking"] != false || noneKwargs["reasoning_effort"] != "none" {
		t.Fatalf("none off kwargs = %#v", noneReq["chat_template_kwargs"])
	}
}

func TestBuildOpenAIRequestThinkingFormats(t *testing.T) {
	models.RegisterProvider(models.ProviderSpec{
		ID: "fmt-test", DefaultAPI: "openai-completions", DefaultID: "m",
		Models: []models.Model{
			{Provider: "fmt-test", ID: "zai", Compat: &models.Compat{ThinkingFormat: "zai"}},
			{Provider: "fmt-test", ID: "qwen", Compat: &models.Compat{ThinkingFormat: "qwen"}},
			{Provider: "fmt-test", ID: "ds", Compat: &models.Compat{ThinkingFormat: "deepseek"}},
			{Provider: "fmt-test", ID: "or", Compat: &models.Compat{ThinkingFormat: "openrouter"}},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider("fmt-test") })

	body, err := buildOpenAIRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "fmt-test", Model: "zai", Thinking: "high"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	th, _ := req["thinking"].(map[string]any)
	if th["type"] != "enabled" {
		t.Fatalf("zai thinking = %#v", req["thinking"])
	}
	if _, ok := req["reasoning_effort"]; ok {
		t.Fatalf("zai should drop reasoning_effort: %#v", req)
	}

	body, _ = buildOpenAIRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "fmt-test", Model: "qwen", Thinking: "low"})
	_ = json.Unmarshal(body, &req)
	if req["enable_thinking"] != true {
		t.Fatalf("qwen = %#v", req)
	}

	body, _ = buildOpenAIRequest(Context{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
		Tools:    []Tool{{Name: "read", Parameters: map[string]any{"type": "object"}, ConstrainedSampling: &ConstrainedSampling{Type: "json_schema", Strict: "prefer"}}},
	}, Options{Provider: "fmt-test", Model: "ds", Thinking: "medium"})
	_ = json.Unmarshal(body, &req)
	th, _ = req["thinking"].(map[string]any)
	if th["type"] != "enabled" {
		t.Fatalf("deepseek = %#v", req["thinking"])
	}
	tools, _ := req["tools"].([]any)
	fn, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if _, ok := fn["strict"]; ok {
		t.Fatalf("unknown provider should omit strict: %#v", fn)
	}
}

func TestAnthropicThinkingShapes(t *testing.T) {
	on := true
	off := false
	low := "low"
	mapped := "max"
	models.RegisterProvider(models.ProviderSpec{
		ID: "think-ant", DefaultAPI: "anthropic-messages", DefaultID: "budget",
		Models: []models.Model{
			{Provider: "think-ant", ID: "budget"},
			{Provider: "think-ant", ID: "adaptive", Compat: &models.Compat{ForceAdaptiveThinking: &on}},
			{Provider: "think-ant", ID: "mapped", Compat: &models.Compat{ForceAdaptiveThinking: &on}, ThinkingLevelMap: map[string]*string{"high": &mapped, "minimal": &low}},
			{Provider: "think-ant", ID: "forced-off", Compat: &models.Compat{ForceAdaptiveThinking: &off}},
			{Provider: "think-ant", ID: "reason-off", Reasoning: &on},
			{Provider: "think-ant", ID: "off-null", Reasoning: &on, ThinkingLevelMap: map[string]*string{"off": nil}},
			{Provider: "think-ant", ID: "plain", Reasoning: &off},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider("think-ant") })

	body := func(id, level, display string) map[string]any {
		t.Helper()
		raw, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
			Options{Provider: "think-ant", Model: id, Thinking: level, ThinkingDisplay: display})
		if err != nil {
			t.Fatal(err)
		}
		var req map[string]any
		if err := json.Unmarshal(raw, &req); err != nil {
			t.Fatal(err)
		}
		return req
	}
	thinking := func(req map[string]any) map[string]any {
		t.Helper()
		th, _ := req["thinking"].(map[string]any)
		return th
	}

	adaptive := body("adaptive", "high", "")
	th := thinking(adaptive)
	if th["type"] != "adaptive" || th["display"] != "summarized" {
		t.Fatalf("adaptive = %#v", th)
	}
	if _, ok := th["budget_tokens"]; ok {
		t.Fatalf("adaptive budget = %#v", th)
	}
	if _, ok := th["block_binding"]; ok {
		t.Fatalf("adaptive binding = %#v", th)
	}
	oc, _ := adaptive["output_config"].(map[string]any)
	if oc["effort"] != "high" {
		t.Fatalf("unmapped high effort = %#v", oc)
	}

	minimal := body("adaptive", "minimal", "")
	oc, _ = minimal["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Fatalf("unmapped minimal effort = %#v", oc)
	}
	medium := body("adaptive", "medium", "")
	oc, _ = medium["output_config"].(map[string]any)
	if oc["effort"] != "medium" {
		t.Fatalf("unmapped medium effort = %#v", oc)
	}
	mappedReq := body("mapped", "high", "")
	oc, _ = mappedReq["output_config"].(map[string]any)
	if oc["effort"] != "max" {
		t.Fatalf("mapped effort = %#v", oc)
	}

	budget := body("budget", "high", "")
	th = thinking(budget)
	if th["type"] != "enabled" || th["budget_tokens"] != float64(10000) || th["display"] != "summarized" {
		t.Fatalf("budget = %#v", th)
	}
	if _, ok := budget["output_config"]; ok {
		t.Fatalf("budget output_config = %#v", budget["output_config"])
	}

	disabled := thinking(body("reason-off", "off", ""))
	if disabled["type"] != "disabled" || len(disabled) != 1 {
		t.Fatalf("disabled = %#v", disabled)
	}
	if _, ok := body("off-null", "off", "")["thinking"]; ok {
		t.Fatal("off:null should omit thinking")
	}
	if _, ok := body("plain", "off", "")["thinking"]; ok {
		t.Fatal("non-reasoning off should omit thinking")
	}
	if _, ok := body("reason-off", "", "")["thinking"]; ok {
		t.Fatal("empty thinking should omit thinking")
	}

	omitted := thinking(body("adaptive", "low", "omitted"))
	if omitted["display"] != "omitted" {
		t.Fatalf("display override = %#v", omitted)
	}
	oc, _ = body("adaptive", "low", "omitted")["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Fatalf("low effort = %#v", oc)
	}
	ignored := thinking(body("budget", "high", "nope"))
	if ignored["display"] != "summarized" {
		t.Fatalf("invalid display = %#v", ignored)
	}

	forcedOff := thinking(body("forced-off", "high", ""))
	if forcedOff["type"] != "enabled" || forcedOff["display"] != "summarized" {
		t.Fatalf("explicit false = %#v", forcedOff)
	}
}

func TestBuildAnthropicMidConvoEffort(t *testing.T) {
	models.RegisterProvider(models.ProviderSpec{
		ID: "ant-mid", DefaultAPI: "anthropic-messages", DefaultID: "claude",
		Models: []models.Model{{Provider: "ant-mid", ID: "claude", Compat: &models.Compat{SupportsMidConvoEffort: true}}},
	})
	t.Cleanup(func() { models.UnregisterProvider("ant-mid") })
	body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "ant-mid", Model: "claude", Thinking: "high", CacheRetention: "long"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	th, _ := req["thinking"].(map[string]any)
	if th["type"] != "adaptive" {
		t.Fatalf("thinking = %#v", th)
	}
	bind, _ := th["block_binding"].(map[string]any)
	if bind["prefix_mismatch_behavior"] != "drop_block" {
		t.Fatalf("binding = %#v", bind)
	}
	oc, _ := req["output_config"].(map[string]any)
	if oc["effort"] != "high" {
		t.Fatalf("output_config = %#v", oc)
	}

	body, err = buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "ant-mid", Model: "claude", Thinking: "low"})
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(body, &req)
	oc, _ = req["output_config"].(map[string]any)
	if oc["effort"] != "high" {
		t.Fatalf("top-level effort = %#v", oc)
	}
	msgs, _ := req["messages"].([]any)
	if len(msgs) == 0 || !reflect.DeepEqual(msgs[len(msgs)-1], effortMarker("low")) {
		t.Fatalf("low marker = %#v", msgs)
	}
}

func TestBuildAnthropicMidConvoEffortLevelSwitch(t *testing.T) {
	registerMidConvoModel(t)
	firstBody, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "one"}}},
		Options{Provider: "ant-mid", Model: "claude", Thinking: "low"})
	if err != nil {
		t.Fatal(err)
	}
	secondBody, err := buildAnthropicRequest(Context{Messages: []Message{
		{Role: RoleUser, Content: "one"},
		{Assistant: midConvoAssistant("ant-mid", "low")},
		{Role: RoleUser, Content: "two"},
	}}, Options{Provider: "ant-mid", Model: "claude", Thinking: "high"})
	if err != nil {
		t.Fatal(err)
	}

	first := decodeAnthropicRequest(t, firstBody)
	second := decodeAnthropicRequest(t, secondBody)
	if first["output_config"].(map[string]any)["effort"] != "high" || second["output_config"].(map[string]any)["effort"] != "high" {
		t.Fatalf("top-level effort = %#v %#v", first["output_config"], second["output_config"])
	}
	firstMsgs := first["messages"].([]any)
	secondMsgs := second["messages"].([]any)
	if roles := messageRoles(firstMsgs); !reflect.DeepEqual(roles, []string{"user", "system"}) {
		t.Fatalf("first roles = %#v", roles)
	}
	if userText(firstMsgs[0]) != "one" || !reflect.DeepEqual(firstMsgs[1], effortMarker("low")) {
		t.Fatalf("first messages = %#v", firstMsgs)
	}
	if roles := messageRoles(secondMsgs); !reflect.DeepEqual(roles, []string{"user", "system", "assistant", "user", "system"}) {
		t.Fatalf("second roles = %#v", roles)
	}
	if userText(secondMsgs[0]) != "one" || !reflect.DeepEqual(secondMsgs[1], effortMarker("low")) {
		t.Fatalf("historical prefix = %#v", secondMsgs[:2])
	}
	if userText(secondMsgs[3]) != "two" || !reflect.DeepEqual(secondMsgs[len(secondMsgs)-1], effortMarker("high")) {
		t.Fatalf("current tail = %#v", secondMsgs[3:])
	}
}

func messageRoles(msgs []any) []string {
	out := make([]string, len(msgs))
	for i, msg := range msgs {
		m, _ := msg.(map[string]any)
		out[i], _ = m["role"].(string)
	}
	return out
}

func userText(msg any) string {
	m, _ := msg.(map[string]any)
	switch content := m["content"].(type) {
	case string:
		return content
	case []any:
		if len(content) == 0 {
			return ""
		}
		block, _ := content[0].(map[string]any)
		text, _ := block["text"].(string)
		return text
	default:
		return ""
	}
}

func TestBuildAnthropicMidConvoEffortSkipsLegacyAndOtherProvider(t *testing.T) {
	registerMidConvoModel(t)
	body, err := buildAnthropicRequest(Context{Messages: []Message{
		{Role: RoleUser, Content: "one"},
		{Assistant: midConvoAssistant("ant-mid", "")},
		{Role: RoleUser, Content: "two"},
		{Assistant: midConvoAssistant("other-provider", "low")},
		{Role: RoleUser, Content: "three"},
	}}, Options{Provider: "ant-mid", Model: "claude", Thinking: "medium"})
	if err != nil {
		t.Fatal(err)
	}
	req := decodeAnthropicRequest(t, body)
	var markers []any
	for _, msg := range req["messages"].([]any) {
		m, _ := msg.(map[string]any)
		if m["role"] == "system" {
			markers = append(markers, msg)
		}
	}
	if len(markers) != 1 || !reflect.DeepEqual(markers[0], effortMarker("medium")) {
		t.Fatalf("markers = %#v", markers)
	}
}

func registerMidConvoModel(t *testing.T) {
	t.Helper()
	models.RegisterProvider(models.ProviderSpec{
		ID: "ant-mid", DefaultAPI: "anthropic-messages", DefaultID: "claude",
		Models: []models.Model{{Provider: "ant-mid", ID: "claude", Compat: &models.Compat{SupportsMidConvoEffort: true}}},
	})
	t.Cleanup(func() { models.UnregisterProvider("ant-mid") })
}

func midConvoAssistant(provider, level string) *AssistantMessage {
	msg := &AssistantMessage{
		Role:     RoleAssistant,
		API:      "anthropic-messages",
		Provider: provider,
		Model:    "claude",
		Content: []*Content{
			{Type: KindThinking, Thinking: "reasoning", ThinkingSignature: "signature"},
			{Type: KindText, Text: "answer"},
		},
	}
	msg.ProviderThinkingLevel = level
	return msg
}

func effortMarker(effort string) map[string]any {
	return map[string]any{
		"role":          "system",
		"content":       []any{},
		"output_config": map[string]any{"effort": effort},
	}
}

func TestBuildAnthropicMidConvoEffortSelectedLevel(t *testing.T) {
	high := "high"
	models.SetUserOverlay("anthropic", []models.Model{{
		ID:               "claude-opus-5-5",
		Compat:           &models.Compat{SupportsMidConvoEffort: true},
		ThinkingLevelMap: map[string]*string{"high": &high},
	}})
	t.Cleanup(models.ClearOverlays)

	for _, level := range []string{"low", "xhigh"} {
		opts := Options{Provider: "anthropic", Model: "claude-opus-5-5", Thinking: level}
		body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}}, opts)
		if err != nil {
			t.Fatal(err)
		}
		req := decodeAnthropicRequest(t, body)
		oc, _ := req["output_config"].(map[string]any)
		if oc["effort"] != "high" {
			t.Fatalf("%s top-level effort = %#v", level, req["output_config"])
		}
		msgs, _ := req["messages"].([]any)
		if len(msgs) == 0 || !reflect.DeepEqual(msgs[len(msgs)-1], effortMarker(level)) {
			t.Fatalf("%s marker = %#v", level, msgs)
		}
		if got := activeMidConvoEffort(opts); got != level {
			t.Fatalf("%s provider effort = %s", level, got)
		}
	}

	body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "anthropic", Model: "claude-opus-5-5", Thinking: "off"})
	if err != nil {
		t.Fatal(err)
	}
	req := decodeAnthropicRequest(t, body)
	if _, ok := req["output_config"]; ok {
		t.Fatalf("off output_config = %#v", req["output_config"])
	}
	for _, msg := range req["messages"].([]any) {
		m, _ := msg.(map[string]any)
		if m["role"] == "system" {
			t.Fatalf("off marker = %#v", msg)
		}
	}
}

func TestBuildAnthropicFable52MidConvoEffort(t *testing.T) {
	opts := Options{Provider: "anthropic", Model: "claude-fable-5-2", Thinking: "low"}
	body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	req := decodeAnthropicRequest(t, body)
	oc, _ := req["output_config"].(map[string]any)
	if oc["effort"] != "high" {
		t.Fatalf("top-level effort = %#v", req["output_config"])
	}
	msgs, _ := req["messages"].([]any)
	if len(msgs) == 0 || !reflect.DeepEqual(msgs[len(msgs)-1], effortMarker("low")) {
		t.Fatalf("marker = %#v", msgs)
	}
	fb, _ := req["fallbacks"].([]any)
	if len(fb) != 1 || fb[0].(map[string]any)["model"] != "claude-opus-5" {
		t.Fatalf("fallbacks = %#v", req["fallbacks"])
	}

	offBody, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "anthropic", Model: "claude-fable-5-2", Thinking: "off"})
	if err != nil {
		t.Fatal(err)
	}
	off := decodeAnthropicRequest(t, offBody)
	if _, ok := off["output_config"]; ok {
		t.Fatalf("off output_config = %#v", off["output_config"])
	}
}

func TestGatewayUnsupportedOffUsesLowestLevel(t *testing.T) {
	cases := []struct {
		provider, model string
	}{
		{"github-copilot", "claude-sonnet-5.5"},
		{"cloudflare-ai-gateway", "anthropic/claude-opus-5-5"},
		{"cloudflare-ai-gateway", "anthropic/claude-sonnet-5-5"},
		{"vercel-ai-gateway", "anthropic/claude-opus-5.5"},
		{"vercel-ai-gateway", "anthropic/claude-sonnet-5.5"},
	}
	for _, tc := range cases {
		body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
			Options{Provider: tc.provider, Model: tc.model, Thinking: "off"})
		if err != nil {
			t.Fatal(err)
		}
		req := decodeAnthropicRequest(t, body)
		th, _ := req["thinking"].(map[string]any)
		if th["type"] != "adaptive" {
			t.Fatalf("%s/%s thinking = %#v", tc.provider, tc.model, req["thinking"])
		}
		oc, _ := req["output_config"].(map[string]any)
		if oc["effort"] != "high" {
			t.Fatalf("%s/%s top-level effort = %#v", tc.provider, tc.model, req["output_config"])
		}
		msgs, _ := req["messages"].([]any)
		if len(msgs) == 0 || !reflect.DeepEqual(msgs[len(msgs)-1], effortMarker("low")) {
			t.Fatalf("%s/%s marker = %#v", tc.provider, tc.model, msgs)
		}
	}

	body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "anthropic", Model: "claude-opus-5-5", Thinking: "off"})
	if err != nil {
		t.Fatal(err)
	}
	req := decodeAnthropicRequest(t, body)
	if _, ok := req["thinking"]; ok {
		t.Fatalf("anthropic direct off should omit thinking: %#v", req["thinking"])
	}
}

func decodeAnthropicRequest(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	return req
}

func TestGoogleContentsReplayThoughtSignaturesAndImages(t *testing.T) {
	target := googleReplayTarget("gemini-3-flash")
	got := googleContents(Context{Messages: []Message{
		{Role: RoleUser, Content: "look", Images: []ImageContent{{Type: "image", Data: "QQ==", MimeType: "image/png"}}},
		googleAssistant(target, []*Content{
			{Type: KindThinking, Thinking: "hmm", ThinkingSignature: "tsig"},
			{Type: KindText, Text: "yo", TextSignature: "xsig"},
			{Type: KindToolCall, ToolID: "1", ToolName: "read", Arguments: map[string]any{"p": "a"}, ThinkingSignature: "csig"},
		}),
	}}, target)
	if len(got) != 3 {
		t.Fatalf("len=%d", len(got))
	}
	if got[0].Parts[0].Text != "look" {
		t.Fatalf("user text = %#v", got[0].Parts[0])
	}
	if got[0].Parts[1].InlineData == nil || got[0].Parts[1].InlineData.MIMEType != "image/png" {
		t.Fatalf("user image = %#v", got[0].Parts[1])
	}
	if string(got[1].Parts[0].ThoughtSignature) != "tsig" || !got[1].Parts[0].Thought {
		t.Fatalf("thinking part = %#v", got[1].Parts[0])
	}
	if string(got[1].Parts[1].ThoughtSignature) != "xsig" {
		t.Fatalf("text signature = %q", got[1].Parts[1].ThoughtSignature)
	}
	if got[1].Parts[2].FunctionCall == nil || string(got[1].Parts[2].ThoughtSignature) != "csig" {
		t.Fatalf("tool part = %#v", got[1].Parts[2])
	}
	fr := got[2].Parts[0].FunctionResponse
	if fr == nil || fr.ID != "1" || fr.Response["error"] != noResultProvided {
		t.Fatalf("orphan result = %#v", got[2].Parts[0])
	}
	if _, ok := fr.Response["output"]; ok {
		t.Fatalf("orphan output = %#v", fr.Response)
	}
}

func TestGoogleThinkingConfig(t *testing.T) {
	if googleThinkingConfig(Options{}) != nil {
		t.Fatal("off should omit thinking config")
	}
	if googleThinkingConfig(Options{Model: "gemini-4-argon", Thinking: "off", ThinkingBudget: 80}) != nil {
		t.Fatal("off should omit thinking config for a level model")
	}

	levelModels := []string{
		"gemini-4-argon",
		"gemini-3.1-pro-preview",
		"gemini-flash-latest",
		"gemini-flash-lite-latest",
		"gemma-4",
		"gemma4",
	}
	for _, id := range levelModels {
		cfg := googleThinkingConfig(Options{Model: id, Thinking: "medium", ThinkingBudget: 8192})
		if cfg == nil || cfg.ThinkingLevel != genai.ThinkingLevelMedium || cfg.ThinkingBudget != nil || !cfg.IncludeThoughts {
			t.Fatalf("%s = %+v", id, cfg)
		}
	}

	budgetModels := []string{"gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite"}
	for _, id := range budgetModels {
		cfg := googleThinkingConfig(Options{Model: id, Thinking: "low", ThinkingBudget: 80})
		if cfg == nil || cfg.ThinkingLevel != "" || cfg.ThinkingBudget == nil || *cfg.ThinkingBudget != 80 || !cfg.IncludeThoughts {
			t.Fatalf("%s = %+v", id, cfg)
		}
	}

	if googleThinkingConfig(Options{Model: "gemini-2.5-pro", Thinking: "low"}) != nil {
		t.Fatal("budget model without a budget should omit thinking config")
	}
}

func TestBedrockMessagesReplayReasoningAndImages(t *testing.T) {
	got := bedrockMessages(Context{Messages: []Message{
		{Role: RoleUser, Content: "look", Images: []ImageContent{{Type: "image", Data: "QQ==", MimeType: "image/png"}}},
		{Assistant: &AssistantMessage{Content: []*Content{
			{Type: KindThinking, Thinking: "plan", ThinkingSignature: "sig"},
			{Type: KindText, Text: "yo"},
		}}},
	}}, replayTarget{}, bedrockWire{})
	if len(got) != 2 {
		t.Fatalf("len=%d", len(got))
	}
	if len(got[0].Content) != 2 {
		t.Fatalf("user blocks=%d", len(got[0].Content))
	}
	if _, ok := got[0].Content[1].(*types.ContentBlockMemberImage); !ok {
		t.Fatalf("user image = %T", got[0].Content[1])
	}
	if _, ok := got[1].Content[0].(*types.ContentBlockMemberReasoningContent); !ok {
		t.Fatalf("assistant reasoning = %T", got[1].Content[0])
	}
}

func TestBedrockThinkingFields(t *testing.T) {
	if bedrockThinkingFields(Options{}) != nil {
		t.Fatal("off")
	}
	got := bedrockThinkingFields(Options{Thinking: "high"})
	thinking, _ := got["thinking"].(map[string]any)
	if thinking["type"] != "enabled" {
		t.Fatalf("%#v", got)
	}
}

func TestMapAnthropicStopRefusal(t *testing.T) {
	if mapAnthropicStopReason("refusal") != StopError {
		t.Fatal("refusal")
	}
	if mapAnthropicStopReason("sensitive") != StopError {
		t.Fatal("sensitive")
	}
}

func TestResolveWireAPIOpenCode(t *testing.T) {
	if got := resolveWireAPI("opencode", "gpt-5", "opencode"); got != "openai-responses" {
		t.Fatalf("%q", got)
	}
	if got := resolveWireAPI("opencode", "claude-sonnet-4", "opencode"); got != "anthropic-messages" {
		t.Fatalf("%q", got)
	}
}

func TestChatCompletionsStrictGate(t *testing.T) {
	on := true
	models.RegisterProvider(models.ProviderSpec{
		ID: "strict-gate", DefaultAPI: "openai-completions", DefaultID: "plain",
		Models: []models.Model{
			{Provider: "strict-gate", ID: "plain"},
			{Provider: "strict-gate", ID: "strict", Compat: &models.Compat{SupportsStrictMode: &on}},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider("strict-gate") })

	tool := Tool{Name: "read", Parameters: map[string]any{"type": "object"}, ConstrainedSampling: &ConstrainedSampling{Type: "json_schema", Strict: "prefer"}}
	ctx := Context{Tools: []Tool{tool}}

	assertStrict := func(opts Options, want bool) {
		t.Helper()
		body, err := buildOpenAIRequest(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		tools, _ := req["tools"].([]any)
		fn, _ := tools[0].(map[string]any)["function"].(map[string]any)
		_, has := fn["strict"]
		if has != want || (want && fn["strict"] != true) {
			t.Fatalf("opts=%+v strict=%#v want %v", opts, fn["strict"], want)
		}
	}
	assertStrict(Options{Provider: "strict-gate", Model: "plain"}, false)
	assertStrict(Options{Provider: "strict-gate", Model: "strict"}, true)
	assertStrict(Options{Provider: "cerebras", Model: "strict"}, false)
	assertStrict(Options{Provider: "unknown-provider", Model: "whatever"}, false)
}

func TestAnthropicAllowedFallbackModels(t *testing.T) {
	models.RegisterProvider(models.ProviderSpec{
		ID: "fb-ant", DefaultAPI: "anthropic-messages", DefaultID: "claude",
		Models: []models.Model{
			{Provider: "fb-ant", ID: "with", Compat: &models.Compat{AllowedFallbackModels: []models.FallbackModel{{Provider: "anthropic", Model: "claude-haiku-4"}}}},
			{Provider: "fb-ant", ID: "empty", Compat: &models.Compat{AllowedFallbackModels: []models.FallbackModel{}}},
			{Provider: "fb-ant", ID: "none"},
		},
	})
	t.Cleanup(func() { models.UnregisterProvider("fb-ant") })

	bodyFor := func(id string) map[string]any {
		t.Helper()
		body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}}, Options{Provider: "fb-ant", Model: id})
		if err != nil {
			t.Fatal(err)
		}
		var req map[string]any
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatal(err)
		}
		return req
	}
	with := bodyFor("with")
	fb, _ := with["fallbacks"].([]any)
	if len(fb) != 1 || fb[0].(map[string]any)["model"] != "claude-haiku-4" {
		t.Fatalf("fallbacks = %#v", with["fallbacks"])
	}
	if _, ok := bodyFor("empty")["fallbacks"]; ok {
		t.Fatal("empty allowedFallbackModels should omit fallbacks")
	}
	if _, ok := bodyFor("none")["fallbacks"]; ok {
		t.Fatal("missing allowedFallbackModels should omit fallbacks")
	}
}

func TestOpenAIHTTPErrorCerebrasBodyless(t *testing.T) {
	if got := openAIHTTPError(400, "", true); got != "400 status code (no body)" {
		t.Fatalf("%q", got)
	}
	if got := openAIHTTPError(413, "  ", true); got != "413 status code (no body)" {
		t.Fatalf("%q", got)
	}
	if got := openAIHTTPError(400, "", false); got != "openai API error 400: " {
		t.Fatalf("%q", got)
	}
	if got := openAIHTTPError(400, "nope", true); got != "openai API error 400: nope" {
		t.Fatalf("%q", got)
	}
}
