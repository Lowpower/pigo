package runtime

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
)

func execCodemode(t *testing.T, e *Engine, ctx context.Context, code string) (string, bool) {
	t.Helper()
	tool := findBuiltin(e, "codemode")
	if tool == nil {
		t.Fatal("codemode was not registered")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return tool.Execute(ctx, map[string]any{"code": code})
}

func startSlowCodemodeMCP(t *testing.T, delay time.Duration) *Engine {
	t.Helper()
	srv := httptest.NewServer(delayMCPServer(delay))
	t.Cleanup(srv.Close)
	e := startEngineWithMCP(t, fmt.Sprintf(`{"mcpServers":{"slow":{"url":%q,"exposure":"codemode"}}}`, srv.URL))
	if !pendingHas(e, "mcp__slow") {
		t.Fatalf("pending=%v statuses=%+v", e.PendingNamespaces(), e.MCPStatuses())
	}
	return e
}

func TestCodemodeLocalScriptIgnoresSlowMCP(t *testing.T) {
	e := startSlowCodemodeMCP(t, 2*time.Second)
	start := time.Now()
	out, isErr := execCodemode(t, e, context.Background(), `const r = await tools.bash({command:"printf hi"}); return r.output`)
	if isErr || !strings.HasPrefix(out, "hi") {
		t.Fatalf("local script = %q err %v", out, isErr)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("slow MCP delayed a local script by %s", time.Since(start))
	}
	if !pendingHas(e, "mcp__slow") {
		t.Fatal("slow MCP finished before the local script returned")
	}
}

func TestCodemodeGlobalSearchListsConnectingMCP(t *testing.T) {
	e := startSlowCodemodeMCP(t, 2*time.Second)
	start := time.Now()
	out, isErr := execCodemode(t, e, context.Background(), `
		const found = await searchTools("bash");
		const text = await api({query: "bash"});
		return JSON.stringify({connecting: found.connecting, text});
	`)
	if isErr {
		t.Fatalf("global search = %q", out)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("global search waited: %s", time.Since(start))
	}
	if !strings.Contains(out, "mcp__slow") || !strings.Contains(out, "connecting") {
		t.Fatalf("connecting missing: %s", out)
	}
	if !pendingHas(e, "mcp__slow") {
		t.Fatal("slow MCP finished during global search")
	}
}

func TestCodemodeNamedLookupWaitsForMCP(t *testing.T) {
	for _, code := range []string{
		`return await api("slow")`,
		`const ns = await describeNamespace("slow"); return JSON.stringify(ns)`,
		`const ping = await tools.slow.ping({}); return JSON.stringify(ping)`,
	} {
		e := startSlowCodemodeMCP(t, 400*time.Millisecond)
		start := time.Now()
		out, isErr := execCodemode(t, e, context.Background(), code)
		if isErr {
			t.Fatalf("%s = %q", code, out)
		}
		if time.Since(start) < 200*time.Millisecond {
			t.Fatalf("%s did not wait: %s", code, time.Since(start))
		}
		if !strings.Contains(out, "ping") && !strings.Contains(out, "pong") {
			t.Fatalf("%s = %q", code, out)
		}
	}
}

func TestCodemodeNamedCallWaitsAfterMCPReconnect(t *testing.T) {
	var delay atomic.Int64
	srv := httptest.NewServer(slowPingServer(&delay))
	t.Cleanup(srv.Close)
	e := startEngineWithMCP(t, fmt.Sprintf(`{"mcpServers":{"slow":{"url":%q,"exposure":"codemode"}}}`, srv.URL))
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.mcp.WaitSettled(waitCtx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !e.Tools.Has("mcp__slow__ping") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !e.Tools.Has("mcp__slow__ping") {
		t.Fatal("ping was not installed")
	}

	delay.Store(int64(400 * time.Millisecond))
	if err := e.ReconnectMCP("slow"); err != nil {
		t.Fatal(err)
	}
	if !pendingHas(e, "mcp__slow") {
		t.Fatalf("reconnect pending=%v statuses=%+v", e.PendingNamespaces(), e.MCPStatuses())
	}
	start := time.Now()
	out, isErr := execCodemode(t, e, context.Background(), `const ping = await tools.slow.ping({}); return JSON.stringify(ping)`)
	if isErr || !strings.Contains(out, "pong") {
		t.Fatalf("reconnect call = %q err %v", out, isErr)
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Fatalf("reconnect call did not wait: %s", time.Since(start))
	}
}

func TestCodemodeNamedMCPWaitCancel(t *testing.T) {
	e := startSlowCodemodeMCP(t, 2*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	out, isErr := execCodemode(t, e, ctx, `return await tools.slow.ping({})`)
	if !isErr || (!strings.Contains(out, "canceled") && !strings.Contains(out, "cancelled")) {
		t.Fatalf("cancel = %q err %v", out, isErr)
	}
}

func TestCodemodeNamedMCPConnectFailure(t *testing.T) {
	srv := httptest.NewServer(delayMCPServer(5 * time.Second))
	t.Cleanup(srv.Close)
	e := startEngineWithMCP(t, fmt.Sprintf(`{"mcpServers":{"dead":{"url":%q,"exposure":"codemode","timeout":1}}}`, srv.URL))
	if !pendingHas(e, "mcp__dead") {
		t.Fatalf("pending=%v statuses=%+v", e.PendingNamespaces(), e.MCPStatuses())
	}
	callOut, callErr := execCodemode(t, e, context.Background(), `return await tools.dead.ping({})`)
	if !callErr {
		t.Fatalf("failed call = %q", callOut)
	}

	out, isErr := execCodemode(t, e, context.Background(), `return await api("dead")`)
	if !isErr {
		t.Fatalf("failed lookup = %q", out)
	}
	var failed string
	for _, st := range e.MCPStatuses() {
		if st.Name == "dead" {
			failed = st.Err
		}
	}
	if failed == "" || !strings.Contains(out, failed) {
		t.Fatalf("failure = %q status err %q call %q", out, failed, callOut)
	}
	if !strings.Contains(callOut, failed) {
		t.Fatalf("failed call = %q status err %q", callOut, failed)
	}
}

func TestCodemodeNamedMCPMissingTool(t *testing.T) {
	e := startSlowCodemodeMCP(t, 300*time.Millisecond)
	out, isErr := execCodemode(t, e, context.Background(), `return await describeTool("slow.nope")`)
	if !isErr || !strings.Contains(out, "unknown tool: slow.nope") {
		t.Fatalf("missing lookup = %q err %v", out, isErr)
	}

	e = startSlowCodemodeMCP(t, 300*time.Millisecond)
	out, isErr = execCodemode(t, e, context.Background(), `return await tools.slow.nope({})`)
	if !isErr || !strings.Contains(out, "unknown tool") {
		t.Fatalf("missing call = %q err %v", out, isErr)
	}
}

func TestCodemodeNamedWaitTimeout(t *testing.T) {
	e := lookupEngine(t)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `return await tools.lab.run({})`,
	})
	elapsed := time.Since(start)
	if !isErr || !strings.Contains(out, "still connecting") {
		t.Fatalf("timeout = %q err %v after %s", out, isErr, elapsed)
	}
	if elapsed < 59*time.Second || elapsed > 70*time.Second {
		t.Fatalf("timeout waited %s", elapsed)
	}

	start = time.Now()
	out, isErr = codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `return await api("lab")`,
	})
	elapsed = time.Since(start)
	if !isErr || !strings.Contains(out, "still connecting after one minute") {
		t.Fatalf("lookup timeout = %q err %v after %s", out, isErr, elapsed)
	}
	if elapsed < 59*time.Second || elapsed > 70*time.Second {
		t.Fatalf("lookup timeout waited %s", elapsed)
	}
}

