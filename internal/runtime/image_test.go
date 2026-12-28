package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/session"
)

const testPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// fakeImageEndpoint points the built-in OpenRouter image model at a test server
// and stores the OpenRouter credential in the agent dir, not in the environment.
func fakeImageEndpoint(t *testing.T, handler http.HandlerFunc) (agentDir string) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	t.Setenv("OPENROUTER_API_KEY", "")
	agentDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(agentDir, "auth.json"), []byte(`{"openrouter":{"type":"api_key","key":"stored-key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	models.SetUserOverlay("openrouter", []models.Model{{
		Type: "image", ID: models.DefaultImageModelID, BaseURL: srv.URL + "/v1",
		Cost: &models.Cost{Input: 1, Output: 10},
	}})
	t.Cleanup(func() { models.SetUserOverlay("openrouter", nil) })
	return agentDir
}

func pngHandler(gotAuth *string, gotModel *string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		*gotAuth = r.Header.Get("authorization")
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		*gotModel, _ = req["model"].(string)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,` + testPNG + `"}}]}}],` +
			`"usage":{"prompt_tokens":1000,"completion_tokens":500}}`))
	}
}

func TestHostGenerateImagesUsesOpenRouterCredentialAndRecordsCost(t *testing.T) {
	var gotAuth, gotModel string
	dir := fakeImageEndpoint(t, pngHandler(&gotAuth, &gotModel))
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}

	before := session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost
	got := e.HandleHostCall(nil, "model.generateImages", map[string]any{
		"provider": "openrouter", "id": models.DefaultImageModelID, "prompt": "a cube",
	})
	if got["stopReason"] != "stop" {
		t.Fatalf("result = %#v", got)
	}
	blocks, _ := got["images"].([]any)
	if len(blocks) != 1 {
		t.Fatalf("images = %#v", got["images"])
	}
	img, _ := blocks[0].(map[string]any)
	if img["type"] != "image" || img["mimeType"] != "image/png" || img["data"] != testPNG {
		t.Fatalf("image block = %#v", img)
	}
	if gotAuth != "Bearer stored-key" || gotModel != models.DefaultImageModelID {
		t.Fatalf("auth=%q model=%q", gotAuth, gotModel)
	}
	after := session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost
	if after <= before {
		t.Fatalf("cost %v -> %v", before, after)
	}
}

func TestHostGenerateImagesAcceptsMessagesAndDefaultModel(t *testing.T) {
	var gotAuth, gotModel string
	dir := fakeImageEndpoint(t, pngHandler(&gotAuth, &gotModel))
	e := &Engine{Opts: Options{AgentDir: dir}}
	got := e.HandleHostCall(nil, "model.generateImages", map[string]any{
		"context": map[string]any{"messages": []any{
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": "a cube"}}},
		}},
	})
	if got["stopReason"] != "stop" || gotModel != models.DefaultImageModelID {
		t.Fatalf("result = %#v model=%q", got, gotModel)
	}
}

func TestHostGenerateImagesPassesOptionsAndReferences(t *testing.T) {
	var got map[string]any
	dir := fakeImageEndpoint(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,` + testPNG + `"}}]}}]}`))
	})
	e := &Engine{Opts: Options{AgentDir: dir}}
	res := e.HandleHostCall(nil, "model.generateImages", map[string]any{
		"context": map[string]any{
			"prompt":      "edit this",
			"aspectRatio": "4:3",
			"size":        "1K",
			"images": []any{
				map[string]any{"type": "image", "data": "abc", "mimeType": "image/png"},
			},
		},
	})
	if res["stopReason"] != "stop" {
		t.Fatalf("result = %#v", res)
	}
	cfg, _ := got["image_config"].(map[string]any)
	if cfg["aspect_ratio"] != "4:3" || cfg["image_size"] != "1K" {
		t.Fatalf("image_config = %#v body=%#v", got["image_config"], got)
	}
	msgs, _ := got["messages"].([]any)
	msg, _ := msgs[0].(map[string]any)
	content, _ := msg["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content = %#v", content)
	}
}

func TestHostGenerateImagesErrors(t *testing.T) {
	var gotAuth, gotModel string
	dir := fakeImageEndpoint(t, pngHandler(&gotAuth, &gotModel))
	e := &Engine{Opts: Options{AgentDir: dir}}
	unknown := e.HandleHostCall(nil, "model.generateImages", map[string]any{"provider": "openrouter", "id": "nope", "prompt": "x"})
	if unknown["stopReason"] != "error" {
		t.Fatalf("unknown model = %#v", unknown)
	}
	empty := e.HandleHostCall(nil, "model.generateImages", map[string]any{"prompt": " "})
	if empty["stopReason"] != "error" {
		t.Fatalf("empty prompt = %#v", empty)
	}
	if err := os.Remove(filepath.Join(dir, "auth.json")); err != nil {
		t.Fatal(err)
	}
	noKey := e.HandleHostCall(nil, "model.generateImages", map[string]any{"prompt": "x"})
	if noKey["stopReason"] != "error" {
		t.Fatalf("no credential = %#v", noKey)
	}
}

