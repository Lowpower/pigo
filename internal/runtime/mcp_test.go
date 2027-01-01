package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/prompt"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestOldSessionAppendsMCPSection(t *testing.T) {
	cwd := t.TempDir()
	agent := t.TempDir()
	sess := session.New(cwd, agent)
	off := false
	e := &Engine{
		Tools: tools.NewRegistry(),
		Opts:  Options{Session: sess, Cwd: cwd, AgentDir: agent, Config: config.Config{CompactionOn: &off}},
		mcp:   mcp.New(nil, cwd),
	}
	if !strings.Contains(e.syncSystem(""), "You are an expert coding assistant") {
		t.Fatal("missing preamble")
	}
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	opened, err := session.Open(sess.File())
	if err != nil {
		t.Fatalf("old session: %v", err)
	}
	if strings.Contains(session.ReplaySystem(opened.GetBranch("")).Prompt, "called from codemode") {
		t.Fatal("old session already had an mcp section")
	}

	e.mcp = mcp.New([]mcp.Server{{
		Name:   "github",
		Config: mcp.Config{Enabled: true, Description: "Search code.", Command: "unused"},
	}}, cwd)
	afterPrompt := e.syncSystem("")
	if !strings.Contains(afterPrompt, "github: called from codemode scripts. Search code.") {
		t.Fatalf("prompt=%s", afterPrompt)
	}
	after, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(after, before) {
		t.Fatal("session file was rewritten")
	}
	if bytes.Count(after, []byte(`"mcp_servers"`)) != 1 {
		t.Fatalf("mcp section writes=%d\n%s", bytes.Count(after, []byte(`"mcp_servers"`)), after)
	}
	replay := session.ReplaySystem(sess.GetBranch(""))
	if replay.Sections[prompt.SectionMCPServers] == "" || replay.Sections[prompt.SectionPreamble] == "" {
		t.Fatalf("sections=%v", replay.Sections)
	}
}

func TestNoMCPHidesServersFromTheModel(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	body := `{"mcpServers":{"demo":{"command":"missing-mcp-server","exposure":"direct"}}}`
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := New(context.Background(), Options{
		AgentDir:     agent,
		Cwd:          cwd,
		NoExtensions: true,
		NoSkills:     true,
		NoPromptTpls: true,
		NoThemes:     true,
		NoMCP:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	if len(e.MCPStatuses()) != 0 {
		t.Fatalf("statuses=%+v", e.MCPStatuses())
	}
	for _, tool := range e.Tools.List() {
		if strings.HasPrefix(tool.Name(), "mcp__") {
			t.Fatalf("model can see %s", tool.Name())
		}
	}
}

func TestCodemodeServerDoesNotDelayPrompt(t *testing.T) {
	srv := httptest.NewServer(delayMCPServer(2 * time.Second))
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name:   "slow",
		Config: mcp.Config{URL: srv.URL, Enabled: true},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)

	off := false
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewRegistry(),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
		Stream: func(context.Context, ai.Context, ai.Options) (*ai.EventStream, error) {
			return nil, fmt.Errorf("provider down")
		},
	}
	wireQueues(e)
	start := time.Now()
	_ = e.RunPrompt(context.Background(), nil, "hi", nil).Collect()
	if time.Since(start) > 500*time.Millisecond {
		t.Fatalf("codemode server delayed the prompt by %s", time.Since(start))
	}
}

