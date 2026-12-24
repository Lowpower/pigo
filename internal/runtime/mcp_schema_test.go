package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestDirectUndeclarableMCPToolDoesNotPoisonPrompt(t *testing.T) {
	env := startSchemaMCP(t, "direct", true)
	var captured []ai.Tool
	env.engine.Stream = rejectVectorSearch(&captured)

	events := env.engine.RunPrompt(context.Background(), nil, "hello", nil).Collect()
	asst := lastSchemaAssistant(events)
	if toolListHasName(captured, "mcp__docs__vector") || schemaHasProperty(captured, "$vectorSearch") {
		t.Fatalf("undeclarable tool was declared: %v", namesOf(captured))
	}
	if !toolListHasName(captured, "read") || !toolListHasName(captured, "mcp__docs__ping") {
		t.Fatalf("safe tools missing: %v", namesOf(captured))
	}
	if asst == nil || asst.StopReason != ai.StopStop || asst.Text() != "ok" {
		t.Fatalf("prompt failed: %+v", asst)
	}

	info, ok := env.engine.mcpInfo("mcp__docs__vector")
	if !ok || info.Exposure != "codemode" {
		t.Fatalf("exposure=%+v ok=%v", info, ok)
	}
	st := schemaStatus(env.engine, "docs")
	want := "vector only reachable from codemode (parameter names providers reject)"
	if st.Note != want {
		t.Fatalf("note=%q", st.Note)
	}
	warns := strings.Join(env.engine.ExtensionWarnings(), "\n")
	if !strings.Contains(warns, "Warning: docs: "+want) {
		t.Fatalf("warnings=%q", warns)
	}

	events = env.engine.RunPrompt(context.Background(), nil, "still hello", nil).Collect()
	asst = lastSchemaAssistant(events)
	if asst == nil || asst.StopReason != ai.StopStop {
		t.Fatalf("second prompt failed: %+v", asst)
	}
}

func TestSafeDirectMCPSchemaStaysDeclared(t *testing.T) {
	env := startSchemaMCP(t, "direct", false)
	var captured []ai.Tool
	env.engine.Stream = rejectVectorSearch(&captured)
	events := env.engine.RunPrompt(context.Background(), nil, "hello", nil).Collect()
	asst := lastSchemaAssistant(events)
	if !toolListHasName(captured, "mcp__docs__vector") {
		t.Fatalf("safe tool missing: %v", namesOf(captured))
	}
	if asst == nil || asst.StopReason != ai.StopStop {
		t.Fatalf("prompt failed: %+v", asst)
	}
	info, _ := env.engine.mcpInfo("mcp__docs__vector")
	if info.Exposure != "direct" {
		t.Fatalf("exposure=%s", info.Exposure)
	}
}

func TestToolSearchSkipsUndeclarableMCPTool(t *testing.T) {
	env := startSchemaMCP(t, "deferred", true)
	if err := env.mgr.WaitEnabled(context.Background()); err != nil {
		t.Fatal(err)
	}
	env.engine.installMCPTools()
	env.engine.Tools.Upsert(searchTool{engine: env.engine})
	env.engine.SetActiveTools([]string{"read", "bash", "edit", "write", "grep", "find", "ls", "tool_search"})

	out, isErr := searchTool{engine: env.engine}.Execute(context.Background(), map[string]any{"query": "vector"})
	if isErr {
		t.Fatalf("search: %s", out)
	}
	if strings.Contains(out, "mcp__docs__vector") {
		t.Fatalf("tool_search loaded undeclarable tool: %q", out)
	}
	if toolListHasName(env.engine.providerTools(), "mcp__docs__vector") {
		t.Fatalf("provider tools=%v", namesOf(env.engine.providerTools()))
	}

	var captured []ai.Tool
	env.engine.Stream = rejectVectorSearch(&captured)
	events := env.engine.RunPrompt(context.Background(), nil, "hello", nil).Collect()
	asst := lastSchemaAssistant(events)
	if schemaHasProperty(captured, "$vectorSearch") {
		t.Fatalf("request declared $vectorSearch: %v", namesOf(captured))
	}
	if asst == nil || asst.StopReason != ai.StopStop {
		t.Fatalf("prompt failed: %+v", asst)
	}
}