func TestImageModelsListedByTypeOnly(t *testing.T) {
	var gotAuth, gotModel string
	dir := fakeImageEndpoint(t, pngHandler(&gotAuth, &gotModel))
	e := &Engine{Opts: Options{AgentDir: dir}}
	image := e.HandleHostCall(nil, "model.getAvailableOfType", map[string]any{"type": "image", "provider": "openrouter"})
	if !hostHasModel(image["models"], models.DefaultImageModelID) {
		t.Fatalf("image list = %#v", image["models"])
	}
	for _, call := range []string{"model.list", "model.getAll", "model.getAvailable"} {
		chat := e.HandleHostCall(nil, call, nil)
		if hostHasType(chat["models"], "image") {
			t.Fatalf("%s lists an image model: %#v", call, chat["models"])
		}
	}
}

func TestScriptEnvGenerateImages(t *testing.T) {
	var gotAuth, gotModel string
	dir := fakeImageEndpoint(t, pngHandler(&gotAuth, &gotModel))
	e := &Engine{Opts: Options{AgentDir: dir}}
	env := e.scriptEnv()
	if env.GenerateImages == nil {
		t.Fatal("codemode env has no generateImages")
	}
	got := env.GenerateImages(context.Background(), map[string]any{
		"model":   map[string]any{"provider": "openrouter", "id": models.DefaultImageModelID},
		"context": map[string]any{"prompt": "a cube"},
	})
	if got["stopReason"] != "stop" || gotAuth != "Bearer stored-key" {
		t.Fatalf("result = %#v auth=%q", got, gotAuth)
	}
}

func hostHasType(raw any, typ string) bool {
	switch list := raw.(type) {
	case []map[string]any:
		for _, m := range list {
			if m["type"] == typ {
				return true
			}
		}
	case []any:
		for _, item := range list {
			if m, _ := item.(map[string]any); m["type"] == typ {
				return true
			}
		}
	}
	return false
}

func TestExtensionRegistrationKeepsBuiltinImageModels(t *testing.T) {
	prev, ok := models.LookupProvider("openrouter")
	if !ok {
		t.Fatal("openrouter missing")
	}
	t.Cleanup(func() { models.RegisterProvider(prev) })

	bare := withBuiltinImageModels(parseProviderSpec("openrouter", map[string]any{"api": "openai-completions"}))
	models.RegisterProvider(bare)
	if _, ok := models.ModelOfType("image", "openrouter", models.DefaultImageModelID); !ok {
		t.Fatal("registration without models dropped the built-in image model")
	}

	listed := withBuiltinImageModels(parseProviderSpec("openrouter", map[string]any{
		"api":    "openai-completions",
		"models": []any{map[string]any{"id": "only-chat"}},
	}))
	models.RegisterProvider(listed)
	if _, ok := models.ModelOfType("image", "openrouter", models.DefaultImageModelID); ok {
		t.Fatal("a listed set must replace the provider's image models")
	}

	typed := withBuiltinImageModels(parseProviderSpec("openrouter", map[string]any{
		"api":    "openai-completions",
		"models": []any{map[string]any{"id": "ext-pic", "type": "image"}},
	}))
	models.RegisterProvider(typed)
	if _, ok := models.ModelOfType("image", "openrouter", "ext-pic"); !ok {
		t.Fatal("typed extension model missing")
	}
}

func TestHostGeneratePigoImagesSendsSessionID(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/image" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		_, _ = w.Write([]byte(`{"output":[{"type":"image","data":"` + testPNG + `","mimeType":"image/png"}],` +
			`"usage":{"input":3,"output":4,"totalTokens":7}}`))
	}))
	t.Cleanup(srv.Close)

	const provider = "radius-img-host"
	models.RegisterProvider(models.ProviderSpec{
		ID: provider, DefaultAPI: "pigo-messages",
		Models: []models.Model{{
			Provider: provider, ID: "nano", Type: "image", API: "pigo-image",
			BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1, Output: 2},
		}},
	})
	auth.RegisterProvider(auth.Provider{
		ID:     provider,
		APIKey: &auth.APIKeyHandler{Name: provider},
	})
	t.Cleanup(func() {
		models.UnregisterProvider(provider)
		auth.UnregisterProvider(provider)
		auth.ClearProcessAPIKey(provider)
	})
	auth.SetProcessAPIKey(provider, "secret")

	dir := t.TempDir()
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}
	res := e.HandleHostCall(nil, "model.generateImages", map[string]any{
		"provider": provider, "id": "nano", "prompt": "a cube",
	})
	if res["stopReason"] != "stop" {
		t.Fatalf("result = %#v", res)
	}
	opts, _ := got["options"].(map[string]any)
	if opts["sessionId"] != e.sessionID() || e.sessionID() == "" {
		t.Fatalf("sessionId = %#v want %q", got["options"], e.sessionID())
	}
}
