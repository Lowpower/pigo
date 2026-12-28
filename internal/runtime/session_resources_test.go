package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gorilla/websocket"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/session"
)

func TestNewSessionReleasesCodexSessionResources(t *testing.T) {
	srv, upgrades := startRuntimeCodexWS(t)
	client := runtimeCodexClient(srv)

	dir := t.TempDir()
	cwd := t.TempDir()
	sessA := session.New(cwd, dir)
	sessB := session.New(cwd, dir)
	engineA := &Engine{Opts: Options{Cwd: cwd, AgentDir: dir, Session: sessA}}
	engineB := &Engine{Opts: Options{Cwd: cwd, AgentDir: dir, Session: sessB}}
	t.Cleanup(engineA.Close)
	t.Cleanup(engineB.Close)

	runRuntimeCodexTurn(t, client, sessA.ID())
	runRuntimeCodexTurn(t, client, sessB.ID())
	if upgrades.Load() != 2 {
		t.Fatalf("upgrades = %d", upgrades.Load())
	}

	if !engineA.NewSession("") {
		t.Fatal("new session cancelled")
	}
	runRuntimeCodexTurn(t, client, sessA.ID())
	runRuntimeCodexTurn(t, client, sessB.ID())
	if upgrades.Load() != 3 {
		t.Fatalf("upgrades after new session = %d, want 3", upgrades.Load())
	}
}

func TestSwitchSessionReleasesCodexSessionResources(t *testing.T) {
	srv, upgrades := startRuntimeCodexWS(t)
	client := runtimeCodexClient(srv)

	dir := t.TempDir()
	cwd := t.TempDir()
	home, err := New(context.Background(), Options{
		Cwd:          cwd,
		AgentDir:     dir,
		Session:      session.New(cwd, dir),
		NoExtensions: true,
		NoMCP:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(home.Close)

	other := session.New(cwd, dir)
	if _, err := other.AppendMessage("user", map[string]any{"role": "user", "content": "other"}); err != nil {
		t.Fatal(err)
	}
	oldID := home.sessionID()
	runRuntimeCodexTurn(t, client, oldID)
	if _, err := home.SwitchSession(other.File()); err != nil {
		t.Fatal(err)
	}
	runRuntimeCodexTurn(t, client, oldID)
	if upgrades.Load() != 2 {
		t.Fatalf("upgrades = %d, want 2", upgrades.Load())
	}
}

func TestEngineCloseReleasesOnlyItsCodexSession(t *testing.T) {
	srv, upgrades := startRuntimeCodexWS(t)
	client := runtimeCodexClient(srv)

	dir := t.TempDir()
	cwd := t.TempDir()
	sessA := session.New(cwd, dir)
	sessB := session.New(cwd, dir)
	engineA := &Engine{Opts: Options{Cwd: cwd, AgentDir: dir, Session: sessA}}
	engineB := &Engine{Opts: Options{Cwd: cwd, AgentDir: dir, Session: sessB}}
	t.Cleanup(engineB.Close)

	runRuntimeCodexTurn(t, client, sessA.ID())
	runRuntimeCodexTurn(t, client, sessB.ID())
	engineA.Close()
	engineA.Close()
	runRuntimeCodexTurn(t, client, sessA.ID())
	runRuntimeCodexTurn(t, client, sessB.ID())
	if upgrades.Load() != 3 {
		t.Fatalf("upgrades = %d, want 3", upgrades.Load())
	}
}

func TestAdoptSessionCloneReleasesPreviousCodexSession(t *testing.T) {
	srv, upgrades := startRuntimeCodexWS(t)
	client := runtimeCodexClient(srv)

	dir := t.TempDir()
	cwd := t.TempDir()
	sess := session.New(cwd, dir)
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	engine := &Engine{Opts: Options{Cwd: cwd, AgentDir: dir, Session: sess}}
	t.Cleanup(engine.Close)

	oldID := sess.ID()
	runRuntimeCodexTurn(t, client, oldID)
	child, err := sess.Fork(cwd, dir)
	if err != nil {
		t.Fatal(err)
	}
	engine.AdoptSession(child)
	runRuntimeCodexTurn(t, client, oldID)
	if upgrades.Load() != 2 {
		t.Fatalf("upgrades = %d, want 2", upgrades.Load())
	}
}

func startRuntimeCodexWS(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	_ = ai.CleanupSessionResources("")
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
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { _ = ai.CleanupSessionResources("") })
	return srv, &upgrades
}

func runtimeCodexClient(srv *httptest.Server) *ai.OpenAICodexClient {
	return &ai.OpenAICodexClient{
		BaseURL: srv.URL, APIKey: "k", HTTPClient: srv.Client(), Transport: "websocket",
		Headers: map[string]string{"originator": "pigo", "chatgpt-account-id": "acct-1"},
	}
}

func runRuntimeCodexTurn(t *testing.T, client *ai.OpenAICodexClient, sessionID string) {
	t.Helper()
	stream, err := client.StreamFn()(context.Background(), ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "hi"}},
	}, ai.Options{Model: "gpt-5.3-codex-spark", SessionID: sessionID})
	if err != nil {
		t.Fatal(err)
	}
	_, final := stream.Collect()
	if final == nil || final.Text() != "Hello, world" {
		t.Fatalf("text = %v", final)
	}
}
