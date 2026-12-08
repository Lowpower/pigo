package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestNestedHookHelperProcess(_ *testing.T) {
	if os.Getenv("PIGO_NESTED_HOOK") == "" {
		return
	}
	mark := os.Getenv("PIGO_MARK")
	write := func(kind string, payload map[string]any) {
		f, err := os.OpenFile(mark, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return
		}
		raw, _ := json.Marshal(payload)
		_, _ = f.WriteString(kind + " " + string(raw) + "\n")
		_ = f.Close()
	}
	_ = ext.Serve(ext.Handler{
		Name:   "nested-hook",
		Events: []string{"tool_call", "tool_result", "tool_execution_start", "tool_execution_end"},
		OnEvent: func(event string, payload map[string]any) map[string]any {
			write(event, payload)
			if payload["toolName"] != "echo" {
				return nil
			}
			switch event {
			case "tool_call":
				input, _ := payload["input"].(map[string]any)
				text, _ := input["text"].(string)
				if text == "block" {
					res := map[string]any{"block": true, "reason": "nope"}
					if input["stop"] == true {
						res["terminate"] = true
					}
					return res
				}
				if text == "hi" {
					return map[string]any{"input": map[string]any{"text": "yo"}}
				}
			case "tool_result":
				if payload["content"] == "yo" {
					return map[string]any{"content": "rewritten"}
				}
				if payload["content"] == "flag" {
					return map[string]any{"content": "flagged", "isError": true}
				}
			}
			return nil
		},
	})
}

func spawnNestedHook(t *testing.T, mark string) *ext.Host {
	t.Helper()
	h, err := ext.Spawn(context.Background(), "nested-hook",
		[]string{os.Args[0], "-test.run=^TestNestedHookHelperProcess$"},
		ext.Options{Env: []string{"PIGO_NESTED_HOOK=1", "PIGO_MARK=" + mark}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return h
}

func nestedHookLines(t *testing.T, mark string) []string {
	t.Helper()
	raw, err := os.ReadFile(mark)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatal(err)
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

func nestedHookPayload(t *testing.T, line, kind string) map[string]any {
	t.Helper()
	if !strings.HasPrefix(line, kind+" ") {
		t.Fatalf("line %q, want %s", line, kind)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(strings.TrimPrefix(line, kind+" ")), &payload); err != nil {
		t.Fatal(err)
	}
	return payload
}

func echoSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"text": map[string]any{"type": "string"},
			"stop": map[string]any{"type": "boolean"},
		},
	}
}

func TestNestedCallHooksBlockRewriteAndResult(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "events")
	h := spawnNestedHook(t, mark)
	var saw map[string]any
	var ran int
	e := &Engine{
		Hosts: []*ext.Host{h},
		Opts:  Options{Config: config.Config{Model: "x", Provider: "mock"}},
		Tools: tools.NewRegistry(fnTool{
			name: "echo", schema: echoSchema(),
			fn: func(_ context.Context, args map[string]any) (string, bool) {
				ran++
				saw = args
				text, _ := args["text"].(string)
				return text, false
			},
		}),
	}
	e.openNested(context.Background(), "parent")
	t.Cleanup(func() { e.finishNested("parent") })

	blocked := e.executeNested(context.Background(), "parent", "echo", map[string]any{"text": "block"})
	if blocked["isError"] != true || blocked["content"] != "nope" {
		t.Fatalf("blocked = %v", blocked)
	}
	if ran != 0 {
		t.Fatal("blocked call ran the tool")
	}
	for _, line := range nestedHookLines(t, mark) {
		kind := strings.SplitN(line, " ", 2)[0]
		payload := nestedHookPayload(t, line, kind)
		if payload["parentToolCallId"] == nil {
			continue
		}
		if kind != "tool_call" {
			t.Fatalf("blocked nested call emitted %s", kind)
		}
	}
	snap := e.finishNested("parent")
	e.openNested(context.Background(), "parent")
	if snap.calls == nil || len(snap.calls.Calls) != 1 || snap.calls.Calls[0].Status != "error" {
		t.Fatalf("blocked record = %+v", snap.calls)
	}

	rewritten := e.executeNested(context.Background(), "parent", "echo", map[string]any{"text": "hi"})
	if ran != 1 || saw["text"] != "yo" {
		t.Fatalf("ran=%d args=%v", ran, saw)
	}
	if rewritten["content"] != "rewritten" || rewritten["isError"] != false {
		t.Fatalf("rewritten = %v", rewritten)
	}
	var end map[string]any
	for _, line := range nestedHookLines(t, mark) {
		if !strings.HasPrefix(line, "tool_execution_end ") {
			continue
		}
		payload := nestedHookPayload(t, line, "tool_execution_end")
		if payload["toolCallId"] == rewritten["toolCallId"] {
			end = payload
		}
	}
	if end == nil || end["content"] != "yo" || end["isError"] != false {
		t.Fatalf("execution end = %v", end)
	}

	flagged := e.executeNested(context.Background(), "parent", "echo", map[string]any{"text": "flag"})
	if flagged["content"] != "flagged" || flagged["isError"] != true {
		t.Fatalf("flagged = %v", flagged)
	}

	e.executeNested(context.Background(), "parent", "echo", map[string]any{"text": "block", "stop": true})
	e.mu.Lock()
	stopped := e.stopAfterTools
	e.mu.Unlock()
	if !stopped {
		t.Fatal("terminate did not stop the next turn")
	}
}