func TestMCPStructuredContentAndDirectWait(t *testing.T) {
	srv := httptest.NewServer(boxMCPServer(250 * time.Millisecond))
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name: "web",
		Config: mcp.Config{
			URL: srv.URL, Enabled: true, Exposure: "direct", Description: "box",
		},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)

	off := false
	var saw time.Time
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewRegistry(),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
		Stream: func(context.Context, ai.Context, ai.Options) (*ai.EventStream, error) {
			saw = time.Now()
			return nil, fmt.Errorf("provider down")
		},
	}
	wireQueues(e)
	start := time.Now()
	_ = e.RunPrompt(context.Background(), nil, "hi", nil).Collect()
	if saw.IsZero() {
		t.Fatal("provider was not called")
	}
	if saw.Sub(start) < 150*time.Millisecond {
		t.Fatalf("direct server did not delay the prompt: %s", saw.Sub(start))
	}
	box := &ext.ToolResult{}
	text, isErr, _ := e.runRegisteredTool(ext.WithOutcome(context.Background(), box), "mcp__web__box", map[string]any{"mode": "array"})
	if isErr || text != "ok" {
		t.Fatalf("text=%q err=%v", text, isErr)
	}
	if string(box.Structured) != `["a",1]` && string(box.Structured) != `["a",1.0]` {
		t.Fatalf("structured=%s", box.Structured)
	}
	nullBox := &ext.ToolResult{}
	text, isErr, _ = e.runRegisteredTool(ext.WithOutcome(context.Background(), nullBox), "mcp__web__box", map[string]any{"mode": "null"})
	if isErr || string(nullBox.Structured) != "null" {
		t.Fatalf("text=%q structured=%s err=%v", text, nullBox.Structured, isErr)
	}
	infos := e.ToolsInNamespace("web")
	var sawBox bool
	for _, info := range infos {
		if info.Name == "mcp__web__box" && info.Namespace == "mcp__web" {
			sawBox = true
		}
	}
	if !sawBox {
		t.Fatalf("namespace=%+v", infos)
	}
	if _, ok := e.LookupTool("mcp__web__box"); !ok {
		t.Fatal("lookup missed the tool")
	}
}

func TestScriptEnvNamespacesIncludeMCP(t *testing.T) {
	srv := httptest.NewServer(boxMCPServer(0))
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name: "web",
		Config: mcp.Config{
			URL: srv.URL, Enabled: true, Exposure: "codemode", Description: "box tools",
		},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)
	waitServer(t, mgr, "web")

	off := false
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewRegistry(),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
	}
	e.installMCPTools()
	env := e.scriptEnv()
	var found bool
	for _, ns := range env.Namespaces {
		if ns.Name == "mcp__web" && ns.Description == "box tools" {
			found = true
		}
	}
	if !found {
		t.Fatalf("namespaces=%+v", env.Namespaces)
	}
	res, err := codescript.Run(context.Background(), `return await api("web")`, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Value, "tools.mcp__web__") {
		t.Fatalf("api=%q", res.Value)
	}
}

func TestLateDirectToolsFollowToolsFlag(t *testing.T) {
	srv := httptest.NewServer(boxMCPServer(0))
	t.Cleanup(srv.Close)
	mgr := mcp.New([]mcp.Server{{
		Name: "one",
		Config: mcp.Config{
			URL: srv.URL, Enabled: true, Exposure: "direct",
		},
	}}, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)
	if err := mgr.WaitDirect(context.Background()); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		mcp:   mgr,
		Tools: tools.NewBuiltins(tools.Options{}),
		Opts:  Options{ToolAllow: []string{"read", "mcp__one__*"}},
	}
	e.installActiveTools(e.selectedActiveNames())
	e.installMCPTools()
	if strings.Join(enabledNames(e), ",") != "read,mcp__one__box,mcp__one__ping" {
		t.Fatalf("enabled=%v", enabledNames(e))
	}

	kept := &Engine{
		mcp:   mgr,
		Tools: tools.NewBuiltins(tools.Options{}),
		Opts:  Options{ToolAllow: []string{"read"}},
	}
	kept.installActiveTools(kept.selectedActiveNames())
	kept.installMCPTools()
	if strings.Join(enabledNames(kept), ",") != "read,mcp__one__box,mcp__one__ping" {
		t.Fatalf("kept=%v", enabledNames(kept))
	}
}

func delayMCPServer(delay time.Duration) http.Handler {
	return newRuntimeMCPServer(delay, false)
}

func boxMCPServer(delay time.Duration) http.Handler {
	return newRuntimeMCPServer(delay, true)
}

