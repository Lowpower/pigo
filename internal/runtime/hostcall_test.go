package runtime

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/protocol"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestGetContextUsageUsesLastUsage(t *testing.T) {
	dir := t.TempDir()
	sess := session.New(dir, dir)
	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{Input: 800, Output: 50, TotalTokens: 850},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "old"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{Input: 9000, Output: 100, TotalTokens: 9100},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "later"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("toolResult", map[string]any{
		"role": "toolResult", "content": strings.Repeat("x", 40),
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		System: strings.Repeat("s", 4000),
		Opts:   Options{Session: sess, ContextWindow: 10000},
	}
	usage := e.HandleHostCall(nil, "getContextUsage", nil)
	// Last assistant usage is 9100; the earlier 850 is not added again. The
	// tool result is 40 chars (ceil(40/4) = 10 tokens). The system prompt is
	// already inside that usage.
	if usage["tokens"] != 9110 {
		t.Fatalf("usage=%v", usage)
	}

	empty := (&Engine{System: "abcdefgh", Opts: Options{ContextWindow: 1000}}).HandleHostCall(nil, "getContextUsage", nil)
	if empty["tokens"] != 2 {
		t.Fatalf("no usage=%v", empty)
	}
}

func TestHostCallExecAndUsage(t *testing.T) {
	e := &Engine{Opts: Options{Cwd: t.TempDir(), ContextWindow: 1000}}
	got := e.HandleHostCall(nil, "exec", map[string]any{"command": "echo", "args": []any{"hello-host"}})
	out, _ := got["stdout"].(string)
	if !strings.Contains(out, "hello-host") {
		t.Fatalf("exec stdout=%v", got)
	}
	if code, _ := got["code"].(int); code != 0 {
		t.Fatalf("exec code=%v", got["code"])
	}
	usage := e.HandleHostCall(nil, "getContextUsage", nil)
	if usage["contextWindow"] != 1000 {
		t.Fatalf("usage=%v", usage)
	}
	idle := e.HandleHostCall(nil, "isIdle", nil)
	if idle["idle"] != true {
		t.Fatalf("idle=%v", idle)
	}
}

func TestSendMessageSteerNotWhileIdleWithoutKick(t *testing.T) {
	dir := t.TempDir()
	sess := session.NewAt(dir, dir, dir)
	e := &Engine{Opts: Options{Session: sess, Cwd: dir}}
	e.setBusy(true)
	got := e.HandleHostCall(nil, "sendMessage", map[string]any{
		"customType": "note", "content": "steer-me", "triggerTurn": false, "deliverAs": "steer",
	})
	if got["ok"] != true {
		t.Fatalf("sendMessage=%v", got)
	}
	steer := e.drainSteer()
	if len(steer) != 1 || steer[0].Content != "steer-me" {
		t.Fatalf("steer=%v", steer)
	}
	e.setBusy(false)
	e.HandleHostCall(nil, "sendMessage", map[string]any{
		"customType": "note", "content": "idle-only", "triggerTurn": false, "deliverAs": "steer",
	})
	if extra := e.drainSteer(); len(extra) != 0 {
		t.Fatalf("idle triggerTurn:false must not steer: %v", extra)
	}
}

func TestAppendEntryAndLabel(t *testing.T) {
	dir := t.TempDir()
	sess := session.NewAt(dir, dir, dir)
	e := &Engine{Opts: Options{Session: sess}}
	got := e.HandleHostCall(nil, "appendEntry", map[string]any{"customType": "card", "data": map[string]any{"n": 1}})
	id, _ := got["id"].(string)
	if id == "" {
		t.Fatalf("appendEntry=%v", got)
	}
	lab := e.HandleHostCall(nil, "setLabel", map[string]any{"entryId": id, "label": "mark"})
	if lab["id"] == nil {
		t.Fatalf("setLabel=%v", lab)
	}
}

func TestAppendEntryEmitsEntryAppended(t *testing.T) {
	dir := t.TempDir()
	sess := session.NewAt(dir, dir, dir)
	e := &Engine{Opts: Options{Session: sess}}
	var got []map[string]any
	e.SetOnSessionEvent(func(v any) {
		if m, ok := v.(map[string]any); ok {
			got = append(got, m)
		}
	})
	res := e.HandleHostCall(nil, "appendEntry", map[string]any{"customType": "card", "data": map[string]any{"n": 1}})
	id, _ := res["id"].(string)
	if id == "" {
		t.Fatalf("appendEntry=%v", res)
	}
	if len(got) != 1 || got[0]["type"] != "entry_appended" {
		t.Fatalf("events=%v", got)
	}
	entry, _ := got[0]["entry"].(*session.Entry)
	if entry == nil || entry.ID != id {
		t.Fatalf("entry=%#v", got[0]["entry"])
	}
}