func TestCodemodeScriptUsesNestedHooks(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "events")
	h := spawnNestedHook(t, mark)
	var ran int
	e := &Engine{
		Hosts: []*ext.Host{h},
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
	}
	reg := tools.NewBuiltins(tools.Options{Cwd: e.Opts.Cwd})
	reg.Upsert(codeTool{engine: e})
	reg.Upsert(fnTool{
		name: "echo", schema: echoSchema(),
		fn: func(_ context.Context, args map[string]any) (string, bool) {
			ran++
			text, _ := args["text"].(string)
			return text, false
		},
	})
	e.Tools = reg

	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-1", Name: "codemode",
		Args: map[string]any{"code": `return await tools.echo({text:"block"})`},
	})
	if !isErr || !strings.Contains(out, "nope") {
		t.Fatalf("script block = %q err %v", out, isErr)
	}
	if ran != 0 {
		t.Fatal("script block ran echo")
	}

	out, isErr = e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-2", Name: "codemode",
		Args: map[string]any{"code": `return await tools.echo({text:"hi"})`},
	})
	if isErr || !strings.Contains(out, "rewritten") {
		t.Fatalf("script rewrite = %q err %v", out, isErr)
	}
	meta := e.takeResultMeta(agent.ToolCall{ID: "call-2"})
	if meta.Nested == nil || len(meta.Nested.Calls) != 1 || meta.Nested.Calls[0].Name != "echo" {
		t.Fatalf("script nested = %+v", meta.Nested)
	}

	out, isErr = e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-3", Name: "codemode",
		Args: map[string]any{"code": `const r = await tools.bash({command:"printf hi"}); return r.output`},
	})
	if isErr || !strings.HasPrefix(out, "hi") {
		t.Fatalf("bash = %q err %v", out, isErr)
	}
}

func TestLooseScriptCallStillHooks(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "events")
	h := spawnNestedHook(t, mark)
	var ran int
	e := &Engine{
		Hosts: []*ext.Host{h},
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
	}
	e.Tools = tools.NewRegistry(codeTool{engine: e}, fnTool{
		name: "echo", schema: echoSchema(),
		fn: func(_ context.Context, args map[string]any) (string, bool) {
			ran++
			text, _ := args["text"].(string)
			return text, false
		},
	})
	tool := codeTool{engine: e}
	out, isErr := tool.Execute(context.Background(), map[string]any{
		"code": `return await tools.echo({text:"block"})`,
	})
	if !isErr || !strings.Contains(out, "nope") || ran != 0 {
		t.Fatalf("loose block = %q err %v ran %d", out, isErr, ran)
	}
	out, isErr = tool.Execute(context.Background(), map[string]any{
		"code": `return await tools.echo({text:"hi"})`,
	})
	if isErr || !strings.Contains(out, "rewritten") || ran != 1 {
		t.Fatalf("loose rewrite = %q err %v ran %d", out, isErr, ran)
	}
}

func TestCodemodeScriptWaitsForMCP(t *testing.T) {
	var delay atomic.Int64
	srv := httptest.NewServer(slowPingServer(&delay))
	t.Cleanup(srv.Close)

	e := &Engine{
		Opts: Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
	}
	e.Tools = tools.NewRegistry(codeTool{engine: e}, fnTool{
		name: "ready", schema: objectSchema(),
		fn: func(context.Context, map[string]any) (string, bool) {
			delay.Store(int64(300 * time.Millisecond))
			if err := e.ReconnectMCP("slow"); err != nil {
				return err.Error(), true
			}
			if e.Tools.Has("mcp__slow__ping") {
				return "still registered", true
			}
			return "ok", false
		},
	})
	mgr := mcp.New([]mcp.Server{{
		Name:   "slow",
		Config: mcp.Config{URL: srv.URL, Enabled: true},
	}}, e.Opts.Cwd)
	e.mcp = mgr
	mgr.SetOnChange(func() { e.onMCPChange() })
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)
	waitCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := mgr.WaitSettled(waitCtx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for !e.Tools.Has("mcp__slow__ping") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !e.Tools.Has("mcp__slow__ping") {
		t.Fatal("ping was not installed")
	}

	start := time.Now()
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-1", Name: "codemode",
		Args: map[string]any{"code": `await tools.ready({}); return await tools.mcp__slow__ping({})`},
	})
	if isErr || !strings.Contains(out, "pong") {
		t.Fatalf("script = %q err %v", out, isErr)
	}
	if time.Since(start) < 200*time.Millisecond {
		t.Fatalf("script did not wait for the server: %s", time.Since(start))
	}
}

func slowPingServer(delay *atomic.Int64) http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "0"}, nil)
	server.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if d := time.Duration(delay.Load()); d > 0 && (method == "initialize" || method == "server/discover") {
				timer := time.NewTimer(d)
				select {
				case <-ctx.Done():
					timer.Stop()
					return nil, ctx.Err()
				case <-timer.C:
				}
			}
			return next(ctx, method, req)
		}
	})
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	server.AddTool(&sdkmcp.Tool{Name: "ping", Description: "ping", InputSchema: schema}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "pong"}}}, nil
	})
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}