func newRuntimeMCPServer(delay time.Duration, withBox bool) http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "0"}, nil)
	server.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if delay > 0 && (method == "initialize" || method == "server/discover") {
				timer := time.NewTimer(delay)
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
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"mode": map[string]any{"type": "string"},
	}}
	server.AddTool(&sdkmcp.Tool{Name: "ping", Description: "ping", InputSchema: schema}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "pong"}}}, nil
	})
	if withBox {
		server.AddTool(&sdkmcp.Tool{Name: "box", Description: "structured", InputSchema: schema}, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			var args struct {
				Mode string `json:"mode"`
			}
			if req != nil && req.Params != nil {
				_ = json.Unmarshal(req.Params.Arguments, &args)
			}
			res := &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "ok"}}}
			switch args.Mode {
			case "array":
				res.StructuredContent = []any{"a", 1}
			case "null":
				res.StructuredContent = json.RawMessage("null")
			}
			return res, nil
		})
	}
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func pendingHas(e *Engine, name string) bool {
	for _, ns := range e.PendingNamespaces() {
		if ns.Name == name {
			return true
		}
	}
	return false
}

func startEngineWithMCP(t *testing.T, body string) *Engine {
	t.Helper()
	agent := t.TempDir()
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := New(context.Background(), Options{
		AgentDir:     agent,
		Cwd:          cwd,
		Offline:      true,
		NoExtensions: true,
		NoSkills:     true,
		NoPromptTpls: true,
		NoThemes:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

func TestConnectingCodemodeMCPRegistersPendingNamespace(t *testing.T) {
	srv := httptest.NewServer(delayMCPServer(1500 * time.Millisecond))
	t.Cleanup(srv.Close)
	e := startEngineWithMCP(t, fmt.Sprintf(`{"mcpServers":{"slow":{"url":%q,"exposure":"codemode"}}}`, srv.URL))
	if !pendingHas(e, "mcp__slow") {
		t.Fatalf("pending=%v statuses=%+v", e.PendingNamespaces(), e.MCPStatuses())
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := e.WaitPendingNamespace(waitCtx, "mcp__slow"); err != nil {
		t.Fatal(err)
	}
	if pendingHas(e, "mcp__slow") {
		t.Fatal("namespace stayed pending after connect")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !e.Tools.Has("mcp__slow__ping") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !e.Tools.Has("mcp__slow__ping") {
		t.Fatal("tools were not installed before settle")
	}
}

func TestConnectingDirectMCPDoesNotRegisterPendingNamespace(t *testing.T) {
	srv := httptest.NewServer(delayMCPServer(1500 * time.Millisecond))
	t.Cleanup(srv.Close)
	e := startEngineWithMCP(t, fmt.Sprintf(`{"mcpServers":{"web":{"url":%q,"exposure":"direct"}}}`, srv.URL))
	if pendingHas(e, "mcp__web") {
		t.Fatalf("direct server registered pending=%v", e.PendingNamespaces())
	}
	if err := e.mcp.WaitDirect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pendingHas(e, "mcp__web") {
		t.Fatal("direct server stayed pending after connect")
	}
}

func TestFailedMCPSettlesPendingNamespaceWithError(t *testing.T) {
	e := startEngineWithMCP(t, `{"mcpServers":{"dead":{"url":"http://127.0.0.1:1","exposure":"codemode","timeout":1}}}`)
	waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := e.WaitPendingNamespace(waitCtx, "mcp__dead")
	if pendingHas(e, "mcp__dead") {
		t.Fatalf("failed server stayed pending=%v", e.PendingNamespaces())
	}
	var failed mcp.Status
	for _, st := range e.MCPStatuses() {
		if st.Name == "dead" {
			failed = st
		}
	}
	if failed.Status != "failed" || failed.Err == "" {
		t.Fatalf("status=%+v", failed)
	}
	if err == nil || err.Error() != failed.Err {
		t.Fatalf("wait err=%v status=%+v", err, failed)
	}
}

func TestReconnectWithoutToolsRegistersPendingNamespace(t *testing.T) {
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
	for pendingHas(e, "mcp__slow") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if pendingHas(e, "mcp__slow") {
		t.Fatal("first connect left namespace pending")
	}

	delay.Store(int64(1500 * time.Millisecond))
	if err := e.ReconnectMCP("slow"); err != nil {
		t.Fatal(err)
	}
	if !pendingHas(e, "mcp__slow") {
		t.Fatalf("reconnect without tools pending=%v statuses=%+v", e.PendingNamespaces(), e.MCPStatuses())
	}
	if err := e.WaitPendingNamespace(waitCtx, "mcp__slow"); err != nil {
		t.Fatal(err)
	}
	if pendingHas(e, "mcp__slow") {
		t.Fatal("reconnect left namespace pending")
	}
}
