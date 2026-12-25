package llama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClientListLoadUnload(t *testing.T) {
	var loaded string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"id": "qwen", "status": map[string]any{"value": "unloaded"}, "source": "preset"},
					{"id": "loaded-model", "status": map[string]any{"value": "loaded"}},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/props":
			_ = json.NewEncoder(w).Encode(map[string]any{"models_autoload": true})
		case r.Method == http.MethodPost && r.URL.Path == "/models/load":
			var body struct {
				Model string `json:"model"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			loaded = body.Model
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/models/unload":
			loaded = ""
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	models, err := c.List(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "qwen" {
		t.Fatalf("models=%+v", models)
	}
	props, err := c.Props()
	if err != nil || !props.ModelsAutoload {
		t.Fatalf("props=%+v err=%v", props, err)
	}
	if err := c.Load("qwen"); err != nil {
		t.Fatal(err)
	}
	if loaded != "qwen" {
		t.Fatalf("loaded=%q", loaded)
	}
	if err := c.Unload("qwen"); err != nil {
		t.Fatal(err)
	}
	if loaded != "" {
		t.Fatalf("still loaded %q", loaded)
	}
	text := FormatCatalog(models, true)
	if !strings.Contains(text, "qwen") || !strings.Contains(text, "loaded-model") {
		t.Fatalf("catalog:\n%s", text)
	}
}

func TestClientLoadAndWaitAndDownload(t *testing.T) {
	status := "unloaded"
	var downloads int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/models":
			data := []map[string]any{
				{"id": "qwen", "status": map[string]any{"value": status}, "source": "preset"},
			}
			if downloads > 0 {
				data = append(data, map[string]any{
					"id": "owner/repo:Q4_K_M", "status": map[string]any{"value": "unloaded"},
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case r.Method == http.MethodPost && r.URL.Path == "/models/load":
			status = "loaded"
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/models/unload":
			status = "unloaded"
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		case r.Method == http.MethodPost && r.URL.Path == "/models":
			downloads++
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	c.PollInterval = time.Millisecond
	got, err := c.LoadAndWait(context.Background(), "qwen")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != "qwen" || got.Status.Value != "loaded" {
		t.Fatalf("loaded=%+v", got)
	}
	if err := c.UnloadAndWait(context.Background(), "qwen"); err != nil {
		t.Fatal(err)
	}
	list, err := c.DownloadAndWait(context.Background(), "owner/repo:Q4_K_M")
	if err != nil {
		t.Fatal(err)
	}
	if downloads != 1 {
		t.Fatalf("downloads=%d", downloads)
	}
	found := false
	for _, m := range list {
		if m.ID == "owner/repo:Q4_K_M" {
			found = true
		}
	}
	if !found {
		t.Fatalf("after download=%+v", list)
	}
}

func TestClientModelPropsReadsTemplateCaps(t *testing.T) {
	var gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/props" {
			http.NotFound(w, r)
			return
		}
		gotQuery = r.URL.RawQuery
		_ = json.NewEncoder(w).Encode(map[string]any{
			"chat_template": "{% if enable_thinking %}{{ reasoning_effort }}{% endif %}",
			"chat_template_caps": map[string]any{
				"reasoning_effort_levels": []string{"low", "medium", "xhigh"},
			},
		})
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	props, err := c.ModelProps("qwen")
	if err != nil {
		t.Fatal(err)
	}
	if gotQuery != "autoload=false&model=qwen" && gotQuery != "model=qwen&autoload=false" {
		t.Fatalf("query = %q", gotQuery)
	}
	if !strings.Contains(props.ChatTemplate, "enable_thinking") {
		t.Fatalf("template = %q", props.ChatTemplate)
	}
	if strings.Join(props.ReasoningEffortLevels, ",") != "low,medium,xhigh" {
		t.Fatalf("levels = %#v", props.ReasoningEffortLevels)
	}
}
