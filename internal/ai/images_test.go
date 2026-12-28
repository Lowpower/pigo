package ai

import (
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

const testPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

func TestParseOpenRouterImages(t *testing.T) {
	raw := []byte(`{"choices":[{"message":{"images":[{"image_url":{"url":"data:image/png;base64,AAA"}}]}}]}`)
	got, err := parseOpenRouterImages(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Images) != 1 || got.Images[0].MimeType != "image/png" || got.Images[0].Data != "AAA" {
		t.Fatalf("%+v", got)
	}
	if got.Usage != nil {
		t.Fatalf("usage = %+v", got.Usage)
	}
}

func TestGenerateImagesUsesConfigAndPricesUsage(t *testing.T) {
	var gotAuth, gotExtra, gotModel string
	var modalities []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("authorization")
		gotExtra = r.Header.Get("x-extra")
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		gotModel, _ = req["model"].(string)
		raw, _ := req["modalities"].([]any)
		for _, v := range raw {
			s, _ := v.(string)
			modalities = append(modalities, s)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":"data:image/png;base64,` + testPNG + `"}]}}],` +
			`"usage":{"prompt_tokens":1000000,"completion_tokens":100000}}`))
	}))
	defer srv.Close()

	model := models.Model{Provider: "openrouter", ID: "vendor/pic", Type: "image", BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1, Output: 10}}
	got, err := GenerateImages(context.Background(), model, " a cat ", ClientConfig{APIKey: "or-key", Headers: map[string]string{"x-extra": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer or-key" || gotExtra != "1" || gotModel != "vendor/pic" {
		t.Fatalf("auth=%q extra=%q model=%q", gotAuth, gotExtra, gotModel)
	}
	if strings.Join(modalities, ",") != "image" {
		t.Fatalf("modalities=%v", modalities)
	}
	if len(got.Images) != 1 || got.Images[0].Data != testPNG {
		t.Fatalf("%+v", got.Images)
	}
	if got.Usage == nil || math.Abs(got.Usage.Cost.Total-2) > 1e-9 {
		t.Fatalf("usage = %+v", got.Usage)
	}
}

func TestGenerateImagesPrefersReportedCost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":"data:image/png;base64,QQQ"}]}}],` +
			`"usage":{"prompt_tokens":10,"completion_tokens":20,"cost":0.039}}`))
	}))
	defer srv.Close()
	model := models.Model{ID: "m", BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 100, Output: 100}}
	got, err := GenerateImages(context.Background(), model, "x", ClientConfig{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Usage == nil || got.Usage.Cost.Total != 0.039 || got.Usage.TotalTokens != 30 {
		t.Fatalf("usage = %+v", got.Usage)
	}
}

func TestGenerateImagesKeepsUsageWhenNoImage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{}}],"usage":{"prompt_tokens":5,"completion_tokens":1,"cost":0.01}}`))
	}))
	defer srv.Close()
	got, err := GenerateImages(context.Background(), models.Model{ID: "m", BaseURL: srv.URL + "/v1"}, "x", ClientConfig{APIKey: "k"})
	if err == nil {
		t.Fatal("expected no-image error")
	}
	if got.Usage == nil || got.Usage.Cost.Total != 0.01 {
		t.Fatalf("usage = %+v", got.Usage)
	}
}

func TestGenerateImagesCallerAuthorizationHeaderWins(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("authorization")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":"data:image/png;base64,QQQ"}]}}]}`))
	}))
	defer srv.Close()
	cfg := ClientConfig{APIKey: "ignored", Headers: map[string]string{"Authorization": "Token abc"}}
	if _, err := GenerateImages(context.Background(), models.Model{ID: "m", BaseURL: srv.URL + "/v1"}, "x", cfg); err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Token abc" {
		t.Fatalf("auth=%q", gotAuth)
	}
}

