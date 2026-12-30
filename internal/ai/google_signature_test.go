package ai

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCanonicalThoughtSignatureAcceptsURLSafe(t *testing.T) {
	if got := canonicalThoughtSignature("AY89a18tFAnVDb0ig_7rIyoV"); got == "" || strings.ContainsAny(got, "-_") {
		t.Fatalf("url-safe = %q", got)
	}
	if got := canonicalThoughtSignature("+//+AAEC"); got != "+//+AAEC" {
		t.Fatalf("standard = %q", got)
	}
	if got := canonicalThoughtSignature("-__-AAEC"); got != "+//+AAEC" {
		t.Fatalf("url-safe plus = %q", got)
	}
}

func TestGoogleStreamAcceptsURLSafeThoughtSignature(t *testing.T) {
	const sig = "AY89a18tFAnVDb0ig_7rIyoV"
	var second []byte
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		body, _ := io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"read","args":{"path":"README.md"}},"thoughtSignature":"`+sig+`"}]},"finishReason":"STOP"}]}`+"\n\n")
			return
		}
		second = body
		_, _ = io.WriteString(w, "data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"done\"}]},\"finishReason\":\"STOP\"}]}\n\n")
	}))
	defer srv.Close()

	client := &GoogleClient{APIKey: "k", BaseURL: srv.URL, HTTPClient: srv.Client()}
	opts := Options{Provider: "google", Model: "gemini-3.5-flash"}
	stream, err := client.StreamFn()(context.Background(), Context{
		Messages: []Message{{Role: RoleUser, Content: "read"}},
		Tools:    []Tool{{Name: "read", Parameters: map[string]any{"type": "object"}}},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	_, first := stream.Collect()
	if first == nil || first.StopReason == StopError {
		t.Fatalf("first = %+v", first)
	}
	saved := ""
	toolID := ""
	for _, c := range first.Content {
		if c != nil && c.Type == KindToolCall {
			saved = c.ThinkingSignature
			toolID = c.ToolID
		}
	}
	want, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		t.Fatal(err)
	}
	if saved != string(want) {
		t.Fatalf("saved signature = %q, want decoded bytes", saved)
	}

	stream, err = client.StreamFn()(context.Background(), Context{
		Messages: []Message{
			{Role: RoleUser, Content: "read"},
			{Role: RoleAssistant, Assistant: first},
			{Role: RoleToolResult, ToolCallID: toolID, ToolName: "read", Content: "ok"},
		},
		Tools: []Tool{{Name: "read", Parameters: map[string]any{"type": "object"}}},
	}, opts)
	if err != nil {
		t.Fatal(err)
	}
	_, final := stream.Collect()
	if final == nil || final.StopReason == StopError {
		t.Fatalf("second = %+v", final)
	}
	replayed := base64.StdEncoding.EncodeToString(want)
	if !strings.Contains(string(second), replayed) {
		t.Fatalf("second request missing replayed signature %q: %s", replayed, second)
	}
}
