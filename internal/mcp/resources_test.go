package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestWidestResourceExposure(t *testing.T) {
	got, ok := WidestResourceExposure([]Status{
		{Name: "hidden", Exposure: "hidden", HasResources: true, Status: "ready"},
		{Name: "late", Exposure: "deferred", HasResources: true, Status: "ready"},
		{Name: "code", Exposure: "codemode", HasResources: true, Status: "ready"},
		{Name: "off", Exposure: "direct", HasResources: true, Status: "disabled"},
	})
	if !ok || got != "codemode" || ResourceToolExposure(got) != "deferred" {
		t.Fatalf("exposure=%q ok=%v tool=%q", got, ok, ResourceToolExposure(got))
	}
	got, ok = WidestResourceExposure([]Status{
		{Name: "code", Exposure: "codemode", HasResources: true, Status: "ready"},
		{Name: "direct", Exposure: "direct", HasResources: true, Status: "ready"},
	})
	if !ok || got != "direct" || ResourceToolExposure(got) != "direct" {
		t.Fatalf("direct exposure=%q ok=%v", got, ok)
	}
	got, ok = WidestResourceExposure([]Status{
		{Name: "model", Exposure: "model-only", HasResources: true, Status: "ready"},
		{Name: "code", Exposure: "codemode", HasResources: true, Status: "ready"},
	})
	if !ok || got != "model-only" || ResourceToolExposure(got) != "model-only" {
		t.Fatalf("model-only exposure=%q ok=%v", got, ok)
	}
	if _, ok := WidestResourceExposure([]Status{{Name: "hidden", Exposure: "hidden", HasResources: true, Status: "ready"}}); ok {
		t.Fatal("hidden server should not publish resource tools")
	}
}

