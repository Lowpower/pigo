package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"
)

func TestCleanupSessionResourcesIsolatesCodexSessions(t *testing.T) {
	srv, upgrades := startCodexWSFixture(t)
	client := codexWSTestClient(srv)

	runCodexWSTurn(t, client, "sess-a")
	runCodexWSTurn(t, client, "sess-b")
	if upgrades.Load() != 2 {
		t.Fatalf("upgrades after first turns = %d", upgrades.Load())
	}
	if !codexWSSessionCached("sess-a") || !codexWSSessionCached("sess-b") {
		t.Fatal("expected both sessions to stay cached")
	}

	if err := CleanupSessionResources("sess-a"); err != nil {
		t.Fatal(err)
	}
	if err := CleanupSessionResources("sess-a"); err != nil {
		t.Fatal(err)
	}
	if codexWSSessionCached("sess-a") {
		t.Fatal("session A cache survived cleanup")
	}
	if !codexWSSessionCached("sess-b") {
		t.Fatal("session B cache was released with A")
	}

	runCodexWSTurn(t, client, "sess-a")
	runCodexWSTurn(t, client, "sess-b")
	if upgrades.Load() != 3 {
		t.Fatalf("upgrades after cleanup = %d, want 3", upgrades.Load())
	}
}

func TestCleanupSessionResourcesDropsCodexContinuation(t *testing.T) {
	var mu sync.Mutex
	var prevIDs []string
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var payload map[string]any
			_ = json.Unmarshal(data, &payload)
			prev, _ := payload["previous_response_id"].(string)
			mu.Lock()
			prevIDs = append(prevIDs, prev)
			mu.Unlock()
			writeCodexWSHello(t, conn)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(resetCodexWebSocketCache)

	client := codexWSTestClient(srv)
	first := []Message{{Role: RoleUser, Content: "hi"}}
	second := []Message{
		{Role: RoleUser, Content: "hi"},
		{Role: RoleAssistant, Assistant: &AssistantMessage{Role: RoleAssistant, Content: []*Content{{Type: KindText, Text: "Hello, world"}}}},
		{Role: RoleUser, Content: "again"},
	}
	runCodexWSMessages(t, client, "sess-cont", first)
	runCodexWSMessages(t, client, "sess-cont", second)
	if err := CleanupSessionResources("sess-cont"); err != nil {
		t.Fatal(err)
	}
	runCodexWSMessages(t, client, "sess-cont", second)

	mu.Lock()
	defer mu.Unlock()
	if len(prevIDs) != 3 {
		t.Fatalf("requests = %#v", prevIDs)
	}
	if prevIDs[0] != "" || prevIDs[1] != "resp_1" || prevIDs[2] != "" {
		t.Fatalf("previous_response_id = %#v", prevIDs)
	}
}

func TestCleanupSessionResourcesConcurrentCodexSessions(t *testing.T) {
	srv, upgrades := startCodexWSFixture(t)
	client := codexWSTestClient(srv)
	runCodexWSTurn(t, client, "sess-a")
	runCodexWSTurn(t, client, "sess-b")

	var wg sync.WaitGroup
	for _, id := range []string{"sess-a", "sess-b"} {
		wg.Add(1)
		go func(sessionID string) {
			defer wg.Done()
			if err := CleanupSessionResources(sessionID); err != nil {
				t.Errorf("cleanup %s: %v", sessionID, err)
			}
		}(id)
	}
	wg.Wait()

	if codexWSSessionCached("sess-a") || codexWSSessionCached("sess-b") {
		t.Fatal("concurrent cleanup left a cached session")
	}
	runCodexWSTurn(t, client, "sess-a")
	runCodexWSTurn(t, client, "sess-b")
	if upgrades.Load() != 4 {
		t.Fatalf("upgrades = %d, want 4", upgrades.Load())
	}
}

func TestCleanupSessionResourcesLeavesStickySSE(t *testing.T) {
	t.Cleanup(resetCodexWebSocketCache)
	markCodexSessionStickySSE("sess-sticky")
	if err := CleanupSessionResources("sess-sticky"); err != nil {
		t.Fatal(err)
	}
	if !codexSessionStickySSE("sess-sticky") {
		t.Fatal("session cleanup cleared sticky SSE")
	}
}

func startCodexWSFixture(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var upgrades atomic.Int32
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrades.Add(1)
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer func() { _ = conn.Close() }()
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
			writeCodexWSHello(t, conn)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(resetCodexWebSocketCache)
	return srv, &upgrades
}

func codexWSTestClient(srv *httptest.Server) *OpenAICodexClient {
	return &OpenAICodexClient{
		BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client(), Transport: "websocket",
		Headers: map[string]string{"originator": "pigo", "chatgpt-account-id": "acct-1"},
	}
}

func runCodexWSTurn(t *testing.T, client *OpenAICodexClient, sessionID string) {
	t.Helper()
	runCodexWSMessages(t, client, sessionID, []Message{{Role: RoleUser, Content: "hi"}})
}

func runCodexWSMessages(t *testing.T, client *OpenAICodexClient, sessionID string, msgs []Message) {
	t.Helper()
	stream, err := client.StreamFn()(context.Background(), Context{Messages: msgs}, Options{
		Model: "gpt-5.3-codex-spark", SessionID: sessionID,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, final := stream.Collect()
	if final == nil || final.Text() != "Hello, world" {
		t.Fatalf("text = %v", final)
	}
}

func writeCodexWSHello(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	for _, ev := range []string{
		`{"type":"response.output_text.delta","item_id":"msg_1","delta":"Hello","content_index":0,"output_index":0,"sequence_number":1,"logprobs":[]}`,
		`{"type":"response.output_text.delta","item_id":"msg_1","delta":", world","content_index":0,"output_index":0,"sequence_number":2,"logprobs":[]}`,
		`{"type":"response.completed","sequence_number":3,"response":{"id":"resp_1","status":"completed","usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}}`,
	} {
		if err := conn.WriteMessage(websocket.TextMessage, []byte(ev)); err != nil {
			return
		}
	}
}