func TestGenerateImagesRejectsEmptyPromptAndHTTPError(t *testing.T) {
	if _, err := GenerateImages(context.Background(), models.Model{ID: "m"}, "  ", ClientConfig{}); err == nil {
		t.Fatal("expected prompt error")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "nope", http.StatusPaymentRequired)
	}))
	defer srv.Close()
	_, err := GenerateImages(context.Background(), models.Model{ID: "m", BaseURL: srv.URL + "/v1"}, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "402") {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateImagesRoutesByAPIAndSendsOptions(t *testing.T) {
	var paths []string
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		body, _ := io.ReadAll(r.Body)
		var req map[string]any
		_ = json.Unmarshal(body, &req)
		bodies = append(bodies, req)
		if strings.HasSuffix(r.URL.Path, "/images") {
			_, _ = w.Write([]byte(`{"data":[{"b64_json":"` + testPNG + `","media_type":"image/png"}],"usage":{"prompt_tokens":2,"completion_tokens":3,"cost":0.04}}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"stop","message":{"images":[{"image_url":"data:image/png;base64,` + testPNG + `"}]}}]}`))
	}))
	defer srv.Close()

	ref := ImageContent{Type: "image", MimeType: "image/jpeg", Data: "/9j/4AAQ"}
	chat := models.Model{ID: "google/gemini-2.5-flash-image", API: "openrouter-chat-images", BaseURL: srv.URL + "/v1", Output: []string{"image", "text"}}
	got, err := GenerateImagesRequest(context.Background(), chat, ImagesRequest{
		Prompt: "a cat", References: []ImageContent{ref}, AspectRatio: "16:9", Size: "2K",
	}, ClientConfig{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Images) != 1 || got.Images[0].Data != testPNG {
		t.Fatalf("chat images = %+v", got.Images)
	}
	if len(paths) != 1 || paths[0] != "/v1/chat/completions" {
		t.Fatalf("chat path = %v", paths)
	}
	cfg, _ := bodies[0]["image_config"].(map[string]any)
	if cfg["aspect_ratio"] != "16:9" || cfg["image_size"] != "2K" {
		t.Fatalf("image_config = %#v", bodies[0]["image_config"])
	}
	mods, _ := bodies[0]["modalities"].([]any)
	if len(mods) != 2 || mods[0] != "image" || mods[1] != "text" {
		t.Fatalf("modalities = %#v", bodies[0]["modalities"])
	}
	msgs, _ := bodies[0]["messages"].([]any)
	msg, _ := msgs[0].(map[string]any)
	content, _ := msg["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("content = %#v", content)
	}

	images := models.Model{ID: "black-forest-labs/flux.2-pro", API: "openrouter-images", BaseURL: srv.URL + "/v1"}
	got, err = GenerateImagesRequest(context.Background(), images, ImagesRequest{
		Prompt: "a dog", References: []ImageContent{ref}, AspectRatio: "1:1", Size: "1K",
	}, ClientConfig{APIKey: "k"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Images) != 1 || got.Images[0].MimeType != "image/png" || got.Usage == nil || got.Usage.Cost.Total != 0.04 {
		t.Fatalf("images result = %+v", got)
	}
	if paths[1] != "/v1/images" {
		t.Fatalf("images path = %v", paths)
	}
	if bodies[1]["prompt"] != "a dog" || bodies[1]["response_format"] != "b64_json" || bodies[1]["aspect_ratio"] != "1:1" || bodies[1]["resolution"] != "1K" {
		t.Fatalf("images body = %#v", bodies[1])
	}
	refs, _ := bodies[1]["input_references"].([]any)
	if len(refs) != 1 {
		t.Fatalf("input_references = %#v", bodies[1]["input_references"])
	}
}

func TestGenerateImagesEndpointErrorsAndNoRetry(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		http.Error(w, `{"error":{"message":"Upstream error"}}`, http.StatusInternalServerError)
	}))
	defer srv.Close()
	model := models.Model{ID: "flux", API: "openrouter-images", BaseURL: srv.URL + "/v1"}
	_, err := GenerateImages(context.Background(), model, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v", err)
	}
	if hits != 1 {
		t.Fatalf("hits = %d", hits)
	}

	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer empty.Close()
	_, err = GenerateImages(context.Background(), models.Model{ID: "flux", API: "openrouter-images", BaseURL: empty.URL + "/v1"}, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "no image") {
		t.Fatalf("empty = %v", err)
	}

	missing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"b64_json":"QQQ"}]}`))
	}))
	defer missing.Close()
	_, err = GenerateImages(context.Background(), models.Model{ID: "flux", API: "openrouter-images", BaseURL: missing.URL + "/v1"}, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "media type") {
		t.Fatalf("media = %v", err)
	}
}

func TestGenerateImagesChatFinishReasonAndNoChoices(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"error","native_finish_reason":"IMAGE_SAFETY","message":{}}],"usage":{"prompt_tokens":1,"completion_tokens":2,"cost":0}}`))
	}))
	defer srv.Close()
	got, err := GenerateImages(context.Background(), models.Model{ID: "m", BaseURL: srv.URL + "/v1"}, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "finish_reason: error") || !strings.Contains(err.Error(), "IMAGE_SAFETY") {
		t.Fatalf("err = %v", err)
	}
	if got.Usage == nil || got.Usage.Cost.Total != 0 {
		t.Fatalf("usage = %+v", got.Usage)
	}

	none := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"error":{"message":"nope"}}`))
	}))
	defer none.Close()
	_, err = GenerateImages(context.Background(), models.Model{ID: "m", BaseURL: none.URL + "/v1"}, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("no choices = %v", err)
	}
}

func TestGenerateImagesAppliesModelsJSONHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":"data:image/png;base64,QQQ"}]}}]}`))
	}))
	defer srv.Close()

	path := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(path, []byte(`{"providers":{"imgprov":{"headers":{"X-Gateway":"gw","X-Shared":"provider"}}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = models.LoadUserJSON(filepath.Join(t.TempDir(), "missing.json")) })

	model := models.Model{
		Provider: "imgprov", ID: "m", BaseURL: srv.URL + "/v1",
		Headers: map[string]string{"x-shared": "model"},
	}
	cfg := ClientConfig{APIKey: "k", Headers: map[string]string{"X-Shared": "auth", "X-Auth": "a"}}
	if _, err := GenerateImages(context.Background(), model, "x", cfg); err != nil {
		t.Fatal(err)
	}
	if got.Get("X-Gateway") != "gw" || got.Get("X-Auth") != "a" {
		t.Fatalf("headers = %v", got)
	}
	if got.Get("X-Shared") != "model" {
		t.Fatalf("X-Shared = %q, want the model header to win", got.Get("X-Shared"))
	}
	if got.Get("Authorization") != "Bearer k" {
		t.Fatalf("authorization = %q", got.Get("Authorization"))
	}
}

func TestGeneratePigoImagesPostsSessionAndPassesUsage(t *testing.T) {
	var got map[string]any
	var path, authz string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		authz = r.Header.Get("authorization")
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		_, _ = w.Write([]byte(`{"output":[{"type":"text","text":"ok"},{"type":"image","data":"` + testPNG + `","mimeType":"image/png"}],` +
			`"usage":{"input":12,"output":1290,"cacheRead":0,"cacheWrite":0,"reasoning":3,"totalTokens":1302,` +
			`"cost":{"input":0.000004,"output":0.003225,"cacheRead":0,"cacheWrite":0,"total":0.003229}}}`))
	}))
	defer srv.Close()

	model := models.Model{
		Provider: "radius", ID: "nano", Type: "image", API: "pigo-image",
		BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1.5, Output: 7.5},
	}
	gotRes, err := GenerateImages(context.Background(), model, " a fox ", ClientConfig{APIKey: "rk", SessionID: "sess-9"})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/v1/image" || authz != "Bearer rk" {
		t.Fatalf("path=%s auth=%s", path, authz)
	}
	if got["model"] != "nano" {
		t.Fatalf("body = %#v", got)
	}
	opts, _ := got["options"].(map[string]any)
	if opts["sessionId"] != "sess-9" {
		t.Fatalf("options = %#v", got["options"])
	}
	ctxBody, _ := got["context"].(map[string]any)
	input, _ := ctxBody["input"].([]any)
	if len(input) != 1 {
		t.Fatalf("input = %#v", ctxBody["input"])
	}
	if len(gotRes.Images) != 1 || gotRes.Images[0].Data != testPNG {
		t.Fatalf("%+v", gotRes.Images)
	}
	if gotRes.Usage == nil || gotRes.Usage.Input != 12 || gotRes.Usage.Reasoning != 3 || gotRes.Usage.Cost.Total != 0.003229 {
		t.Fatalf("usage = %+v", gotRes.Usage)
	}
}

func TestGeneratePigoImagesKeepsUsageWhenNoImageAndReadsErrorMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"output":[{"type":"text","text":"nope"}],"usage":{"input":5,"output":1,"totalTokens":6}}`))
	}))
	defer srv.Close()
	model := models.Model{Provider: "radius", ID: "nano", Type: "image", API: "pigo-image", BaseURL: srv.URL + "/v1"}
	got, err := GenerateImages(context.Background(), model, "x", ClientConfig{APIKey: "k"})
	if err == nil {
		t.Fatal("expected no-image error")
	}
	if got.Usage == nil || got.Usage.Input != 5 {
		t.Fatalf("usage = %+v", got.Usage)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = w.Write([]byte(`{"error":{"message":"no credit"}}`))
	}))
	defer bad.Close()
	model.BaseURL = bad.URL + "/v1"
	_, err = GenerateImages(context.Background(), model, "x", ClientConfig{APIKey: "k"})
	if err == nil || !strings.Contains(err.Error(), "no credit") {
		t.Fatalf("err = %v", err)
	}
}