func TestSessionEventsBufferUntilListener(t *testing.T) {
	e := &Engine{}
	e.emitSession(map[string]any{"type": "entry_appended", "id": "early"})
	var got []any
	e.SetOnSessionEvent(func(v any) { got = append(got, v) })
	if len(got) != 1 {
		t.Fatalf("flushed=%v", got)
	}
	row, _ := got[0].(map[string]any)
	if row["id"] != "early" {
		t.Fatalf("event=%v", row)
	}
}

func TestSetActiveToolsViaHostCall(t *testing.T) {
	e := &Engine{Tools: tools.NewRegistry(
		fnTool{name: "read", desc: "r", schema: objectSchema()},
		fnTool{name: "bash", desc: "b", schema: objectSchema()},
	)}
	got := e.HandleHostCall(nil, "setActiveTools", map[string]any{"names": []any{"read"}})
	active, _ := got["active"].([]string)
	if strings.Join(active, ",") != "read" {
		t.Fatalf("active=%v", got)
	}
}

func TestHostCallHelperProcess(_ *testing.T) {
	if os.Getenv("PIGO_HOSTCALL_EXT") != "1" {
		return
	}
	_ = ext.Serve(ext.Handler{
		Name: "hostcall-ext",
		Tools: []ext.ToolDef{{
			Name: "ping-host", Description: "call host", Schema: map[string]any{"type": "object"},
			Fn: func(_ context.Context, _ map[string]any) (string, bool) {
				usage, err := ext.HostCall("getContextUsage", nil)
				if err != nil {
					return err.Error(), true
				}
				_ = ext.Notify("from-ext", "info")
				return fmt.Sprint(usage["contextWindow"]), false
			},
		}},
	})
	os.Exit(0)
}

func TestHostCallFromExtension(t *testing.T) {
	h, err := ext.Spawn(context.Background(), "hostcall-ext",
		[]string{os.Args[0], "-test.run=^TestHostCallHelperProcess$"},
		ext.Options{Env: []string{"PIGO_HOSTCALL_EXT=1"}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer func() { _ = h.Close() }()
	e := &Engine{Hosts: []*ext.Host{h}, Opts: Options{ContextWindow: 12345}}
	e.bindExtensionHooks()
	var notified string
	h.SetNotify(func(_, text string) { notified = text })
	out, isErr := h.CallTool(context.Background(), "ping-host", map[string]any{})
	if isErr || out != "12345" {
		t.Fatalf("ping-host=%q err=%v", out, isErr)
	}
	if notified != "from-ext" {
		t.Fatalf("notify=%q", notified)
	}
}

func TestHostCallEventsOnSubscribesBus(t *testing.T) {
	e := &Engine{}
	h := &ext.Host{}
	e.HandleHostCall(h, "events.on", map[string]any{"event": "ping"})
	if !h.WantsBus("ping") {
		t.Fatal("expected bus subscription")
	}
}

func TestWantShutdown(t *testing.T) {
	e := &Engine{}
	e.HandleHostCall(nil, "shutdown", nil)
	if !e.WantShutdown() {
		t.Fatal("expected shutdown request")
	}
}

func TestRunPromptIncludesNextTurn(t *testing.T) {
	e := &Engine{}
	e.HandleHostCall(nil, "sendMessage", map[string]any{
		"content": "queued-next", "deliverAs": "nextTurn",
	})
	var seen []ai.Message
	e.Stream = func(ctx context.Context, req ai.Context, opt ai.Options) (*ai.EventStream, error) {
		seen = append([]ai.Message(nil), req.Messages...)
		return textReply("ok")(ctx, req, opt)
	}
	st := e.RunPrompt(context.Background(), nil, "user-now", nil)
	st.Collect()
	if len(seen) < 2 || seen[0].Content != "queued-next" || seen[1].Content != "user-now" {
		t.Fatalf("messages=%v", seen)
	}
	if extra := e.TakeNextTurn(); len(extra) != 0 {
		t.Fatalf("queue should drain: %v", extra)
	}
}

func TestModelProviderSnapshot(t *testing.T) {
	e := &Engine{Provider: "anthropic", Opts: Options{AgentDir: t.TempDir()}}
	got := e.HandleHostCall(nil, "model.getProviderDisplayName", map[string]any{"provider": "anthropic"})
	if fmt.Sprint(got["name"]) == "" {
		t.Fatalf("display name=%v", got)
	}
	st := e.HandleHostCall(nil, "model.getProviderAuthStatus", map[string]any{"provider": "anthropic"})
	if st["ok"] != false {
		t.Fatalf("unauthenticated anthropic should be ok=false: %v", st)
	}
	mode := e.HandleHostCall(nil, "mode", nil)
	if mode["mode"] != "print" {
		t.Fatalf("mode=%v", mode)
	}
}

func TestGetAllToolsHelperProcess(_ *testing.T) {
	if os.Getenv("PIGO_GETALLTOOLS_EXT") == "" {
		return
	}
	schema := map[string]any{"type": "object", "properties": map[string]any{}}
	_ = ext.Serve(ext.Handler{
		Name: "schema",
		Tools: []ext.ToolDef{
			{
				Name: "typed", Description: "typed tool", Schema: schema,
				Exposure: "codemode", Namespace: "docs",
				Annotations:      map[string]any{"readOnlyHint": true},
				ReachesTools:     []string{"plain"},
				PromptGuidelines: []string{"Use typed for structured checks."},
				OutputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"ok": map[string]any{"type": "boolean"},
					},
				},
			},
			{Name: "plain", Description: "plain tool", Schema: schema},
		},
	})
	os.Exit(0)
}