func TestModelOnlyUndeclarableMCPToolIsDemoted(t *testing.T) {
	env := startSchemaMCP(t, "model-only", true)
	if err := env.mgr.WaitEnabled(context.Background()); err != nil {
		t.Fatal(err)
	}
	var captured []ai.Tool
	env.engine.Stream = rejectVectorSearch(&captured)
	events := env.engine.RunPrompt(context.Background(), nil, "hello", nil).Collect()
	asst := lastSchemaAssistant(events)
	info, _ := env.engine.mcpInfo("mcp__docs__vector")
	if info.Exposure != "codemode" {
		t.Fatalf("exposure=%s", info.Exposure)
	}
	if toolListHasName(captured, "mcp__docs__vector") {
		t.Fatalf("model-only tool still declared: %v", namesOf(captured))
	}
	if asst == nil || asst.StopReason != ai.StopStop {
		t.Fatalf("prompt failed: %+v", asst)
	}
}

func TestDemotedMCPToolEnablesCodemode(t *testing.T) {
	srv := httptest.NewServer(schemaMCPServer(true))
	t.Cleanup(srv.Close)
	agentDir := t.TempDir()
	cwd := t.TempDir()
	body := fmt.Sprintf(`{"mcpServers":{"docs":{"url":%q,"exposure":"direct"}}}`, srv.URL)
	if err := os.WriteFile(filepath.Join(agentDir, "mcp.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := New(context.Background(), Options{
		AgentDir: agentDir, Cwd: cwd, Offline: true,
		NoExtensions: true, NoSkills: true, NoPromptTpls: true, NoThemes: true,
		Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	if err := e.mcp.WaitDirect(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.installMCPTools()
	if !containsName(e.activeSnapshot(), "codemode") {
		t.Fatalf("codemode was not enabled: %v", e.activeSnapshot())
	}
	if toolListHasName(e.providerTools(), "mcp__docs__vector") {
		t.Fatalf("demoted tool declared: %v", namesOf(e.providerTools()))
	}
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-vector", Name: "codemode",
		Args: map[string]any{"code": `return await tools.mcp__docs__vector({})`},
	})
	if isErr || !strings.Contains(out, "hits") {
		t.Fatalf("codemode call = %q err %v", out, isErr)
	}
}

type schemaMCPEnv struct {
	mgr    *mcp.Manager
	engine *Engine
}

func startSchemaMCP(t *testing.T, exposure string, badName bool) schemaMCPEnv {
	t.Helper()
	srv := httptest.NewServer(schemaMCPServer(badName))
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: srv.URL, Enabled: true, Exposure: exposure},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)

	off := false
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewBuiltins(tools.Options{Cwd: t.TempDir()}),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
	}
	wireQueues(e)
	return schemaMCPEnv{mgr: mgr, engine: e}
}

func schemaMCPServer(badName bool) http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "0"}, nil)
	pingSchema := map[string]any{"type": "object", "properties": map[string]any{
		"q": map[string]any{"type": "string"},
	}}
	prop := "vectorSearch"
	if badName {
		prop = "$vectorSearch"
	}
	vectorSchema := map[string]any{"type": "object", "properties": map[string]any{
		prop: map[string]any{"type": "object"},
	}}
	server.AddTool(&sdkmcp.Tool{Name: "ping", Description: "ping", InputSchema: pingSchema}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "pong"}}}, nil
	})
	server.AddTool(&sdkmcp.Tool{Name: "vector", Description: "Vector search.", InputSchema: vectorSchema}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "hits"}}}, nil
	})
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func rejectVectorSearch(captured *[]ai.Tool) ai.StreamFn {
	return func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		*captured = append([]ai.Tool(nil), req.Tools...)
		if schemaHasProperty(req.Tools, "$vectorSearch") {
			return ai.EmitMessage(ctx, &ai.AssistantMessage{
				Role:         ai.RoleAssistant,
				StopReason:   ai.StopError,
				ErrorMessage: "rejected $vectorSearch",
			}), nil
		}
		return textReply("ok")(ctx, req, ai.Options{})
	}
}

func lastSchemaAssistant(events []agent.Event) *ai.AssistantMessage {
	var last *ai.AssistantMessage
	for _, ev := range events {
		if ev.Assistant != nil {
			last = ev.Assistant
		}
	}
	return last
}

func toolListHasName(list []ai.Tool, name string) bool {
	for _, tool := range list {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func schemaHasProperty(list []ai.Tool, key string) bool {
	raw, _ := json.Marshal(list)
	return strings.Contains(string(raw), `"`+key+`"`)
}

func schemaStatus(e *Engine, name string) mcp.Status {
	for _, st := range e.MCPStatuses() {
		if st.Name == name {
			return st
		}
	}
	return mcp.Status{}
}

func containsName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
