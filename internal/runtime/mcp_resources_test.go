package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestResourceToolsFollowServerExposure(t *testing.T) {
	ctx := context.Background()
	directSrv := httptest.NewServer(resourceHTTPServer())
	t.Cleanup(directSrv.Close)
	hiddenSrv := httptest.NewServer(resourceHTTPServer())
	t.Cleanup(hiddenSrv.Close)

	hidden := engineWithMCP(t, []mcp.Server{{
		Name:   "secret",
		Config: mcp.Config{URL: hiddenSrv.URL, Enabled: true, Exposure: "hidden"},
	}})
	waitServer(t, hidden.mcp, "secret")
	hidden.installMCPTools()
	if hidden.Tools.Has(mcp.ToolListResources) {
		t.Fatal("hidden server registered resource tools")
	}

	code := engineWithMCP(t, []mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: directSrv.URL, Enabled: true, Exposure: "codemode"},
	}})
	waitServer(t, code.mcp, "docs")
	code.installMCPTools()
	if !code.Tools.Has(mcp.ToolReadResource) {
		t.Fatal("codemode server did not register resource tools")
	}
	if code.exposureOf(mcp.ToolListResources) != "deferred" {
		t.Fatalf("exposure=%s", code.exposureOf(mcp.ToolListResources))
	}
	for _, tool := range code.providerTools() {
		if mcp.IsResourceTool(tool.Name) {
			t.Fatalf("deferred tool is model-facing: %s", tool.Name)
		}
	}
	script, err := codescript.Run(ctx, `const r = await tools.list_mcp_resources({}); return r.resources[0].uri`, code.scriptEnv())
	if err != nil {
		t.Fatal(err)
	}
	if script.Value != "file:///note.txt" {
		t.Fatalf("script=%q", script.Value)
	}
	_, err = codescript.Run(ctx, `await tools.read_mcp_resource({server:"missing", uri:"file:///note.txt"})`, code.scriptEnv())
	if err == nil || !strings.Contains(err.Error(), "has no resources") {
		t.Fatalf("err=%v", err)
	}

	direct := engineWithMCP(t, []mcp.Server{{
		Name:   "docs",
		Config: mcp.Config{URL: directSrv.URL, Enabled: true, Exposure: "direct"},
	}})
	direct.installActiveTools(nil)
	waitServer(t, direct.mcp, "docs")
	direct.installMCPTools()
	if direct.exposureOf(mcp.ToolReadResource) != "direct" {
		t.Fatalf("exposure=%s", direct.exposureOf(mcp.ToolReadResource))
	}
	var saw bool
	for _, name := range direct.modelFacingNames() {
		if name == mcp.ToolReadResource {
			saw = true
		}
	}
	if !saw {
		t.Fatalf("model tools=%v", direct.modelFacingNames())
	}
}

func engineWithMCP(t *testing.T, servers []mcp.Server) *Engine {
	t.Helper()
	off := false
	mgr := mcp.New(servers, t.TempDir())
	mgr.Start(context.Background())
	t.Cleanup(mgr.Close)
	return &Engine{
		mcp:   mgr,
		Tools: tools.NewRegistry(),
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{CompactionOn: &off}},
	}
}

func waitServer(t *testing.T, m *mcp.Manager, name string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		for _, st := range m.Statuses() {
			if st.Name == name && st.Status == "ready" {
				return
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("statuses=%+v", m.Statuses())
}

func resourceHTTPServer() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "docs", Version: "0"}, &sdkmcp.ServerOptions{
		Capabilities: &sdkmcp.ServerCapabilities{Resources: &sdkmcp.ResourceCapabilities{}},
	})
	server.AddResource(&sdkmcp.Resource{URI: "file:///note.txt", Name: "note", MIMEType: "text/plain"}, func(context.Context, *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{{
			URI: "file:///note.txt", MIMEType: "text/plain", Text: "note",
		}}}, nil
	})
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}