func TestGetAllToolsIncludesBuiltinOutputSchema(t *testing.T) {
	e := &Engine{Tools: tools.NewBuiltins(tools.Options{Cwd: t.TempDir()})}
	bash := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "bash")
	schema, _ := bash["outputSchema"].(map[string]any)
	if schema["type"] != "object" {
		t.Fatalf("bash outputSchema=%#v", bash["outputSchema"])
	}
	props, _ := schema["properties"].(map[string]any)
	if props["exit_code"] == nil || props["output"] == nil {
		t.Fatalf("bash schema=%#v", schema)
	}
}

func TestGetAllToolsOmitsMissingOutputSchema(t *testing.T) {
	e := &Engine{Tools: tools.NewBuiltins(tools.Options{Cwd: t.TempDir()})}
	read := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "read")
	if _, ok := read["outputSchema"]; ok {
		t.Fatalf("read should omit outputSchema: %#v", read)
	}
	if read["name"] != "read" || read["description"] == nil || read["parameters"] == nil {
		t.Fatalf("old fields=%#v", read)
	}
}

func TestGetAllToolsIncludesExtensionOutputSchema(t *testing.T) {
	h, err := ext.Spawn(context.Background(), "schema-ext",
		[]string{os.Args[0], "-test.run=^TestGetAllToolsHelperProcess$"},
		ext.Options{Env: []string{"PIGO_GETALLTOOLS_EXT=1"}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	var ts []tools.Tool
	for _, info := range h.ToolInfos() {
		ts = append(ts, wrapExt(h, info))
	}
	e := &Engine{Hosts: []*ext.Host{h}, Tools: tools.NewRegistry(ts...)}
	typed := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "typed")
	schema, _ := typed["outputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if props["ok"] == nil {
		t.Fatalf("typed outputSchema=%#v", typed["outputSchema"])
	}
	plain := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "plain")
	if _, ok := plain["outputSchema"]; ok {
		t.Fatalf("plain should omit outputSchema: %#v", plain)
	}
}

func TestGetAllToolsIncludesBuiltinMetadata(t *testing.T) {
	e := &Engine{Tools: tools.NewBuiltins(tools.Options{Cwd: t.TempDir()})}
	got := e.HandleHostCall(nil, "getAllTools", nil)
	read := findHostTool(t, got, "read")
	if read["exposure"] != "direct" {
		t.Fatalf("read exposure=%v", read["exposure"])
	}
	guides, _ := read["promptGuidelines"].([]string)
	if len(guides) != 1 || guides[0] != "Use read to examine files instead of cat or sed." {
		t.Fatalf("read guidelines=%#v", read["promptGuidelines"])
	}
	info := sourceInfoOf(t, read)
	if info["path"] != "builtin:read" || info["source"] != "builtin" {
		t.Fatalf("read sourceInfo=%#v", info)
	}
	grep := findHostTool(t, got, "grep")
	if _, ok := grep["promptGuidelines"]; ok {
		t.Fatalf("grep should omit empty guidelines: %#v", grep)
	}
}

