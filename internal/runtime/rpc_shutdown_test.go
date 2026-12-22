package runtime

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/tools"
)

type rpcPipe struct {
	pw   *io.PipeWriter
	enc  *json.Encoder
	out  *syncBuf
	done chan error
}

func startRPCPipe(t *testing.T, e *Engine) *rpcPipe {
	t.Helper()
	pr, pw := io.Pipe()
	p := &rpcPipe{pw: pw, enc: json.NewEncoder(pw), out: &syncBuf{}, done: make(chan error, 1)}
	go func() { p.done <- e.ServeRPC(context.Background(), pr, p.out) }()
	t.Cleanup(func() { _ = pw.Close() })
	return p
}

func (p *rpcPipe) send(t *testing.T, v map[string]any) {
	t.Helper()
	if err := p.enc.Encode(v); err != nil {
		t.Fatal(err)
	}
}

func waitRPCDone(t *testing.T, done <-chan error, timeout time.Duration, out *syncBuf) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ServeRPC: %v out=%s", err, out.String())
		}
	case <-time.After(timeout):
		t.Fatalf("ServeRPC did not return; out=%s", out.String())
	}
}

func shutdownEngine(t *testing.T, kind string) *Engine {
	t.Helper()
	h := spawnRuntimeExt(t, kind, nil)
	e := &Engine{
		Hosts: []*ext.Host{h},
		Opts:  Options{Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}},
	}
	e.bindExtensionHooks()
	e.rebuildCommands()
	return e
}

func TestRPCIdleExtensionShutdownWithoutInput(t *testing.T) {
	e := shutdownEngine(t, "rpc-shutdown-idle")
	p := startRPCPipe(t, e)
	e.DispatchEvent(context.Background(), "session_start", map[string]any{"reason": "startup"})
	waitRPCDone(t, p.done, 3*time.Second, p.out)
}

func TestRPCCommandShutdownWritesResponseFirst(t *testing.T) {
	e := shutdownEngine(t, "rpc-shutdown-cmd")
	p := startRPCPipe(t, e)
	p.send(t, map[string]any{"id": "q", "type": "prompt", "message": "/quit-now"})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(p.out.String(), `"command":"prompt"`) && strings.Contains(p.out.String(), `"id":"q"`) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(p.out.String(), `"command":"prompt"`) || !strings.Contains(p.out.String(), `"success":true`) {
		t.Fatalf("missing prompt response before shutdown: %s", p.out.String())
	}
	waitRPCDone(t, p.done, 3*time.Second, p.out)
	rows := decodeRPCRows(t, p.out.String())
	var sawResponse bool
	for _, r := range rows {
		if r["type"] == "response" && r["command"] == "prompt" && r["id"] == "q" {
			sawResponse = true
			if r["success"] != true {
				t.Fatalf("prompt response = %#v", r)
			}
		}
	}
	if !sawResponse {
		t.Fatalf("prompt response missing after exit: %s", p.out.String())
	}
}

func TestRPCShutdownAndEOFCleanupOnce(t *testing.T) {
	e := newPongEngine(Options{Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}})
	wireQueues(e)
	p := startRPCPipe(t, e)
	p.send(t, map[string]any{"id": "g", "type": "get_state"})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(p.out.String(), `"command":"get_state"`) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		e.HandleHostCall(nil, "shutdown", nil)
	}()
	go func() {
		defer wg.Done()
		_ = p.pw.Close()
	}()
	wg.Wait()
	waitRPCDone(t, p.done, 3*time.Second, p.out)
	select {
	case err := <-p.done:
		t.Fatalf("ServeRPC returned twice: %v", err)
	default:
	}
}

func TestRPCShutdownDuringPromptWaitsForSettle(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	e := &Engine{
		Stream: func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return textReply("pong")(ctx, req, ai.Options{})
		},
		Provider: "anthropic",
		Tools:    tools.NewRegistry(),
		Opts:     Options{Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}},
	}
	wireQueues(e)
	p := startRPCPipe(t, e)
	p.send(t, map[string]any{"id": "p", "type": "prompt", "message": "hi"})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not start")
	}
	e.HandleHostCall(nil, "shutdown", nil)
	select {
	case err := <-p.done:
		t.Fatalf("ServeRPC returned before prompt settled: %v out=%s", err, p.out.String())
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	waitRPCDone(t, p.done, 3*time.Second, p.out)
	if !strings.Contains(p.out.String(), `"command":"prompt"`) {
		t.Fatalf("missing prompt response: %s", p.out.String())
	}
	if !strings.Contains(p.out.String(), `"type":"agent_settled"`) {
		t.Fatalf("missing agent_settled: %s", p.out.String())
	}
}

func TestRPCIdleShutdownAfterCommandResponse(t *testing.T) {
	e := newPongEngine(Options{Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}})
	p := startRPCPipe(t, e)
	p.send(t, map[string]any{"id": "g", "type": "get_state"})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(p.out.String(), `"id":"g"`) && strings.Contains(p.out.String(), `"command":"get_state"`) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(p.out.String(), `"command":"get_state"`) {
		t.Fatalf("missing get_state response: %s", p.out.String())
	}
	e.HandleHostCall(nil, "shutdown", nil)
	waitRPCDone(t, p.done, 3*time.Second, p.out)
}
