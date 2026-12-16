package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

func TestStreamForSendsModelsJSONHeaders(t *testing.T) {
	t.Setenv("PIGO_HDR_TOKEN", "from-env")
	dir := t.TempDir()
	counter := filepath.Join(dir, "n")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `!n=$(cat ` + "'" + counter + "'" + `); n=$((n+1)); printf %s "$n" > ` + "'" + counter + "'" + `; printf %s "$n"`
	raw, err := json.Marshal(map[string]any{
		"providers": map[string]any{
			"hdr-chat": map[string]any{
				"baseUrl": "https://example.invalid/v1",
				"api":     "openai-completions",
				"headers": map[string]string{
					"X-Provider": "$PIGO_HDR_TOKEN",
					"X-Keep":     "provider",
					"X-Shared":   "provider",
					"X-Cmd":      cmd,
				},
				"models": []any{map[string]any{
					"id":      "m",
					"headers": map[string]string{"X-Model": "model", "X-Keep": ""},
				}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		models.ClearOverlays()
		models.UnregisterProvider("hdr-chat")
	})

	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n"))
	}))
	t.Cleanup(srv.Close)

	send := func(extra map[string]string) {
		t.Helper()
		stream, err := StreamFor("hdr-chat", ClientConfig{
			APIKey: "k", BaseURL: srv.URL, HTTPClient: srv.Client(),
			Headers: map[string]string{"X-Auth": "a", "X-Shared": "auth"},
		})(context.Background(), Context{
			Messages: []Message{{Role: RoleUser, Content: "hi"}},
		}, Options{Model: "m", ExtraHeaders: extra})
		if err != nil {
			t.Fatal(err)
		}
		if _, final := stream.Collect(); final == nil || final.Text() != "ok" {
			t.Fatalf("final = %+v", final)
		}
	}
	send(nil)
	if got.Get("X-Provider") != "from-env" || got.Get("X-Model") != "model" || got.Get("X-Keep") != "provider" {
		t.Fatalf("headers = %v", got)
	}
	if got.Get("X-Shared") != "provider" || got.Get("X-Auth") != "a" || got.Get("X-Cmd") != "1" {
		t.Fatalf("layering = %v", got)
	}
	send(nil)
	if got.Get("X-Cmd") != "2" {
		t.Fatalf("command cached, X-Cmd = %q", got.Get("X-Cmd"))
	}
	send(map[string]string{"X-Model": "from-request", "X-Keep": ""})
	if got.Get("X-Model") != "from-request" || got.Get("X-Keep") != "" {
		t.Fatalf("extra headers = model %q keep %q", got.Get("X-Model"), got.Get("X-Keep"))
	}
}

func TestStreamForModelsJSONHeaderFailure(t *testing.T) {
	dir := t.TempDir()
	body := `{
	  "providers": {
	    "hdr-fail": {
	      "api": "openai-completions",
	      "headers": {"X-Bad": "$PIGO_HDR_MISSING"},
	      "models": [{"id": "m"}]
	    }
	  }
	}`
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		models.ClearOverlays()
		models.UnregisterProvider("hdr-fail")
	})
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		called = true
	}))
	t.Cleanup(srv.Close)
	_, err := StreamFor("hdr-fail", ClientConfig{
		APIKey: "k", BaseURL: srv.URL, HTTPClient: srv.Client(),
	})(context.Background(), Context{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, Options{Model: "m"})
	if err == nil || !strings.Contains(err.Error(), "PIGO_HDR_MISSING") {
		t.Fatalf("err = %v", err)
	}
	if called {
		t.Fatal("request was sent")
	}
}