func TestGetAllToolsIncludesExtensionMetadata(t *testing.T) {
	h, err := ext.Spawn(context.Background(), "schema-ext",
		[]string{os.Args[0], "-test.run=^TestGetAllToolsHelperProcess$"},
		ext.Options{Env: []string{"PIGO_GETALLTOOLS_EXT=1"}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	t.Cleanup(func() { _ = h.Close() })

	var ts []tools.Tool
	for _, info := range h.ToolInfos() {
		ts = append(ts, wrapExt(h, info))
	}
	e := &Engine{Hosts: []*ext.Host{h}, Tools: tools.NewRegistry(ts...)}
	typed := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "typed")
	if typed["exposure"] != "codemode" || typed["namespace"] != "docs" {
		t.Fatalf("typed metadata=%#v", typed)
	}
	ann, _ := typed["annotations"].(map[string]any)
	if ann["readOnlyHint"] != true {
		t.Fatalf("typed annotations=%#v", typed["annotations"])
	}
	reaches, _ := typed["reachesTools"].([]string)
	if len(reaches) != 1 || reaches[0] != "plain" {
		t.Fatalf("typed reachesTools=%#v", typed["reachesTools"])
	}
	guides, _ := typed["promptGuidelines"].([]string)
	if len(guides) != 1 || guides[0] != "Use typed for structured checks." {
		t.Fatalf("typed guidelines=%#v", typed["promptGuidelines"])
	}
	info := sourceInfoOf(t, typed)
	if info["path"] != "schema-ext" {
		t.Fatalf("typed sourceInfo=%#v", info)
	}
	plain := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "plain")
	if _, ok := plain["namespace"]; ok {
		t.Fatalf("plain should omit namespace: %#v", plain)
	}
	if _, ok := plain["annotations"]; ok {
		t.Fatalf("plain should omit annotations: %#v", plain)
	}
	if _, ok := plain["reachesTools"]; ok {
		t.Fatalf("plain should omit reachesTools: %#v", plain)
	}
}

func TestGetAllToolsIncludesMCPMetadata(t *testing.T) {
	srv := httptest.NewServer(outputSchemaMCPServer())
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: srv.URL, Enabled: true, Exposure: "direct"},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)
	waitServer(t, mgr, "docs")

	off := false
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewRegistry(),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
	}
	e.installMCPTools()

	search := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "mcp__docs__search")
	if search["exposure"] != "direct" || search["namespace"] != "mcp__docs" {
		t.Fatalf("mcp metadata=%#v", search)
	}
	ann, _ := search["annotations"].(map[string]any)
	if ann["readOnlyHint"] != true {
		t.Fatalf("mcp annotations=%#v", search["annotations"])
	}
	info := sourceInfoOf(t, search)
	if info["path"] != "builtin:mcp" || info["source"] != "builtin" {
		t.Fatalf("mcp sourceInfo=%#v", info)
	}
	ping := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "mcp__docs__ping")
	if _, ok := ping["annotations"]; ok {
		t.Fatalf("ping should omit annotations: %#v", ping)
	}
}

func TestGetAllToolsIncludesMCPResourceMetadata(t *testing.T) {
	srv := httptest.NewServer(resourceHTTPServer())
	t.Cleanup(srv.Close)
	e := engineWithMCP(t, []mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: srv.URL, Enabled: true, Exposure: "direct"},
	}})
	waitServer(t, e.mcp, "docs")
	e.installMCPTools()

	got := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), mcp.ToolReadResource)
	ann, _ := got["annotations"].(map[string]any)
	if ann["readOnlyHint"] != true {
		t.Fatalf("resource annotations=%#v", got["annotations"])
	}
	info := sourceInfoOf(t, got)
	if info["path"] != "builtin:mcp" {
		t.Fatalf("resource sourceInfo=%#v", info)
	}
}

func sourceInfoOf(t *testing.T, item map[string]any) map[string]any {
	t.Helper()
	info, _ := item["sourceInfo"].(map[string]any)
	if info == nil {
		t.Fatalf("missing sourceInfo: %#v", item)
	}
	return info
}

func TestGetAllToolsIncludesMCPOutputSchema(t *testing.T) {
	srv := httptest.NewServer(outputSchemaMCPServer())
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: srv.URL, Enabled: true, Exposure: "direct"},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)
	waitServer(t, mgr, "docs")

	off := false
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewRegistry(),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
	}
	e.installMCPTools()

	search := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "mcp__docs__search")
	schema, _ := search["outputSchema"].(map[string]any)
	props, _ := schema["properties"].(map[string]any)
	if props["hits"] == nil {
		t.Fatalf("mcp outputSchema=%#v", search["outputSchema"])
	}
	ping := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), "mcp__docs__ping")
	if _, ok := ping["outputSchema"]; ok {
		t.Fatalf("ping should omit outputSchema: %#v", ping)
	}
}