func TestResourceToolsListFilterPageAndRead(t *testing.T) {
	ctx := context.Background()
	var lists atomic.Int32
	srv := httptest.NewServer(newResourceHandler(&lists))
	t.Cleanup(srv.Close)
	empty := httptest.NewServer(newPlainHandler())
	t.Cleanup(empty.Close)
	mgr := New([]Server{
		{Name: "zeta", Config: Config{URL: srv.URL, Enabled: true, Exposure: "codemode"}},
		{Name: "alpha", Config: Config{URL: empty.URL, Enabled: true, Exposure: "direct"}},
	}, t.TempDir())
	mgr.Start(ctx)
	t.Cleanup(mgr.Close)
	if err := mgr.WaitDirect(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, mgr, "zeta")
	if lists.Load() != 0 {
		t.Fatalf("resources/list during connect = %d", lists.Load())
	}

	page, err := mgr.ListResources(ctx, map[string]any{"server": "zeta"})
	if err != nil {
		t.Fatal(err)
	}
	body := decodeObject(t, page.Script)
	if body["server"] != "zeta" {
		t.Fatalf("server=%v", body["server"])
	}
	if _, ok := body["resources"]; !ok {
		t.Fatalf("page=%s", page.Script)
	}
	cursor, _ := body["nextCursor"].(string)
	if cursor == "" {
		t.Fatal("missing nextCursor")
	}
	firstCursor := cursor
	var paged []string
	paged = append(paged, resourceURIs(t, page.Script)...)
	for pages := 0; cursor != "" && pages < 20; pages++ {
		next, err := mgr.ListResources(ctx, map[string]any{"server": "zeta", "cursor": cursor})
		if err != nil {
			t.Fatal(err)
		}
		paged = append(paged, resourceURIs(t, next.Script)...)
		cursor, _ = decodeObject(t, next.Script)["nextCursor"].(string)
	}
	if cursor != "" {
		t.Fatal("cursor did not end")
	}

	all, err := mgr.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	gotURIs := resourceURIs(t, all.Script)
	want := "file:///big.txt,file:///blob.bin,file:///data.json,file:///empty,file:///many,file:///ok.txt,file:///pic.png,file:///second.txt"
	var listed map[string]any
	for _, item := range objectList(t, decodeObject(t, all.Script)["resources"]) {
		if item["uri"] == "file:///ok.txt" {
			listed = item
		}
	}
	if listed == nil {
		t.Fatal("missing ok.txt")
	}
	if _, ok := listed["icons"]; ok {
		t.Fatalf("icons leaked: %#v", listed)
	}
	if _, ok := listed["_meta"]; ok {
		t.Fatalf("_meta leaked: %#v", listed)
	}
	if listed["server"] != "zeta" || listed["name"] != "ok" {
		t.Fatalf("listed=%#v", listed)
	}
	if strings.Join(gotURIs, ",") != want {
		t.Fatalf("uris=%v", gotURIs)
	}
	if strings.Join(paged, ",") != want {
		t.Fatalf("paged=%v", paged)
	}
	if _, err := mgr.ListResources(ctx, map[string]any{"cursor": firstCursor}); err == nil || !strings.Contains(err.Error(), "cursor can only be used when a server is specified") {
		t.Fatalf("cursor err=%v", err)
	}
	if _, err := mgr.ListResources(ctx, map[string]any{"server": "alpha"}); err == nil || !strings.Contains(err.Error(), `MCP server "alpha" has no resources. Servers with resources: zeta`) {
		t.Fatalf("alpha err=%v", err)
	}

	templates, err := mgr.ListResourceTemplates(ctx, map[string]any{"server": "zeta"})
	if err != nil {
		t.Fatal(err)
	}
	tpl := objectList(t, decodeObject(t, templates.Script)["resourceTemplates"])
	if len(tpl) != 1 || tpl[0]["uriTemplate"] != "file:///{path}.txt" {
		t.Fatalf("templates=%v", tpl)
	}

	text, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///ok.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if text.Text != "hello" {
		t.Fatalf("text=%q", text.Text)
	}
	contents := objectList(t, decodeObject(t, text.Script)["contents"])
	if len(contents) != 1 || contents[0]["text"] != "hello" {
		t.Fatalf("script=%s", text.Script)
	}

	binRes, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///blob.bin"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(binRes.Text, "saved to ") || !strings.Contains(binRes.Text, "application/octet-stream, 4B") {
		t.Fatalf("binary text=%q", binRes.Text)
	}
	path := savedPath(t, binRes.Text)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode=%o", info.Mode().Perm())
	}
	if !strings.HasSuffix(path, ".bin") {
		t.Fatalf("path=%s", path)
	}
	blob := objectList(t, decodeObject(t, binRes.Script)["contents"])
	if blob[0]["blob"] == "" {
		t.Fatalf("script blob=%s", binRes.Script)
	}

	img, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///pic.png"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(img.Text, `"type":"image"`) || !strings.Contains(img.Text, `"mimeType":"image/png"`) {
		t.Fatalf("image=%s", img.Text)
	}

	jsonRes, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///data.json"})
	if err != nil {
		t.Fatal(err)
	}
	if jsonRes.Text != `{"a":1}` {
		t.Fatalf("json blob=%q", jsonRes.Text)
	}

	emptyRes, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///empty"})
	if err != nil {
		t.Fatal(err)
	}
	if emptyRes.Text != "Resource file:///empty is empty." {
		t.Fatalf("empty=%q", emptyRes.Text)
	}

	multi, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///many"})
	if err != nil {
		t.Fatal(err)
	}
	if multi.Text != "file:///many/a.txt:\na\nfile:///many/b.txt:\nb" {
		t.Fatalf("multi=%q", multi.Text)
	}

	big, err := mgr.ReadResource(ctx, map[string]any{"server": "zeta", "uri": "file:///big.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(big.Text, "chars truncated") || !strings.Contains(big.Text, "Full output:") {
		t.Fatalf("truncated=%q", big.Text)
	}
	full, err := os.ReadFile(savedPath(t, big.Text))
	if err != nil {
		t.Fatal(err)
	}
	if len(full) < mcpOutputMaxBytes {
		t.Fatalf("full output=%d", len(full))
	}
	scriptText, _ := objectList(t, decodeObject(t, big.Script)["contents"])[0]["text"].(string)
	if len(scriptText) != len(full) {
		t.Fatalf("script=%d file=%d", len(scriptText), len(full))
	}

	_, err = mgr.ReadResource(ctx, map[string]any{"server": "nope", "uri": "file:///ok.txt"})
	if err == nil || !strings.Contains(err.Error(), `MCP server "nope" has no resources`) {
		t.Fatalf("missing=%v", err)
	}
}