func TestFirstPromptWaitsOnlyForDirectMCP(t *testing.T) {
	slow := httptest.NewServer(delayMCPServer(2 * time.Second))
	t.Cleanup(slow.Close)
	direct := httptest.NewServer(boxMCPServer(250 * time.Millisecond))
	t.Cleanup(direct.Close)

	e := startEngineWithMCP(t, fmt.Sprintf(
		`{"mcpServers":{"slow":{"url":%q,"exposure":"codemode"},"web":{"url":%q,"exposure":"direct"}}}`,
		slow.URL, direct.URL,
	))
	if !pendingHas(e, "mcp__slow") {
		t.Fatalf("pending=%v statuses=%+v", e.PendingNamespaces(), e.MCPStatuses())
	}
	if pendingHas(e, "mcp__web") {
		t.Fatal("direct server registered a pending namespace")
	}

	off := false
	e.Opts.Config.CompactionOn = &off
	var saw time.Time
	e.Stream = func(context.Context, ai.Context, ai.Options) (*ai.EventStream, error) {
		saw = time.Now()
		return nil, fmt.Errorf("provider down")
	}
	wireQueues(e)
	start := time.Now()
	_ = e.RunPrompt(context.Background(), nil, "hi", nil).Collect()
	if saw.IsZero() {
		t.Fatal("provider was not called")
	}
	waited := saw.Sub(start)
	if waited < 150*time.Millisecond {
		t.Fatalf("direct server did not delay the prompt: %s", waited)
	}
	if waited > time.Second {
		t.Fatalf("slow codemode server delayed the prompt by %s", waited)
	}
	if !pendingHas(e, "mcp__slow") {
		t.Fatal("first prompt waited for the slow codemode server")
	}
}

func TestCodemodeLateExtensionToolWaitsWhileMCPConnects(t *testing.T) {
	e := startSlowCodemodeMCP(t, 1500*time.Millisecond)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab", Aliases: []string{"laboratory"}}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(40 * time.Millisecond)
		e.Tools.Upsert(fnTool{
			name: "lab__run", schema: objectSchema(),
			fn: func(context.Context, map[string]any) (string, bool) {
				return "ran", false
			},
		})
		_ = e.SettlePendingNamespace(nil, "lab", "")
	}()
	start := time.Now()
	out, isErr := execCodemode(t, e, context.Background(), `return await tools.lab.run({})`)
	if isErr || !strings.Contains(out, "ran") {
		t.Fatalf("late extension call = %q err %v", out, isErr)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("late extension wait lasted %s", time.Since(start))
	}
	if !pendingHas(e, "mcp__slow") {
		t.Fatal("slow MCP finished during the extension wait")
	}
}
