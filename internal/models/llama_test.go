package models

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Lowpower/pigo/internal/llama"
)

func TestApplyLlamaCatalogOverlaysSelectableModels(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen", "status": map[string]any{"value": "loaded"}},
					{"id": "hidden", "status": map[string]any{"value": "unloaded"}},
				},
			})
		case "/props":
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": false})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyLlamaCatalog(c, nil); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range Catalog() {
		if m.Provider == llama.ProviderID && m.ID == "qwen" {
			found = true
		}
		if m.ID == "hidden" {
			t.Fatalf("unloaded non-autoload model should not overlay: %+v", m)
		}
	}
	if !found {
		t.Fatal("loaded model missing from catalog overlay")
	}
}

func TestApplyLlamaCatalogHidesDecisionOnlyModelsFromChat(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen", "status": map[string]any{"value": "loaded"}, "architecture": map[string]any{"output_modalities": []string{"text"}}},
					{"id": "julia", "status": map[string]any{"value": "loaded"}, "architecture": map[string]any{"output_modalities": []string{"decisions"}}},
					{"id": "both", "status": map[string]any{"value": "loaded"}, "architecture": map[string]any{"output_modalities": []string{"text", "decisions"}}},
				},
			})
		case "/props":
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": false})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyLlamaCatalog(c, nil); err != nil {
		t.Fatal(err)
	}
	for _, m := range Catalog() {
		if m.Provider == llama.ProviderID && m.ID == "julia" {
			t.Fatalf("decision-only model in chat catalog: %+v", m)
		}
	}
	chat, ok := Lookup(llama.ProviderID, "qwen")
	if !ok || chat.ModelType() != "chat" {
		t.Fatalf("chat qwen = %+v ok=%v", chat, ok)
	}
	if _, ok := Lookup(llama.ProviderID, "both"); !ok {
		t.Fatal("text+decisions model should stay in the chat catalog")
	}
	got, ok := ModelOfType("classifier", llama.ProviderID, "julia")
	if !ok || got.API != "typesafe-system-one" || got.ModelType() != "classifier" {
		t.Fatalf("julia = %+v ok=%v", got, ok)
	}
	if got.BaseURL != llama.InferenceURL(c.ServerURL) {
		t.Fatalf("base = %q", got.BaseURL)
	}
	qwen, ok := ModelOfType("classifier", llama.ProviderID, "qwen")
	if !ok || qwen.API != "llama-cpp-classify" || qwen.BaseURL != c.ServerURL {
		t.Fatalf("qwen classifier = %+v ok=%v", qwen, ok)
	}
	both, ok := ModelOfType("classifier", llama.ProviderID, "both")
	if !ok || both.API != "typesafe-system-one" {
		t.Fatalf("both classifier = %+v ok=%v", both, ok)
	}
}

func TestApplyLlamaCatalogWritesContextWindow(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "from-meta", "status": map[string]any{"value": "loaded"}, "meta": map[string]any{"n_ctx": 32768, "n_ctx_train": 4096}},
					{"id": "from-train", "status": map[string]any{"value": "loaded"}, "meta": map[string]any{"n_ctx_train": 8192}},
					{"id": "from-args", "status": map[string]any{"value": "loaded", "args": []string{"--ctx-size", "16384"}}},
				},
			})
		case "/props":
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": false})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyLlamaCatalog(c, nil); err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, m := range Catalog() {
		if m.Provider == llama.ProviderID {
			got[m.ID] = m.ContextWindow
		}
	}
	if got["from-meta"] != 32768 || got["from-train"] != 8192 || got["from-args"] != 16384 {
		t.Fatalf("context windows = %#v", got)
	}
}

func TestApplyLlamaCatalogReadsEffortLevels(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	var propsModels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen", "status": map[string]any{"value": "loaded"}},
				},
			})
		case "/props":
			if model := r.URL.Query().Get("model"); model != "" {
				if r.URL.Query().Get("autoload") != "false" {
					t.Errorf("autoload = %q", r.URL.Query().Get("autoload"))
				}
				propsModels = append(propsModels, model)
				_ = json.NewEncoder(w).Encode(qwenEffortProps())
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": false})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyLlamaCatalog(c, nil); err != nil {
		t.Fatal(err)
	}
	if len(propsModels) != 1 || propsModels[0] != "qwen" {
		t.Fatalf("props models = %v", propsModels)
	}
	got, ok := Lookup(llama.ProviderID, "qwen")
	if !ok {
		t.Fatal("missing qwen")
	}
	assertGradedLlamaThinking(t, got)
	if join := joinThinkingLevels(got.ThinkingLevelsFor()); join != "off,low,medium,xhigh" {
		t.Fatalf("levels = %s", join)
	}
}

func TestApplyLlamaCatalogReadsSleepingTemplate(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen", "status": map[string]any{"value": "sleeping"}},
				},
			})
		case "/props":
			if r.URL.Query().Get("model") == "qwen" {
				_ = json.NewEncoder(w).Encode(qwenEffortProps())
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": false})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyLlamaCatalog(c, nil); err != nil {
		t.Fatal(err)
	}
	got, ok := Lookup(llama.ProviderID, "qwen")
	if !ok {
		t.Fatal("missing sleeping qwen")
	}
	assertGradedLlamaThinking(t, got)
}