func TestListAllReportsServerErrors(t *testing.T) {
	ctx := context.Background()
	okSrv := httptest.NewServer(newPlainResourceHandler())
	t.Cleanup(okSrv.Close)
	badSrv := httptest.NewServer(newFailingListHandler())
	t.Cleanup(badSrv.Close)
	mgr := New([]Server{
		{Name: "zeta", Config: Config{URL: badSrv.URL, Enabled: true, Exposure: "direct"}},
		{Name: "alpha", Config: Config{URL: okSrv.URL, Enabled: true, Exposure: "codemode"}},
	}, t.TempDir())
	mgr.Start(ctx)
	t.Cleanup(mgr.Close)
	if err := mgr.WaitDirect(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, mgr, "alpha")
	waitReady(t, mgr, "zeta")
	got, err := mgr.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := decodeObject(t, got.Script)
	uris := resourceURIs(t, got.Script)
	if len(uris) != 1 || uris[0] != "file:///doc.txt" {
		t.Fatalf("uris=%v", uris)
	}
	errs, _ := body["errors"].([]any)
	if len(errs) != 1 {
		t.Fatalf("errors=%s", got.Script)
	}
	row, _ := errs[0].(map[string]any)
	if row["server"] != "zeta" || row["error"] == "" {
		t.Fatalf("error row=%v", row)
	}
}

func TestTemplateMethodNotFoundIsEmpty(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(newTemplateMissingHandler())
	t.Cleanup(srv.Close)
	mgr := New([]Server{{Name: "docs", Config: Config{URL: srv.URL, Enabled: true, Exposure: "direct"}}}, t.TempDir())
	mgr.Start(ctx)
	t.Cleanup(mgr.Close)
	if err := mgr.WaitDirect(ctx); err != nil {
		t.Fatal(err)
	}
	waitReady(t, mgr, "docs")
	got, err := mgr.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := decodeObject(t, got.Script)
	if objectList(t, body["resourceTemplates"]) == nil {
		t.Fatal("missing resourceTemplates")
	}
	if len(objectList(t, body["resourceTemplates"])) != 0 {
		t.Fatalf("templates=%s", got.Script)
	}
	if _, ok := body["errors"]; ok {
		t.Fatalf("errors=%s", got.Script)
	}
}

func TestListAllWaitsForConnectingServer(t *testing.T) {
	ctx := context.Background()
	release := make(chan struct{})
	srv := httptest.NewServer(newBlockedResourceHandler(release))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	mgr := New([]Server{{Name: "slow", Config: Config{URL: srv.URL, Enabled: true, Exposure: "codemode"}}}, t.TempDir())
	mgr.Start(ctx)
	t.Cleanup(mgr.Close)
	done := make(chan error, 1)
	go func() {
		_, err := mgr.ListResources(ctx, nil)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("list returned before connect: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("list did not finish after connect")
	}
}

func waitReady(t *testing.T, m *Manager, name string) {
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

func decodeObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("json %s: %v", raw, err)
	}
	return body
}

func objectList(t *testing.T, v any) []map[string]any {
	t.Helper()
	items, ok := v.([]any)
	if !ok {
		t.Fatalf("list=%T %v", v, v)
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		obj, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("item=%T", item)
		}
		out = append(out, obj)
	}
	return out
}

func resourceURIs(t *testing.T, raw json.RawMessage) []string {
	t.Helper()
	var uris []string
	for _, item := range objectList(t, decodeObject(t, raw)["resources"]) {
		uri, _ := item["uri"].(string)
		uris = append(uris, uri)
	}
	return uris
}

func savedPath(t *testing.T, text string) string {
	t.Helper()
	const marker = "saved to "
	i := strings.LastIndex(text, marker)
	if i < 0 {
		const full = "Full output: "
		i = strings.LastIndex(text, full)
		if i < 0 {
			t.Fatalf("no path in %q", text)
		}
		rest := strings.TrimSpace(text[i+len(full):])
		if cut := strings.IndexByte(rest, ' '); cut >= 0 {
			rest = rest[:cut]
		}
		return rest
	}
	rest := text[i+len(marker):]
	if cut := strings.IndexByte(rest, ']'); cut >= 0 {
		rest = rest[:cut]
	}
	return strings.TrimSpace(rest)
}

