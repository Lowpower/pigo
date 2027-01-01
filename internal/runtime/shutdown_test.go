package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestCloseEmitsSessionShutdownOnce(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "shutdown.log")
	h := spawnRuntimeExt(t, "session-shutdown-log", nil, "PIGO_MARK="+mark)
	e := &Engine{
		Hosts: []*ext.Host{h},
		Opts:  Options{Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}},
	}
	e.Close()
	e.Close()
	e.Shutdown()
	got, err := os.ReadFile(mark)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(got), "session_shutdown") != 1 {
		t.Fatalf("session_shutdown count: %q", got)
	}
}

func TestRPCEOFDuringPromptAborts(t *testing.T) {
	started := make(chan struct{})
	e := &Engine{
		Stream: func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
			close(started)
			<-ctx.Done()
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
	_ = p.pw.Close()
	waitRPCDone(t, p.done, 3*time.Second, p.out)
	if !strings.Contains(p.out.String(), `"type":"agent_settled"`) {
		t.Fatalf("missing agent_settled: %s", p.out.String())
	}
	if !strings.Contains(p.out.String(), `"aborted":true`) {
		t.Fatalf("expected aborted settle: %s", p.out.String())
	}
}

func TestShutdownAbortsActiveRun(t *testing.T) {
	started := make(chan struct{})
	e := &Engine{
		Stream: func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
			close(started)
			<-ctx.Done()
			return textReply("pong")(ctx, req, ai.Options{})
		},
		Provider: "anthropic",
		Tools:    tools.NewRegistry(),
		Opts:     Options{Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}},
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = e.RunPrintPrompt(context.Background(), nil, "hi", nil)
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt did not start")
	}
	e.Shutdown()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("Shutdown did not abort the print run")
	}
}