func TestCodexModelsJSONHeaderCommandRunsOnce(t *testing.T) {
	orig, ok := models.LookupProvider("openai-codex")
	if !ok {
		t.Fatal("missing openai-codex")
	}
	dir := t.TempDir()
	counter := filepath.Join(dir, "n")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `!n=$(cat ` + "'" + counter + "'" + `); n=$((n+1)); printf %s "$n" > ` + "'" + counter + "'" + `; printf %s "$n"`
	raw, err := json.Marshal(map[string]any{
		"providers": map[string]any{
			"openai-codex": map[string]any{
				"headers": map[string]string{"X-Cmd": cmd},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		models.ClearOverlays()
		models.RegisterProvider(orig)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Cmd") != "1" {
			t.Errorf("X-Cmd = %q", r.Header.Get("X-Cmd"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(responsesFixture))
	}))
	t.Cleanup(srv.Close)
	stream, err := StreamFor("openai-codex", ClientConfig{
		APIKey: "k", BaseURL: srv.URL, HTTPClient: srv.Client(), Transport: "sse",
	})(context.Background(), Context{
		Messages: []Message{{Role: RoleUser, Content: "hi"}},
	}, Options{Model: "gpt-6.1-sol"})
	if err != nil {
		t.Fatal(err)
	}
	if _, final := stream.Collect(); final == nil || final.Text() != "Hello, world" {
		t.Fatalf("%+v", final)
	}
	counted, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if string(counted) != "1" {
		t.Fatalf("command count = %q", counted)
	}
}

func TestClassifySendsModelsJSONHeaders(t *testing.T) {
	path := filepath.Join(t.TempDir(), "models.json")
	body := `{"providers":{"openai":{"headers":{"X-From-Provider":"$PIGO_CLASS_HDR","X-Keep":"provider"}}}}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(models.ClearOverlays)
	t.Setenv("PIGO_CLASS_HDR", "prov")
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": []any{map[string]any{"type": "predicate", "name": "ok", "probability": 0.9}},
		})
	}))
	t.Cleanup(srv.Close)
	model := models.Model{
		Provider: "openai", ID: "gpt-6-luna", Type: "classifier", API: "openai-decisions",
		BaseURL: srv.URL + "/v1",
		Headers: map[string]string{"X-From-Model": "model", "X-Keep": ""},
	}
	res := Classify(context.Background(), model, ClassifyContext{
		Questions: map[string]any{"ok": map[string]any{"type": "bool", "instructions": "yes?"}},
	}, ClientConfig{APIKey: "secret", Headers: map[string]string{"X-From-Auth": "auth", "X-Keep": "auth"}})
	if res.StopReason != "stop" {
		t.Fatalf("stop = %q err=%s", res.StopReason, res.ErrorMessage)
	}
	if got.Get("X-From-Provider") != "prov" || got.Get("X-From-Model") != "model" || got.Get("X-From-Auth") != "auth" || got.Get("X-Keep") != "provider" {
		t.Fatalf("headers = %v", got)
	}
}

func TestGenerateImagesResolvesModelsJSONHeaders(t *testing.T) {
	t.Setenv("PIGO_IMG_HDR", "img")
	path := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(path, []byte(`{"providers":{"imgprov":{"headers":{"X-Gateway":"$PIGO_IMG_HDR"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { models.ClearOverlays() })
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Gateway")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":"data:image/png;base64,QQQ"}]}}]}`))
	}))
	t.Cleanup(srv.Close)
	model := models.Model{Provider: "imgprov", ID: "m", BaseURL: srv.URL + "/v1"}
	if _, err := GenerateImages(context.Background(), model, "x", ClientConfig{APIKey: "k"}); err != nil {
		t.Fatal(err)
	}
	if got != "img" {
		t.Fatalf("X-Gateway = %q", got)
	}
}

func TestStreamForExtensionHeadersWinOverModelsJSON(t *testing.T) {
	dir := t.TempDir()
	counter := filepath.Join(dir, "n")
	if err := os.WriteFile(counter, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `!n=$(cat ` + "'" + counter + "'" + `); n=$((n+1)); printf %s "$n" > ` + "'" + counter + "'" + `; printf %s "$n"`
	raw, err := json.Marshal(map[string]any{
		"providers": map[string]any{
			"hdr-ext": map[string]any{
				"baseUrl": "https://example.invalid/v1",
				"api":     "openai-completions",
				"headers": map[string]string{
					"X-Provider": "from-json",
					"X-Ext":      "from-json",
					"X-Keep":     "json",
				},
				"models": []any{map[string]any{
					"id": "m",
					"headers": map[string]string{
						"X-Model":    "from-json",
						"X-ExtModel": "from-json",
					},
				}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	models.SetExtensionHeaders("hdr-ext", map[string]string{
		"X-Ext": "from-ext",
	}, map[string]map[string]string{
		models.ExtensionHeaderKey("chat", "m"): {
			"X-Model": "from-ext",
			"X-Cmd":   cmd,
		},
	})
	t.Cleanup(func() {
		models.ClearOverlays()
		models.UnregisterProvider("hdr-ext")
	})

	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n"))
	}))
	t.Cleanup(srv.Close)
	send := func() {
		t.Helper()
		stream, err := StreamFor("hdr-ext", ClientConfig{
			APIKey: "k", BaseURL: srv.URL, HTTPClient: srv.Client(),
			Headers: map[string]string{"X-Auth": "a"},
		})(context.Background(), Context{
			Messages: []Message{{Role: RoleUser, Content: "hi"}},
		}, Options{Model: "m"})
		if err != nil {
			t.Fatal(err)
		}
		if _, final := stream.Collect(); final == nil || final.Text() != "ok" {
			t.Fatalf("final = %+v", final)
		}
	}
	send()
	if got.Get("X-Provider") != "from-json" || got.Get("X-Ext") != "from-ext" || got.Get("X-Keep") != "json" {
		t.Fatalf("provider layer = %v", got)
	}
	if got.Get("X-Model") != "from-ext" || got.Get("X-ExtModel") != "from-json" || got.Get("X-Cmd") != "1" || got.Get("X-Auth") != "a" {
		t.Fatalf("model layer = %v", got)
	}
	send()
	if got.Get("X-Cmd") != "2" {
		t.Fatalf("command cached, X-Cmd = %q", got.Get("X-Cmd"))
	}
	counted, err := os.ReadFile(counter)
	if err != nil {
		t.Fatal(err)
	}
	if string(counted) != "2" {
		t.Fatalf("command count = %q", counted)
	}
}