func newResourceHandler(lists *atomic.Int32) http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "resources", Version: "0"}, &sdkmcp.ServerOptions{
		Capabilities: &sdkmcp.ServerCapabilities{Resources: &sdkmcp.ResourceCapabilities{}},
		PageSize:     1,
	})
	server.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if method == "resources/list" {
				lists.Add(1)
			}
			return next(ctx, method, req)
		}
	})
	add := func(r *sdkmcp.Resource) {
		server.AddResource(r, resourceRead)
	}
	add(&sdkmcp.Resource{
		URI: "file:///ok.txt", Name: "ok", MIMEType: "text/plain", Description: "hello",
		Icons: []sdkmcp.Icon{{Source: "file:///icon.png"}}, Meta: sdkmcp.Meta{"secret": "x"},
	})
	add(&sdkmcp.Resource{URI: "ui://widget", Name: "widget", MIMEType: "text/html"})
	add(&sdkmcp.Resource{URI: "file:///app.html", Name: "app", MIMEType: "text/html;profile=mcp-app"})
	add(&sdkmcp.Resource{URI: "file:///blob.bin", Name: "blob", MIMEType: "application/octet-stream"})
	add(&sdkmcp.Resource{URI: "file:///pic.png", Name: "pic", MIMEType: "image/png"})
	add(&sdkmcp.Resource{URI: "file:///data.json", Name: "data", MIMEType: "application/json"})
	add(&sdkmcp.Resource{URI: "file:///empty", Name: "empty"})
	add(&sdkmcp.Resource{URI: "file:///many", Name: "many"})
	add(&sdkmcp.Resource{URI: "file:///big.txt", Name: "big", MIMEType: "text/plain"})
	add(&sdkmcp.Resource{URI: "file:///second.txt", Name: "second", MIMEType: "text/plain"})
	server.AddResourceTemplate(&sdkmcp.ResourceTemplate{URITemplate: "file:///{path}.txt", Name: "file"}, nil)
	server.AddResourceTemplate(&sdkmcp.ResourceTemplate{URITemplate: "ui://widget/{id}", Name: "ui"}, nil)
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func resourceRead(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
	uri := ""
	if req != nil && req.Params != nil {
		uri = req.Params.URI
	}
	switch uri {
	case "file:///blob.bin":
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "application/octet-stream", Blob: []byte{1, 2, 3, 4},
		}}}, nil
	case "file:///pic.png":
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "image/png", Blob: []byte("png"),
		}}}, nil
	case "file:///data.json":
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "application/json", Blob: []byte(`{"a":1}`),
		}}}, nil
	case "file:///empty":
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{}}, nil
	case "file:///many":
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{
			{URI: "file:///many/a.txt", MIMEType: "text/plain", Text: "a"},
			{URI: "file:///many/b.txt", MIMEType: "text/plain", Text: "b"},
		}}, nil
	case "file:///big.txt":
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "text/plain", Text: strings.Repeat("x", mcpOutputMaxBytes+50),
		}}}, nil
	default:
		return &sdkmcp.ReadResourceResult{Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "text/plain", Text: "hello",
		}}}, nil
	}
}

func newPlainResourceHandler() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "docs", Version: "0"}, &sdkmcp.ServerOptions{
		Capabilities: &sdkmcp.ServerCapabilities{Resources: &sdkmcp.ResourceCapabilities{}},
	})
	server.AddResource(&sdkmcp.Resource{URI: "file:///doc.txt", Name: "doc", MIMEType: "text/plain"}, resourceRead)
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func newFailingListHandler() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "bad", Version: "0"}, &sdkmcp.ServerOptions{
		Capabilities: &sdkmcp.ServerCapabilities{Resources: &sdkmcp.ResourceCapabilities{}},
	})
	server.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if method == "resources/list" {
				return nil, errors.New("list failed")
			}
			return next(ctx, method, req)
		}
	})
	server.AddResource(&sdkmcp.Resource{URI: "file:///bad.txt", Name: "bad"}, resourceRead)
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func newPlainHandler() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "plain", Version: "0"}, nil)
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func newTemplateMissingHandler() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "docs", Version: "0"}, &sdkmcp.ServerOptions{
		Capabilities: &sdkmcp.ServerCapabilities{Resources: &sdkmcp.ResourceCapabilities{}},
	})
	server.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if method == "resources/templates/list" {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "method not found"}
			}
			return next(ctx, method, req)
		}
	})
	server.AddResource(&sdkmcp.Resource{URI: "file:///doc.txt", Name: "doc"}, resourceRead)
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func newBlockedResourceHandler(release <-chan struct{}) http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "slow", Version: "0"}, &sdkmcp.ServerOptions{
		Capabilities: &sdkmcp.ServerCapabilities{Resources: &sdkmcp.ResourceCapabilities{}},
	})
	server.AddReceivingMiddleware(func(next sdkmcp.MethodHandler) sdkmcp.MethodHandler {
		return func(ctx context.Context, method string, req sdkmcp.Request) (sdkmcp.Result, error) {
			if method == "initialize" || method == "server/discover" {
				select {
				case <-release:
				case <-ctx.Done():
					return nil, ctx.Err()
				}
			}
			return next(ctx, method, req)
		}
	})
	server.AddResource(&sdkmcp.Resource{URI: "file:///slow.txt", Name: "slow"}, resourceRead)
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}