func TestGetAllToolsIncludesMCPResourceOutputSchema(t *testing.T) {
	srv := httptest.NewServer(resourceHTTPServer())
	t.Cleanup(srv.Close)
	e := engineWithMCP(t, []mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: srv.URL, Enabled: true, Exposure: "direct"},
	}})
	waitServer(t, e.mcp, "docs")
	e.installMCPTools()

	got := findHostTool(t, e.HandleHostCall(nil, "getAllTools", nil), mcp.ToolReadResource)
	schema, _ := got["outputSchema"].(map[string]any)
	if schema["type"] != "object" {
		t.Fatalf("resource outputSchema=%#v", got["outputSchema"])
	}
}

func TestGetAllToolsHostResultKeepsOldFields(t *testing.T) {
	e := &Engine{Tools: tools.NewBuiltins(tools.Options{Cwd: t.TempDir()})}
	var buf bytes.Buffer
	if err := protocol.WriteMessage(&buf, protocol.Message{
		Type: protocol.TypeHostResult, ID: "h1",
		Args: e.HandleHostCall(nil, "getAllTools", nil),
	}); err != nil {
		t.Fatal(err)
	}
	msg, err := protocol.ReadMessage(&buf)
	if err != nil {
		t.Fatal(err)
	}
	read := findSerializedHostTool(t, msg.Args, "read")
	if _, ok := read["outputSchema"]; ok {
		t.Fatalf("serialized read leaked outputSchema: %#v", read)
	}
	if read["name"] != "read" || read["description"] == nil || read["parameters"] == nil {
		t.Fatalf("serialized old fields=%#v", read)
	}
	bash := findSerializedHostTool(t, msg.Args, "bash")
	if bash["outputSchema"] == nil {
		t.Fatalf("serialized bash missing outputSchema: %#v", bash)
	}
}

func TestGetAllToolsDoesNotChangeActiveTools(t *testing.T) {
	e := &Engine{Tools: tools.NewBuiltins(tools.Options{Cwd: t.TempDir()})}
	e.installActiveTools([]string{"read"})
	before := e.HandleHostCall(nil, "getActiveTools", nil)
	listed := e.HandleHostCall(nil, "getAllTools", nil)
	after := e.HandleHostCall(nil, "getActiveTools", nil)
	if fmt.Sprint(before["names"]) != fmt.Sprint(after["names"]) {
		t.Fatalf("active changed: before=%v after=%v", before["names"], after["names"])
	}
	if fmt.Sprint(after["names"]) != "[read]" {
		t.Fatalf("active=%v", after["names"])
	}
	findHostTool(t, listed, "bash")
	findHostTool(t, listed, "read")
}

func findHostTool(t *testing.T, got map[string]any, name string) map[string]any {
	t.Helper()
	list, _ := got["tools"].([]map[string]any)
	for _, item := range list {
		if item["name"] == name {
			return item
		}
	}
	t.Fatalf("missing %s in %#v", name, got["tools"])
	return nil
}

func findSerializedHostTool(t *testing.T, args map[string]any, name string) map[string]any {
	t.Helper()
	list, _ := args["tools"].([]any)
	for _, raw := range list {
		item, _ := raw.(map[string]any)
		if item["name"] == name {
			return item
		}
	}
	t.Fatalf("missing serialized %s in %#v", name, args["tools"])
	return nil
}

func outputSchemaMCPServer() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "docs", Version: "0"}, nil)
	server.AddTool(&sdkmcp.Tool{
		Name: "search", Description: "Search the docs.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{
			"query": map[string]any{"type": "string"},
		}},
		OutputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"hits": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			},
			"required": []any{"hits"},
		},
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "hits"}}}, nil
	})
	server.AddTool(&sdkmcp.Tool{
		Name: "ping", Description: "ping",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "pong"}}}, nil
	})
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func TestHostCallHidesAPIKeys(t *testing.T) {
	dir := t.TempDir()
	if err := auth.SetAPIKey(dir, "anthropic", "sk-secret-host"); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Provider: "anthropic", Opts: Options{AgentDir: dir}}
	for _, name := range []string{"model.getApiKeyForProvider", "model.getApiKeyAndHeaders", "model.getProviderAuth"} {
		got := e.HandleHostCall(nil, name, map[string]any{"provider": "anthropic"})
		if fmt.Sprint(got["error"]) == "" {
			t.Fatalf("%s should error: %v", name, got)
		}
		raw := fmt.Sprint(got)
		if strings.Contains(raw, "sk-secret-host") {
			t.Fatalf("%s leaked key: %v", name, got)
		}
	}
}
