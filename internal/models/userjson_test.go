package models

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadUserJSONOverridesAPIAndBaseURL(t *testing.T) {
	orig, _ := LookupProvider("openai")
	t.Cleanup(func() {
		ClearOverlays()
		RegisterProvider(orig)
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "openai": {
      "baseUrl": "https://proxy.example/v1",
      "api": "openai-completions",
      "models": [
        {"id": "gpt-4o", "api": "openai-completions"},
        {"id": "custom-model", "api": "openai-responses"}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("openai", "gpt-4o")
	if !ok || m.API != "openai-completions" {
		t.Fatalf("gpt-4o = %+v ok=%v, want openai-completions", m, ok)
	}
	if m.BaseURL != "https://proxy.example/v1" {
		t.Fatalf("baseUrl = %q", m.BaseURL)
	}
	custom, ok := Lookup("openai", "custom-model")
	if !ok || custom.API != "openai-responses" {
		t.Fatalf("custom-model = %+v ok=%v", custom, ok)
	}
	if APIFor("openai", "unknown") != "openai-completions" {
		t.Fatalf("provider default api = %q", APIFor("openai", "unknown"))
	}
}

func TestLoadUserJSONRegistersUnknownProvider(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("my-proxy")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{"providers":{"my-proxy":{"api":"openai-responses","baseUrl":"https://x","models":[{"id":"m1"}]}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("my-proxy", "m1")
	if !ok || m.API != "openai-responses" || m.BaseURL != "https://x" {
		t.Fatalf("got %+v ok=%v", m, ok)
	}
}

func TestLoadUserJSONReadsSessionAffinityFormat(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("affinity-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "affinity-json": {
      "api": "openai-completions",
      "baseUrl": "https://example.invalid/v1",
      "models": [
        {"id": "m1", "compat": {"sessionAffinityFormat": "openrouter"}},
        {"id": "m2"}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m1, ok := Lookup("affinity-json", "m1")
	if !ok || m1.Compat == nil || m1.Compat.SessionAffinityFormat != "openrouter" {
		t.Fatalf("m1 = %+v ok=%v", m1, ok)
	}
	m2, ok := Lookup("affinity-json", "m2")
	if !ok {
		t.Fatal("m2 missing")
	}
	if m2.Compat != nil && m2.Compat.SessionAffinityFormat != "" {
		t.Fatalf("m2 compat = %+v, want empty sessionAffinityFormat", m2.Compat)
	}
}

func TestLoadUserJSONReadsDeferredToolCompat(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("defer-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "defer-json": {
      "api": "openai-responses",
      "baseUrl": "https://example.invalid/v1",
      "models": [
        {"id": "m1", "compat": {"supportsAdditionalTools": true, "supportsToolSearch": true, "deferredToolsMode": "kimi"}}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("defer-json", "m1")
	if !ok || m.Compat == nil || !m.Compat.SupportsAdditionalTools || !m.Compat.SupportsToolSearch || m.Compat.DeferredToolsMode != "kimi" {
		t.Fatalf("m1 = %+v ok=%v", m.Compat, ok)
	}
}

func TestLoadUserJSONReadsOpenAICompatFlags(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("oai-flags-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "oai-flags-json": {
      "api": "openai-completions",
      "baseUrl": "https://example.invalid/v1",
      "models": [{
        "id": "m1",
        "compat": {
          "supportsStore": false,
          "supportsUsageInStreaming": false,
          "supportsDeveloperRole": false,
          "maxTokensField": "max_tokens",
          "requiresToolResultName": true,
          "requiresAssistantAfterToolResult": true,
          "requiresThinkingAsText": true,
          "requiresReasoningContentOnAssistantMessages": false,
          "openRouterRouting": {"only": ["anthropic"], "allow_fallbacks": false},
          "vercelGatewayRouting": {"only": ["bedrock"], "order": ["anthropic"]},
          "zaiToolStream": true,
          "thinkingTokenBudgetField": "thinking_budget",
          "supportsThinkingTokenBudget": true,
          "cacheControlFormat": "anthropic"
        }
      }]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("oai-flags-json", "m1")
	if !ok || m.Compat == nil {
		t.Fatalf("m1 = %+v ok=%v", m, ok)
	}
	c := m.Compat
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
	if c.RequiresToolResultName == nil || !*c.RequiresToolResultName ||
		c.RequiresAssistantAfterToolResult == nil || !*c.RequiresAssistantAfterToolResult ||
		c.RequiresThinkingAsText == nil || !*c.RequiresThinkingAsText {
		t.Fatalf("requires flags = %+v", c)
	}
	if c.RequiresReasoningContentOnAssistantMessages == nil || *c.RequiresReasoningContentOnAssistantMessages {
		t.Fatalf("reasoning content flag = %v", c.RequiresReasoningContentOnAssistantMessages)
	}
	only, _ := c.OpenRouterRouting["only"].([]any)
	if len(only) != 1 || only[0] != "anthropic" || c.OpenRouterRouting["allow_fallbacks"] != false {
		t.Fatalf("openRouterRouting = %#v", c.OpenRouterRouting)
	}
	if c.VercelGatewayRouting == nil || len(c.VercelGatewayRouting.Only) != 1 || c.VercelGatewayRouting.Only[0] != "bedrock" ||
		len(c.VercelGatewayRouting.Order) != 1 || c.VercelGatewayRouting.Order[0] != "anthropic" {
		t.Fatalf("vercel = %#v", c.VercelGatewayRouting)
	}
	if c.ZaiToolStream == nil || !*c.ZaiToolStream {
		t.Fatalf("zaiToolStream = %v", c.ZaiToolStream)
	}
	if c.ThinkingTokenBudgetField != "thinking_budget" || c.SupportsThinkingTokenBudget == nil || !*c.SupportsThinkingTokenBudget {
		t.Fatalf("budget = %q %v", c.ThinkingTokenBudgetField, c.SupportsThinkingTokenBudget)
	}
	if c.CacheControlFormat != "anthropic" {
		t.Fatalf("cacheControlFormat = %q", c.CacheControlFormat)
	}
}

func TestLoadUserJSONAppliesProviderFinishReason(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("finish-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "finish-json": {
      "api": "openai-completions",
      "baseUrl": "https://example.invalid/v1",
      "compat": {
        "supportsFinishReason": false,
        "supportsStore": false
      },
      "models": [
        {"id": "inherit"},
        {"id": "strict", "compat": {"supportsFinishReason": true, "thinkingFormat": "keep"}},
        {"id": "infer", "compat": {"supportsFinishReason": false}}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	inherit, ok := Lookup("finish-json", "inherit")
	if !ok || inherit.Compat == nil || inherit.Compat.SupportsFinishReason == nil || *inherit.Compat.SupportsFinishReason {
		t.Fatalf("inherit = %+v ok=%v, want supportsFinishReason=false", inherit.Compat, ok)
	}
	if inherit.Compat.SupportsStore != nil {
		t.Fatalf("provider supportsStore should stay unset, got %v", inherit.Compat.SupportsStore)
	}
	strict, ok := Lookup("finish-json", "strict")
	if !ok || strict.Compat == nil || strict.Compat.SupportsFinishReason == nil || !*strict.Compat.SupportsFinishReason {
		t.Fatalf("strict = %+v ok=%v, want supportsFinishReason=true", strict.Compat, ok)
	}
	if strict.Compat.ThinkingFormat != "keep" {
		t.Fatalf("thinking format = %q", strict.Compat.ThinkingFormat)
	}
	infer, ok := Lookup("finish-json", "infer")
	if !ok || infer.Compat == nil || infer.Compat.SupportsFinishReason == nil || *infer.Compat.SupportsFinishReason {
		t.Fatalf("infer = %+v ok=%v, want supportsFinishReason=false", infer.Compat, ok)
	}
}

func TestLoadUserJSONReadsSupportsMaxOutputTokens(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("maxout-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "maxout-json": {
      "api": "openai-responses",
      "baseUrl": "https://example.invalid/v1",
      "models": [
        {"id": "m1", "compat": {"supportsMaxOutputTokens": false}},
        {"id": "m2", "compat": {"supportsMaxOutputTokens": true}},
        {"id": "m3"}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m1, ok := Lookup("maxout-json", "m1")
	if !ok || m1.Compat == nil || m1.Compat.SupportsMaxOutputTokens == nil || *m1.Compat.SupportsMaxOutputTokens {
		t.Fatalf("m1 = %+v ok=%v, want supportsMaxOutputTokens=false", m1, ok)
	}
	m2, ok := Lookup("maxout-json", "m2")
	if !ok || m2.Compat == nil || m2.Compat.SupportsMaxOutputTokens == nil || !*m2.Compat.SupportsMaxOutputTokens {
		t.Fatalf("m2 = %+v ok=%v, want supportsMaxOutputTokens=true", m2, ok)
	}
	m3, ok := Lookup("maxout-json", "m3")
	if !ok {
		t.Fatal("m3 missing")
	}
	if m3.Compat != nil && m3.Compat.SupportsMaxOutputTokens != nil {
		t.Fatalf("m3 compat = %+v, want unset supportsMaxOutputTokens", m3.Compat)
	}
}

func TestLoadUserJSONReadsSendSessionAffinityHeaders(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("aff-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "aff-json": {
      "api": "anthropic-messages",
      "baseUrl": "https://example.invalid/v1",
      "models": [
        {"id": "m1", "compat": {"sendSessionAffinityHeaders": true}},
        {"id": "m2"}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m1, ok := Lookup("aff-json", "m1")
	if !ok || m1.Compat == nil || !m1.Compat.SendSessionAffinityHeaders {
		t.Fatalf("m1 = %+v ok=%v, want sendSessionAffinityHeaders=true", m1, ok)
	}
	m2, ok := Lookup("aff-json", "m2")
	if !ok {
		t.Fatal("m2 missing")
	}
	if m2.Compat != nil && m2.Compat.SendSessionAffinityHeaders {
		t.Fatalf("m2 compat = %+v, want sendSessionAffinityHeaders unset", m2.Compat)
	}
}

func TestLoadUserJSONMergesImageResize(t *testing.T) {
	orig, _ := LookupProvider("openai")
	t.Cleanup(func() {
		ClearOverlays()
		RegisterProvider(orig)
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "openai": {
      "models": [
        {"id": "gpt-4o", "inputLimits": {"images": {"resize": {"maxWidth": 1568, "jpegQuality": 75}}}}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("openai", "gpt-4o")
	if !ok {
		t.Fatal("gpt-4o missing")
	}
	resize := m.ImageResize()
	if resize == nil || resize.MaxWidth == nil || *resize.MaxWidth != 1568 {
		t.Fatalf("maxWidth = %+v", resize)
	}
	if resize.JPEGQuality == nil || *resize.JPEGQuality != 75 {
		t.Fatalf("jpegQuality = %+v", resize)
	}
	if resize.MaxHeight != nil || resize.MaxBytes != nil {
		t.Fatalf("unset resize fields = %+v", resize)
	}
	if m.MaxTokens != 16384 {
		t.Fatalf("maxTokens = %d", m.MaxTokens)
	}
}

func TestLoadUserJSONExposesAPIKey(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("co-userjson")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "co-userjson": {
      "baseUrl": "https://example.invalid/v1",
      "api": "openai-completions",
      "apiKey": "sk-test",
      "models": [{"id": "GLM-5.3", "name": "GLM-5.3"}]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	var found UserJSONProvider
	for _, p := range UserJSONProviders() {
		if p.ID == "co-userjson" {
			found = p
			break
		}
	}
	if found.ID == "" {
		t.Fatal("co-userjson missing from UserJSONProviders")
	}
	if found.APIKey != "sk-test" {
		t.Fatalf("apiKey = %q", found.APIKey)
	}
	if found.API != "openai-completions" || found.BaseURL != "https://example.invalid/v1" {
		t.Fatalf("got %+v", found)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("models.json mode=%o", st.Mode().Perm())
	}
}

func TestLoadUserJSONSamplingParams(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("samp-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "samp-json": {
      "api": "openai-completions",
      "baseUrl": "http://127.0.0.1:8080/v1",
      "models": [
        {"id": "local", "samplingParams": {"temperature": 1, "top_k": 0, "min_p": 0.05, "vendor_flag": false}},
        {"id": "plain", "samplingParams": {}}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("samp-json", "local")
	if !ok {
		t.Fatal("local missing")
	}
	if m.SamplingParams["temperature"] != float64(1) || m.SamplingParams["top_k"] != float64(0) {
		t.Fatalf("params = %#v", m.SamplingParams)
	}
	if m.SamplingParams["min_p"] != 0.05 || m.SamplingParams["vendor_flag"] != false {
		t.Fatalf("unknown/zero params = %#v", m.SamplingParams)
	}
	plain, ok := Lookup("samp-json", "plain")
	if !ok || len(plain.SamplingParams) != 0 {
		t.Fatalf("empty object = %#v ok=%v", plain.SamplingParams, ok)
	}
}

func TestLoadUserJSONSamplingParamsByThinkingLevel(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("samp-level-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "samp-level-json": {
      "api": "openai-completions",
      "baseUrl": "http://127.0.0.1:8080/v1",
      "models": [
        {
          "id": "local",
          "samplingParams": {"temperature": 1, "top_p": 0.95},
          "samplingParamsByThinkingLevel": {
            "off": {"temperature": 0.7, "top_k": 0},
            "high": {"top_p": 0.5},
            "low": null
          }
        },
        {"id": "plain", "samplingParams": {"temperature": 0.3}}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("samp-level-json", "local")
	if !ok {
		t.Fatal("local missing")
	}
	off := m.SamplingParamsByThinkingLevel["off"]
	if off["temperature"] != float64(0.7) || off["top_k"] != float64(0) {
		t.Fatalf("off = %#v", off)
	}
	if m.SamplingParamsByThinkingLevel["high"]["top_p"] != float64(0.5) {
		t.Fatalf("high = %#v", m.SamplingParamsByThinkingLevel["high"])
	}
	if _, present := m.SamplingParamsByThinkingLevel["low"]; present {
		t.Fatalf("null level kept: %#v", m.SamplingParamsByThinkingLevel["low"])
	}
	if m.SamplingParams["temperature"] != float64(1) || m.SamplingParams["top_p"] != 0.95 {
		t.Fatalf("model params = %#v", m.SamplingParams)
	}
	plain, ok := Lookup("samp-level-json", "plain")
	if !ok || len(plain.SamplingParamsByThinkingLevel) != 0 || plain.SamplingParams["temperature"] != 0.3 {
		t.Fatalf("plain = %#v byLevel=%#v ok=%v", plain.SamplingParams, plain.SamplingParamsByThinkingLevel, ok)
	}
}

func TestLoadUserJSONForceAdaptiveThinkingFalse(t *testing.T) {
	on := true
	RegisterProvider(ProviderSpec{
		ID: "adapt-json", DefaultAPI: "anthropic-messages", DefaultID: "m",
		Models: []Model{{
			Provider: "adapt-json", ID: "m",
			Compat: &Compat{ForceAdaptiveThinking: &on, ThinkingFormat: "keep"},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("adapt-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "adapt-json": {
      "models": [
        {"id": "m", "compat": {"forceAdaptiveThinking": false}}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("adapt-json", "m")
	if !ok || m.Compat == nil || m.Compat.ForceAdaptiveThinking == nil || *m.Compat.ForceAdaptiveThinking {
		t.Fatalf("forceAdaptiveThinking = %+v ok=%v", m.Compat, ok)
	}
	if m.Compat.ThinkingFormat != "keep" {
		t.Fatalf("thinking format lost: %+v", m.Compat)
	}
}

func TestOpenAICatalogUsesResponsesAPI(t *testing.T) {
	if APIFor("openai", "gpt-4o") != "openai-responses" {
		t.Fatalf("openai gpt-4o api = %q", APIFor("openai", "gpt-4o"))
	}
}

func TestLoadUserJSONReadsAnthropicCompatFlags(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("ant-flags-json")
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "models.json")
	body := `{
  "providers": {
    "ant-flags-json": {
      "api": "anthropic-messages",
      "baseUrl": "https://example.invalid/v1",
      "models": [
        {"id": "on", "compat": {
          "supportsEagerToolInputStreaming": true,
          "supportsCacheControlOnTools": true,
          "supportsTemperature": true,
          "allowEmptySignature": true,
          "supportsStrictTools": true
        }},
        {"id": "off", "compat": {
          "supportsEagerToolInputStreaming": false,
          "supportsCacheControlOnTools": false,
          "supportsTemperature": false,
          "allowEmptySignature": false,
          "supportsStrictTools": false
        }},
        {"id": "unset"}
      ]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	on, ok := Lookup("ant-flags-json", "on")
	if !ok || on.Compat == nil {
		t.Fatalf("on = %+v ok=%v", on, ok)
	}
	assertCompatBool(t, on.Compat.SupportsEagerToolInputStreaming, true)
	assertCompatBool(t, on.Compat.SupportsCacheControlOnTools, true)
	assertCompatBool(t, on.Compat.SupportsTemperature, true)
	assertCompatBool(t, on.Compat.AllowEmptySignature, true)
	assertCompatBool(t, on.Compat.SupportsStrictTools, true)

	off, ok := Lookup("ant-flags-json", "off")
	if !ok || off.Compat == nil {
		t.Fatalf("off = %+v ok=%v", off, ok)
	}
	assertCompatBool(t, off.Compat.SupportsEagerToolInputStreaming, false)
	assertCompatBool(t, off.Compat.SupportsCacheControlOnTools, false)
	assertCompatBool(t, off.Compat.SupportsTemperature, false)
	assertCompatBool(t, off.Compat.AllowEmptySignature, false)
	assertCompatBool(t, off.Compat.SupportsStrictTools, false)

	unset, ok := Lookup("ant-flags-json", "unset")
	if !ok {
		t.Fatal("unset missing")
	}
	if unset.Compat != nil && (unset.Compat.SupportsEagerToolInputStreaming != nil ||
		unset.Compat.SupportsCacheControlOnTools != nil ||
		unset.Compat.SupportsTemperature != nil ||
		unset.Compat.AllowEmptySignature != nil ||
		unset.Compat.SupportsStrictTools != nil) {
		t.Fatalf("unset compat = %+v", unset.Compat)
	}
}

func assertCompatBool(t *testing.T, got *bool, want bool) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("bool = %v, want %v", got, want)
	}
}

func TestLoadUserJSONReadsHeaders(t *testing.T) {
	origCodex, _ := LookupProvider("openai-codex")
	origNvidia, ok := LookupProvider("nvidia")
	if !ok || origNvidia.Headers["NVCF-POLL-SECONDS"] != "3600" {
		t.Fatalf("nvidia headers = %#v", origNvidia.Headers)
	}
	t.Cleanup(func() {
		ClearOverlays()
		RegisterProvider(origCodex)
		RegisterProvider(origNvidia)
		UnregisterProvider("hdr-prov")
	})
	RegisterProvider(ProviderSpec{
		ID:         "hdr-prov",
		DefaultAPI: "openai-completions",
		Models: []Model{{
			ID:      "m1",
			Headers: map[string]string{"X-Catalog": "1", "X-Old": "old"},
		}},
	})
	path := filepath.Join(t.TempDir(), "models.json")
	body := `{
  "providers": {
    "openai-codex": {
      "headers": {"originator": "from-provider", "User-Agent": "ua-provider"},
      "models": [{"id": "gpt-6.1-sol", "headers": {"Originator": "from-model", "User-Agent": ""}}]
    },
    "hdr-prov": {
      "headers": {"X-Provider": "p"},
      "models": [{"id": "m1", "headers": {"X-Model": "2"}}]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	spec, ok := LookupProvider("openai-codex")
	if !ok || len(spec.Headers) != 0 {
		t.Fatalf("codex spec headers = %#v", spec.Headers)
	}
	nvidia, _ := LookupProvider("nvidia")
	if nvidia.Headers["NVCF-POLL-SECONDS"] != "3600" {
		t.Fatalf("nvidia headers = %#v", nvidia.Headers)
	}
	got, ok := UserJSONProviderByID("openai-codex")
	if !ok || got.Headers["originator"] != "from-provider" || got.Headers["User-Agent"] != "ua-provider" {
		t.Fatalf("provider headers = %#v ok=%v", got.Headers, ok)
	}
	m, ok := Lookup("openai-codex", "gpt-6.1-sol")
	if !ok || m.Headers["Originator"] != "from-model" || len(m.Headers) != 2 || m.Headers["User-Agent"] != "" {
		t.Fatalf("model headers = %#v ok=%v", m.Headers, ok)
	}
	replaced, ok := Lookup("hdr-prov", "m1")
	if !ok || replaced.Headers["X-Model"] != "2" || len(replaced.Headers) != 1 {
		t.Fatalf("replaced headers = %#v ok=%v", replaced.Headers, ok)
	}
	hdrSpec, _ := LookupProvider("hdr-prov")
	if len(hdrSpec.Headers) != 0 {
		t.Fatalf("hdr-prov spec headers = %#v", hdrSpec.Headers)
	}
	hdr, ok := UserJSONProviderByID("hdr-prov")
	if !ok || hdr.Headers["X-Provider"] != "p" || len(hdr.Headers) != 1 {
		t.Fatalf("hdr-prov headers = %#v ok=%v", hdr.Headers, ok)
	}
}

func TestLoadUserJSONStripsBOM(t *testing.T) {
	t.Cleanup(ClearOverlays)
	path := filepath.Join(t.TempDir(), "models.json")
	body := "\ufeff" + `{"providers":{"bomprov":{"baseUrl":"https://example.test/v1","api":"openai-completions","models":[{"id":"m1"}]}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("bomprov", "m1")
	if !ok || m.BaseURL != "https://example.test/v1" {
		t.Fatalf("model = %+v ok=%v", m, ok)
	}
}

func TestLoadUserJSONKeepsKimiCodingBaseURL(t *testing.T) {
	orig, ok := LookupProvider("kimi-coding")
	if !ok {
		t.Fatal("missing kimi-coding")
	}
	t.Cleanup(func() {
		ClearOverlays()
		RegisterProvider(orig)
	})
	path := filepath.Join(t.TempDir(), "models.json")
	const body = `{
  "providers": {
    "kimi-coding": { "baseUrl": "https://api.kimi.com/coding" }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	spec, ok := LookupProvider("kimi-coding")
	if !ok || spec.BaseURL != "https://api.kimi.com/coding" {
		t.Fatalf("baseUrl = %q ok=%v", spec.BaseURL, ok)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Fatalf("models.json rewritten:\n%s", got)
	}
}

func TestLoadUserJSONKeepsSchema(t *testing.T) {
	t.Cleanup(ClearOverlays)
	path := filepath.Join(t.TempDir(), "models.json")
	const schema = "https://raw.githubusercontent.com/Lowpower/pigo/main/docs/schemas/models.schema.json"
	body := `{
  "$schema": "` + schema + `",
  "providers": {
    "local": {
      "baseUrl": "http://127.0.0.1:8080/v1",
      "api": "openai-completions",
      "models": [{"id": "my-model"}]
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("local", "my-model")
	if !ok || m.BaseURL != "http://127.0.0.1:8080/v1" {
		t.Fatalf("model = %+v ok=%v", m, ok)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != body {
		t.Fatalf("models.json rewritten:\n%s", got)
	}
}

func TestLoadUserJSONModelOverridesPatchChatModels(t *testing.T) {
	low := "low-base"
	high := "high-base"
	on := true
	width, height := 100, 200
	RegisterProvider(ProviderSpec{
		ID: "ovr-json", DefaultAPI: "openai-completions", BaseURL: "https://base.example/v1",
		Models: []Model{
			{
				Provider: "ovr-json", ID: "chat-1", Name: "Old",
				API: "openai-completions", BaseURL: "https://base.example/v1",
				Reasoning: &on, ContextWindow: 1000, MaxTokens: 100,
				Input: []string{"text", "image"},
				Cost: &Cost{
					Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4,
					Tiers: []CostTier{{InputTokensAbove: 50, Input: 9}},
				},
				PromptCache:      &PromptCache{Short: 300, Long: 3600},
				ThinkingLevelMap: map[string]*string{"low": &low, "high": &high},
				SamplingParams:   map[string]any{"temperature": 0.2, "top_p": 0.9},
				SamplingParamsByThinkingLevel: map[string]map[string]any{
					"high": {"temperature": float64(1)},
				},
				Headers:     map[string]string{"X-Builtin": "base"},
				InputLimits: &InputLimits{Images: &ImageInputLimits{Resize: &ImageResize{MaxWidth: &width, MaxHeight: &height}}},
				Compat: &Compat{
					ThinkingFormat:          "keep",
					SupportsMidConvoEffort:  true,
					SupportsAdditionalTools: true,
					OpenRouterRouting:       map[string]any{"only": []any{"a"}, "extra": "keep"},
					VercelGatewayRouting:    &VercelGatewayRouting{Only: []string{"a"}, Order: []string{"z"}},
					ChatTemplateKwargs:      map[string]any{"a": "1"},
				},
			},
			{Provider: "ovr-json", ID: "chat-1", Type: "classifier", Name: "Classy", API: "openai-completions", ContextWindow: 10},
			{Provider: "ovr-json", ID: "chat-1", Type: "image", Name: "Img", API: "openai-completions"},
			{
				Provider: "ovr-json", ID: "chat-tiers", Name: "Tiers",
				API: "openai-completions", ContextWindow: 1000,
				Cost: &Cost{Input: 1, Output: 2, Tiers: []CostTier{{InputTokensAbove: 50, Input: 9}}},
			},
			{Provider: "ovr-json", ID: "chat-keep", Name: "Stay", API: "openai-completions", ContextWindow: 7},
			{Provider: "ovr-json", ID: "chat-zero", Name: "Zero", API: "openai-completions", ContextWindow: 1000, MaxTokens: 100},
		},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("ovr-json")
	})
	path := filepath.Join(t.TempDir(), "models.json")
	body := `{
  "providers": {
    "ovr-json": {
      "modelOverrides": {
        "chat-1": {
          "name": "New",
          "reasoning": false,
          "contextWindow": 4096,
          "maxTokens": 0,
          "input": [],
          "cost": {"input": 0, "cacheRead": 0.5},
          "promptCache": {"short": 120},
          "thinkingLevelMap": {"low": "low-over", "high": null},
          "samplingParams": {"temperature": 0.7},
          "samplingParamsByThinkingLevel": {"high": {"top_k": 20}, "low": {"temperature": 0}},
          "headers": {"X-Builtin": "", "X-Override": "yes", "X-Skip": ""},
          "inputLimits": {"images": {"resize": {"maxBytes": 50}}},
          "compat": {
            "supportsMidConvoEffort": false,
            "openRouterRouting": {"only": ["b"]},
            "vercelGatewayRouting": {"only": ["b"]},
            "chatTemplateKwargs": {"b": "2"}
          }
        },
        "chat-tiers": {"cost": {"tiers": [{"inputTokensAbove": 1, "input": 2}]}},
        "chat-keep": {},
        "chat-zero": {"contextWindow": 0, "maxTokens": 0},
        "missing": {"contextWindow": 1}
      }
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}

	var chat Model
	foundChat := false
	for _, m := range AllModels() {
		if m.Provider != "ovr-json" || m.ID != "chat-1" {
			continue
		}
		switch m.ModelType() {
		case "chat":
			chat = m
			foundChat = true
		case "classifier":
			if m.Name != "Classy" || m.ContextWindow != 10 {
				t.Fatalf("classifier changed: %+v", m)
			}
		case "image":
			if m.Name != "Img" {
				t.Fatalf("image changed: %+v", m)
			}
		}
	}
	if !foundChat {
		t.Fatal("chat model missing")
	}
	if chat.Name != "New" || chat.API != "openai-completions" || chat.BaseURL != "https://base.example/v1" {
		t.Fatalf("identity = %+v", chat)
	}
	if chat.Reasoning == nil || *chat.Reasoning {
		t.Fatalf("reasoning = %v", chat.Reasoning)
	}
	if chat.ContextWindow != 4096 || chat.MaxTokens != 0 {
		t.Fatalf("window=%d max=%d", chat.ContextWindow, chat.MaxTokens)
	}
	if len(chat.Input) != 0 {
		t.Fatalf("input = %#v", chat.Input)
	}
	if chat.Cost == nil || chat.Cost.Input != 0 || chat.Cost.Output != 2 || chat.Cost.CacheRead != 0.5 || chat.Cost.CacheWrite != 4 {
		t.Fatalf("cost = %+v", chat.Cost)
	}
	if len(chat.Cost.Tiers) != 1 || chat.Cost.Tiers[0].InputTokensAbove != 50 || chat.Cost.Tiers[0].Input != 9 {
		t.Fatalf("tiers = %+v", chat.Cost.Tiers)
	}
	if chat.PromptCache == nil || chat.PromptCache.Short != 120 || chat.PromptCache.Long != 3600 {
		t.Fatalf("promptCache = %+v", chat.PromptCache)
	}
	if got := chat.ThinkingLevelMap["low"]; got == nil || *got != "low-over" {
		t.Fatalf("low = %#v", chat.ThinkingLevelMap["low"])
	}
	if high, ok := chat.ThinkingLevelMap["high"]; !ok || high != nil {
		t.Fatalf("high = %#v ok=%v", high, ok)
	}
	if chat.SamplingParams["temperature"] != 0.7 || chat.SamplingParams["top_p"] != 0.9 {
		t.Fatalf("sampling = %#v", chat.SamplingParams)
	}
	highParams := chat.SamplingParamsByThinkingLevel["high"]
	if highParams["temperature"] != float64(1) || highParams["top_k"] != float64(20) {
		t.Fatalf("high sampling = %#v", highParams)
	}
	if chat.SamplingParamsByThinkingLevel["low"]["temperature"] != float64(0) {
		t.Fatalf("low sampling = %#v", chat.SamplingParamsByThinkingLevel["low"])
	}
	if chat.Headers["X-Builtin"] != "base" || chat.Headers["X-Override"] != "yes" {
		t.Fatalf("headers = %#v", chat.Headers)
	}
	if _, ok := chat.Headers["X-Skip"]; ok {
		t.Fatalf("empty header kept: %#v", chat.Headers)
	}
	resize := chat.ImageResize()
	if resize == nil || resize.MaxWidth == nil || *resize.MaxWidth != 100 || resize.MaxHeight == nil || *resize.MaxHeight != 200 {
		t.Fatalf("resize = %+v", resize)
	}
	if resize.MaxBytes == nil || *resize.MaxBytes != 50 {
		t.Fatalf("maxBytes = %+v", resize)
	}
	if chat.Compat == nil || chat.Compat.SupportsMidConvoEffort || !chat.Compat.SupportsAdditionalTools || chat.Compat.ThinkingFormat != "keep" {
		t.Fatalf("compat = %+v", chat.Compat)
	}
	only, ok := chat.Compat.OpenRouterRouting["only"].([]any)
	if !ok || len(only) != 1 || only[0] != "b" || chat.Compat.OpenRouterRouting["extra"] != "keep" {
		t.Fatalf("routing = %#v", chat.Compat.OpenRouterRouting)
	}
	gw := chat.Compat.VercelGatewayRouting
	if gw == nil || len(gw.Only) != 1 || gw.Only[0] != "b" || len(gw.Order) != 1 || gw.Order[0] != "z" {
		t.Fatalf("vercel = %+v", gw)
	}
	kwargs, ok := chat.Compat.ChatTemplateKwargs.(map[string]any)
	if !ok || kwargs["a"] != "1" || kwargs["b"] != "2" {
		t.Fatalf("kwargs = %#v", chat.Compat.ChatTemplateKwargs)
	}
	tiers, ok := Lookup("ovr-json", "chat-tiers")
	if !ok || tiers.Cost == nil || tiers.Cost.Input != 1 || tiers.Cost.Output != 2 {
		t.Fatalf("tier model cost = %+v ok=%v", tiers.Cost, ok)
	}
	if len(tiers.Cost.Tiers) != 1 || tiers.Cost.Tiers[0].InputTokensAbove != 1 || tiers.Cost.Tiers[0].Input != 2 {
		t.Fatalf("replaced tiers = %+v", tiers.Cost.Tiers)
	}
	kept, ok := Lookup("ovr-json", "chat-keep")
	if !ok || kept.Name != "Stay" || kept.ContextWindow != 7 {
		t.Fatalf("empty override changed model: %+v ok=%v", kept, ok)
	}
	zero, ok := Lookup("ovr-json", "chat-zero")
	if !ok || zero.ContextWindow != 0 || zero.MaxTokens != 0 {
		t.Fatalf("explicit zero = %+v ok=%v", zero, ok)
	}
	if _, ok := Lookup("ovr-json", "missing"); ok {
		t.Fatal("unknown override id was added")
	}

	cleared := filepath.Join(t.TempDir(), "cleared.json")
	if err := os.WriteFile(cleared, []byte(`{"providers":{}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(cleared); err != nil {
		t.Fatal(err)
	}
	restored, ok := Lookup("ovr-json", "chat-1")
	if !ok || restored.Name != "Old" || restored.ContextWindow != 1000 || restored.MaxTokens != 100 {
		t.Fatalf("override stuck after reload: %+v ok=%v", restored, ok)
	}
}

func TestLoadUserJSONModelOverridesApplyAfterModels(t *testing.T) {
	RegisterProvider(ProviderSpec{
		ID: "ovr-both", DefaultAPI: "openai-completions", BaseURL: "https://base.example/v1",
		Models: []Model{{
			Provider: "ovr-both", ID: "chat-1", Name: "Old",
			API: "openai-completions", BaseURL: "https://base.example/v1",
			ContextWindow: 1000,
			Cost:          &Cost{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4},
			Headers:       map[string]string{"X-Builtin": "base"},
		}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("ovr-both")
	})
	path := filepath.Join(t.TempDir(), "models.json")
	body := `{
  "providers": {
    "ovr-both": {
      "models": [
        {"id": "chat-1", "contextWindow": 5, "name": "FromList", "headers": {"X-A": "from-models", "X-C": "from-models"}, "cost": {"cacheRead": 8}},
        {"id": "added", "name": "Added"}
      ],
      "modelOverrides": {
        "chat-1": {
          "contextWindow": 9,
          "name": "Over",
          "headers": {"X-A": "from-override", "x-a": "also", "X-B": "from-override"}
        },
        "nope": {"name": "Nope"}
      }
    }
  }
}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("ovr-both", "chat-1")
	if !ok {
		t.Fatal("missing chat-1")
	}
	if m.Name != "Over" || m.ContextWindow != 9 {
		t.Fatalf("metadata = name %q window %d", m.Name, m.ContextWindow)
	}
	if m.Cost == nil || m.Cost.CacheRead != 8 || m.Cost.Input != 0 || m.Cost.Output != 0 {
		t.Fatalf("models[] cost = %+v", m.Cost)
	}
	if m.Headers["X-A"] != "from-models" || m.Headers["X-B"] != "from-override" || m.Headers["X-C"] != "from-models" {
		t.Fatalf("headers = %#v", m.Headers)
	}
	if _, ok := m.Headers["X-Builtin"]; ok {
		t.Fatalf("builtin header survived models[] replace: %#v", m.Headers)
	}
	if _, ok := m.Headers["x-a"]; ok {
		t.Fatalf("override header kept beside models[] header: %#v", m.Headers)
	}
	added, ok := Lookup("ovr-both", "added")
	if !ok || added.Name != "Added" {
		t.Fatalf("added = %+v ok=%v", added, ok)
	}
	if _, ok := Lookup("ovr-both", "nope"); ok {
		t.Fatal("unknown override id was added")
	}
}
