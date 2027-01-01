package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestMCPConnectingRegistersPendingNamespace(t *testing.T) {
	e, _ := startSlowCodemodeMCP(t, 400*time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if got := pendingNames(t, e); strings.Join(got, ",") == "mcp__slow" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("pending=%v statuses=%+v", pendingNames(t, e), e.MCPStatuses())
}

func TestUnrelatedCodemodeScriptDoesNotWaitForSlowMCP(t *testing.T) {
	e, _ := startSlowCodemodeMCP(t, 800*time.Millisecond)
	start := time.Now()
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-local", Name: "codemode",
		Args: map[string]any{"code": `return await tools.ready({})`},
	})
	if isErr || !strings.Contains(out, "ok") {
		t.Fatalf("script = %q err %v", out, isErr)
	}
	if time.Since(start) > 300*time.Millisecond {
		t.Fatalf("local script waited %s", time.Since(start))
	}
}

func TestCodemodeCallWaitsForConnectingMCP(t *testing.T) {
	e, _ := startSlowCodemodeMCP(t, 300*time.Millisecond)
	start := time.Now()
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-ping", Name: "codemode",
		Args: map[string]any{"code": `return await tools.slow.ping({})`},
	})
	if isErr || !strings.Contains(out, "pong") {
		t.Fatalf("script = %q err %v", out, isErr)
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Fatalf("named call did not wait: %s", time.Since(start))
	}
}

func TestCodemodeNamedLookupWaitsAndGlobalSearchDoesNot(t *testing.T) {
	e, _ := startSlowCodemodeMCP(t, 350*time.Millisecond)
	start := time.Now()
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-search", Name: "codemode",
		Args: map[string]any{"code": `return await api({query: "ping"})`},
	})
	if isErr {
		t.Fatalf("search = %q err %v", out, isErr)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("global search waited %s", time.Since(start))
	}
	if !strings.Contains(out, "still connecting") {
		t.Fatalf("search missing connecting: %q", out)
	}

	start = time.Now()
	out, isErr = e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-api", Name: "codemode",
		Args: map[string]any{"code": `return await api("slow")`},
	})
	if isErr || !strings.Contains(out, "mcp__slow__ping") {
		t.Fatalf("api = %q err %v", out, isErr)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatalf("named lookup did not wait: %s", time.Since(start))
	}
}

func TestCodemodePendingCallReportsFailureAndMissingTool(t *testing.T) {
	fail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(250 * time.Millisecond)
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(fail.Close)
	e := startCodemodeMCP(t, "down", fail.URL, 0)
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-fail", Name: "codemode",
		Args: map[string]any{"code": `return await tools.down.ping({})`},
	})
	if !isErr || !strings.Contains(out, "failed to connect") {
		t.Fatalf("failure = %q err %v", out, isErr)
	}

	e2, _ := startSlowCodemodeMCP(t, 200*time.Millisecond)
	out, isErr = e2.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-miss", Name: "codemode",
		Args: map[string]any{"code": `return await tools.slow.nope({})`},
	})
	if !isErr || !strings.Contains(out, "has no such tool") {
		t.Fatalf("missing = %q err %v", out, isErr)
	}
}

func TestCodemodePendingCallTimeoutAndCancel(t *testing.T) {
	e, _ := startSlowCodemodeMCP(t, 2*time.Second)
	e.pendingWait = 150 * time.Millisecond
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-timeout", Name: "codemode",
		Args: map[string]any{"code": `return await tools.slow.ping({})`},
	})
	if !isErr || !strings.Contains(out, "still connecting after a minute") {
		t.Fatalf("timeout = %q err %v", out, isErr)
	}

	e2, _ := startSlowCodemodeMCP(t, 2*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan string, 1)
	go func() {
		out, _ := e2.Executor().Execute(ctx, agent.ToolCall{
			ID: "call-cancel", Name: "codemode",
			Args: map[string]any{"code": `return await tools.slow.ping({})`},
		})
		done <- out
	}()
	time.Sleep(40 * time.Millisecond)
	cancel()
	select {
	case out := <-done:
		if strings.Contains(out, "pong") {
			t.Fatalf("canceled call succeeded: %q", out)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel left the script waiting")
	}
}

func TestCodemodeWaitsForLateExtensionTool(t *testing.T) {
	e := &Engine{
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
		Tools: tools.NewRegistry(codeTool{engine: nil}),
	}
	e.Tools.Upsert(codeTool{engine: e})
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab", Aliases: []string{"lab"}}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(200 * time.Millisecond)
		e.Tools.Upsert(fnTool{
			name: "lab__run", schema: objectSchema(),
			fn: func(context.Context, map[string]any) (string, bool) { return "ran", false },
		})
		_ = e.SettlePendingNamespace(nil, "lab", "")
	}()
	start := time.Now()
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-lab", Name: "codemode",
		Args: map[string]any{"code": `return await tools.lab__run({})`},
	})
	if isErr || !strings.Contains(out, "ran") {
		t.Fatalf("late tool = %q err %v", out, isErr)
	}
	if time.Since(start) < 150*time.Millisecond {
		t.Fatalf("late tool did not wait: %s", time.Since(start))
	}
}

func startSlowCodemodeMCP(t *testing.T, delay time.Duration) (*Engine, *mcp.Manager) {
	t.Helper()
	srv := httptest.NewServer(delayMCPServer(delay))
	t.Cleanup(srv.Close)
	return startCodemodeMCP(t, "slow", srv.URL, delay), nil
}

func startCodemodeMCP(t *testing.T, name, url string, _ time.Duration) *Engine {
	t.Helper()
	e := &Engine{
		Opts: Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
	}
	e.Tools = tools.NewRegistry(codeTool{engine: e}, fnTool{
		name: "ready", schema: objectSchema(),
		fn: func(context.Context, map[string]any) (string, bool) { return "ok", false },
	})
	mgr := mcp.New([]mcp.Server{{
		Name:   name,
		Config: mcp.Config{URL: url, Enabled: true},
	}}, e.Opts.Cwd)
	e.mcp = mgr
	mgr.SetOnChange(func() { e.onMCPChange() })
	mgr.Start(context.Background())
	e.syncMCPPending()
	t.Cleanup(mgr.Close)
	return e
}