func TestApplyLlamaCatalogKeepsUnloadedThinking(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	loaded := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			status := "unloaded"
			if loaded {
				status = "loaded"
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen", "status": map[string]any{"value": status}, "source": "preset"},
					{"id": "never-loaded", "status": map[string]any{"value": "unloaded"}, "source": "preset"},
				},
			})
		case "/props":
			if loaded && r.URL.Query().Get("model") == "qwen" {
				_ = json.NewEncoder(w).Encode(qwenEffortProps())
				return
			}
			if r.URL.Query().Get("model") != "" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": true})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	store := &MemoryStore{}
	if err := ApplyLlamaCatalog(c, store); err != nil {
		t.Fatal(err)
	}
	loaded = false
	ClearOverlays()
	if err := ApplyLlamaCatalog(c, store); err != nil {
		t.Fatal(err)
	}
	got, ok := Lookup(llama.ProviderID, "qwen")
	if !ok {
		t.Fatal("unloaded qwen missing")
	}
	assertGradedLlamaThinking(t, got)
	never, ok := Lookup(llama.ProviderID, "never-loaded")
	if !ok || never.Reasoning == nil || *never.Reasoning {
		t.Fatalf("never-loaded = %+v ok=%v", never, ok)
	}
}

func TestApplyLlamaCatalogEnableThinkingFallback(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "hybrid", "status": map[string]any{"value": "loaded"}},
					{"id": "plain", "status": map[string]any{"value": "loaded"}},
				},
			})
		case "/props":
			switch r.URL.Query().Get("model") {
			case "hybrid":
				_ = json.NewEncoder(w).Encode(map[string]any{
					"chat_template": "{% if enable_thinking %}think{% endif %}",
					"chat_template_caps": map[string]any{
						"reasoning_effort_levels": []string{"none"},
					},
				})
			case "plain":
				_ = json.NewEncoder(w).Encode(map[string]any{})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": false})
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := llama.NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := ApplyLlamaCatalog(c, nil); err != nil {
		t.Fatal(err)
	}
	hybrid, ok := Lookup(llama.ProviderID, "hybrid")
	if !ok || hybrid.Reasoning == nil || !*hybrid.Reasoning {
		t.Fatalf("hybrid = %+v ok=%v", hybrid, ok)
	}
	if hybrid.Compat == nil || hybrid.Compat.ThinkingFormat != "qwen-chat-template" {
		t.Fatalf("hybrid compat = %+v", hybrid.Compat)
	}
	if joinThinkingLevels(hybrid.ThinkingLevelsFor()) != "off,medium" {
		t.Fatalf("hybrid levels = %v", hybrid.ThinkingLevelsFor())
	}
	plain, ok := Lookup(llama.ProviderID, "plain")
	if !ok || plain.Reasoning == nil || *plain.Reasoning {
		t.Fatalf("plain = %+v ok=%v", plain, ok)
	}
	if joinThinkingLevels(plain.ThinkingLevelsFor()) != "off" {
		t.Fatalf("plain levels = %v", plain.ThinkingLevelsFor())
	}
}

func qwenEffortProps() map[string]any {
	return map[string]any{
		"chat_template": "{% if enable_thinking %}{{ reasoning_effort }}{% endif %}",
		"chat_template_caps": map[string]any{
			"supports_reasoning_effort": true,
			"reasoning_effort_levels":   []string{"low", "medium", "xhigh"},
		},
	}
}

func assertGradedLlamaThinking(t *testing.T, m Model) {
	t.Helper()
	if m.Reasoning == nil || !*m.Reasoning {
		t.Fatalf("reasoning = %v", m.Reasoning)
	}
	if m.Compat == nil || m.Compat.ThinkingFormat != "chat-template" {
		t.Fatalf("compat = %+v", m.Compat)
	}
	kwargs, _ := m.Compat.ChatTemplateKwargs.(map[string]any)
	enabled, _ := kwargs["enable_thinking"].(map[string]any)
	effort, _ := kwargs["reasoning_effort"].(map[string]any)
	if enabled["$var"] != "thinking.enabled" || effort["$var"] != "thinking.effort" {
		t.Fatalf("kwargs = %#v", m.Compat.ChatTemplateKwargs)
	}
	if m.ThinkingLevelMap["low"] == nil || *m.ThinkingLevelMap["low"] != "low" {
		t.Fatalf("low = %v", m.ThinkingLevelMap["low"])
	}
	if m.ThinkingLevelMap["high"] != nil {
		t.Fatalf("high should be unsupported: %v", m.ThinkingLevelMap["high"])
	}
	if _, ok := m.ThinkingLevelMap["off"]; ok {
		t.Fatalf("off should stay unmapped: %v", m.ThinkingLevelMap["off"])
	}
}

func joinThinkingLevels(levels []string) string {
	out := ""
	for i, level := range levels {
		if i > 0 {
			out += ","
		}
		out += level
	}
	return out
}
