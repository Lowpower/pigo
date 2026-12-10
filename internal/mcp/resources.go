package mcp

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	// ToolListResources is the model-facing name, shared with Codex and pi.
	ToolListResources = "list_mcp_resources"
	// ToolListResourceTemplates lists parameterized resource templates.
	ToolListResourceTemplates = "list_mcp_resource_templates"
	// ToolReadResource reads one resource by server and URI.
	ToolReadResource = "read_mcp_resource"
	// mcpOutputMaxBytes is the model-facing text cap. The script still receives
	// the full JSON. pi v1.3.0 uses the same 20KB middle cut.
	mcpOutputMaxBytes = 20 * 1024
)

// ResourceToolNames are the three local tools. They are not mcp__ server tools.
var ResourceToolNames = []string{ToolListResources, ToolListResourceTemplates, ToolReadResource}

// IsResourceTool reports whether name is one of the three resource tools.
func IsResourceTool(name string) bool {
	for _, tool := range ResourceToolNames {
		if tool == name {
			return true
		}
	}
	return false
}

// ResourceResult is one successful resource-tool call. Text is what the model
// sees. Script is the JSON object a codemode script receives.
type ResourceResult struct {
	Text   string
	Script json.RawMessage
}

// WidestResourceExposure is the broadest exposure among enabled, non-hidden
// servers that reported resources. model-only sits between direct and codemode.
// Disabled servers are ignored. ok is false when no such server exists.
func WidestResourceExposure(statuses []Status) (string, bool) {
	rank := map[string]int{"direct": 0, "model-only": 1, "codemode": 2, "deferred": 3}
	bestRank := len(rank)
	best := ""
	for _, st := range statuses {
		if !st.HasResources || st.Status == "disabled" || st.Exposure == "hidden" {
			continue
		}
		r, known := rank[st.Exposure]
		if !known || r >= bestRank {
			continue
		}
		bestRank = r
		best = st.Exposure
	}
	if best == "" {
		return "", false
	}
	return best, true
}

// ResourceToolExposure maps a server exposure onto the tool exposure.
// codemode becomes deferred, matching pi v1.3.0 toToolExposure.
func ResourceToolExposure(serverExposure string) string {
	if serverExposure == "codemode" {
		return "deferred"
	}
	return serverExposure
}

// ResourceToolSpecs builds the three tool definitions at the given tool exposure.
func ResourceToolSpecs(exposure string) []ToolSpec {
	return []ToolSpec{
		{
			Name:         ToolListResources,
			Description:  "Lists resources provided by MCP servers. Resources allow servers to share data that provides context to language models, such as files, database schemas, or application-specific information. Prefer resources over web search when possible.",
			Schema:       listParamsSchema(),
			OutputSchema: listResourcesOutputSchema(),
			Exposure:     exposure,
		},
		{
			Name:         ToolListResourceTemplates,
			Description:  "Lists resource templates provided by MCP servers. Parameterized resource templates allow servers to share data that takes parameters and provides context to language models, such as files, database schemas, or application-specific information. Prefer resource templates over web search when possible.",
			Schema:       listParamsSchema(),
			OutputSchema: listTemplatesOutputSchema(),
			Exposure:     exposure,
		},
		{
			Name:         ToolReadResource,
			Description:  "Read a specific resource from an MCP server given the server name and resource URI.",
			Schema:       readParamsSchema(),
			OutputSchema: readOutputSchema(),
			Exposure:     exposure,
		},
	}
}

// ListResources lists resource pages. A server argument reads one page; cursor
// continues it. Omitting the server reads every page of every server that has
// resources. Listing happens here, not while the server is connecting.
func (m *Manager) ListResources(ctx context.Context, args map[string]any) (ResourceResult, error) {
	return m.listResources(ctx, args, false)
}

// ListResourceTemplates lists resource template pages. See ListResources.
func (m *Manager) ListResourceTemplates(ctx context.Context, args map[string]any) (ResourceResult, error) {
	return m.listResources(ctx, args, true)
}

func (m *Manager) listResources(ctx context.Context, args map[string]any, templates bool) (ResourceResult, error) {
	if m == nil {
		return ResourceResult{}, errors.New("mcp is not configured")
	}
	serverName, err := stringArg(args, "server")
	if err != nil {
		return ResourceResult{}, err
	}
	cursor, err := stringArg(args, "cursor")
	if err != nil {
		return ResourceResult{}, err
	}
	if serverName == "" && cursor != "" {
		return ResourceResult{}, errors.New("cursor can only be used when a server is specified")
	}
	ready, err := m.prepareResourceServers(ctx, serverName)
	if err != nil {
		return ResourceResult{}, err
	}
	key := "resources"
	if templates {
		key = "resourceTemplates"
	}
	if serverName != "" {
		srv, err := pickResourceServer(ready, serverName)
		if err != nil {
			return ResourceResult{}, err
		}
		var items []map[string]any
		var next string
		if templates {
			items, next, err = srv.templatePage(ctx, cursor)
		} else {
			items, next, err = srv.resourcePage(ctx, cursor)
		}
		if err != nil {
			return ResourceResult{}, err
		}
		return listPayload(srv.name, key, items, next, nil)
	}
	sorted := append([]*running(nil), ready...)
	sortServers(sorted)
	type one struct {
		name  string
		items []map[string]any
		err   error
	}
	got := make([]one, len(sorted))
	var wg sync.WaitGroup
	for i, srv := range sorted {
		wg.Add(1)
		go func(i int, srv *running) {
			defer wg.Done()
			var items []map[string]any
			var err error
			if templates {
				items, err = srv.allTemplates(ctx)
			} else {
				items, err = srv.allResources(ctx)
			}
			got[i] = one{name: srv.name, items: items, err: err}
		}(i, srv)
	}
	wg.Wait()
	var items []map[string]any
	var errs []map[string]string
	for _, row := range got {
		if row.err != nil {
			errs = append(errs, map[string]string{"server": row.name, "error": row.err.Error()})
			continue
		}
		items = append(items, row.items...)
	}
	return listPayload("", key, items, "", errs)
}

// ReadResource reads one URI from a server that has resources.
func (m *Manager) ReadResource(ctx context.Context, args map[string]any) (ResourceResult, error) {
	if m == nil {
		return ResourceResult{}, errors.New("mcp is not configured")
	}
	serverName, err := stringArg(args, "server")
	if err != nil {
		return ResourceResult{}, err
	}
	uri, err := stringArg(args, "uri")
	if err != nil {
		return ResourceResult{}, err
	}
	if serverName == "" {
		return ResourceResult{}, errors.New("server must be provided")
	}
	if uri == "" {
		return ResourceResult{}, errors.New("uri must be provided")
	}
	ready, err := m.prepareResourceServers(ctx, serverName)
	if err != nil {
		return ResourceResult{}, err
	}
	srv, err := pickResourceServer(ready, serverName)
	if err != nil {
		return ResourceResult{}, err
	}
	var contents []*sdkmcp.ResourceContents
	err = srv.callSession(ctx, func(ctx context.Context, session *sdkmcp.ClientSession) error {
		res, err := session.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: uri})
		if err != nil {
			return err
		}
		if res != nil {
			contents = res.Contents
		}
		return nil
	})
	if err != nil {
		return ResourceResult{}, err
	}
	return presentRead(srv.name, uri, contents)
}

func (m *Manager) prepareResourceServers(ctx context.Context, only string) ([]*running, error) {
	servers := m.snapshot()
	if only == "" {
		for _, srv := range servers {
			if !resourceVisible(srv) {
				continue
			}
			if err := srv.wait(ctx); err != nil {
				return nil, err
			}
		}
	} else if srv := m.serverByName(only); resourceVisible(srv) {
		if err := srv.wait(ctx); err != nil {
			return nil, err
		}
	}
	var ready []*running
	for _, srv := range m.snapshot() {
		if resourceVisible(srv) && srv.hasResourcesNow() {
			ready = append(ready, srv)
		}
	}
	return ready, nil
}

func resourceVisible(srv *running) bool {
	if srv == nil || !srv.spec.Config.Enabled {
		return false
	}
	return srv.spec.Config.ExposureValue() != "hidden"
}

func (s *running) hasResourcesNow() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hasResources
}

func pickResourceServer(ready []*running, name string) (*running, error) {
	names := make([]string, 0, len(ready))
	for _, srv := range ready {
		if srv.name == name {
			return srv, nil
		}
		names = append(names, srv.name)
	}
	msg := fmt.Sprintf("MCP server %q has no resources", name)
	if len(names) > 0 {
		msg += ". Servers with resources: " + strings.Join(names, ", ")
	}
	return nil, errors.New(msg)
}

func sortServers(servers []*running) {
	for i := 1; i < len(servers); i++ {
		for j := i; j > 0 && servers[j].name < servers[j-1].name; j-- {
			servers[j], servers[j-1] = servers[j-1], servers[j]
		}
	}
}

func (s *running) resourcePage(ctx context.Context, cursor string) ([]map[string]any, string, error) {
	var items []map[string]any
	var next string
	err := s.callSession(ctx, func(ctx context.Context, session *sdkmcp.ClientSession) error {
		res, err := session.ListResources(ctx, &sdkmcp.ListResourcesParams{Cursor: cursor})
		if err != nil {
			return err
		}
		if res != nil {
			items = listedResources(s.name, res.Resources)
			next = res.NextCursor
		}
		return nil
	})
	return items, next, err
}

func (s *running) templatePage(ctx context.Context, cursor string) ([]map[string]any, string, error) {
	var items []map[string]any
	var next string
	err := s.callSession(ctx, func(ctx context.Context, session *sdkmcp.ClientSession) error {
		res, err := session.ListResourceTemplates(ctx, &sdkmcp.ListResourceTemplatesParams{Cursor: cursor})
		if err != nil {
			return err
		}
		if res != nil {
			items = listedTemplates(s.name, res.ResourceTemplates)
			next = res.NextCursor
		}
		return nil
	})
	if isMethodNotFound(err) {
		return []map[string]any{}, "", nil
	}
	return items, next, err
}

func (s *running) allResources(ctx context.Context) ([]map[string]any, error) {
	var items []map[string]any
	err := s.eachPage(ctx, func(ctx context.Context, session *sdkmcp.ClientSession, cursor string) (string, error) {
		res, err := session.ListResources(ctx, &sdkmcp.ListResourcesParams{Cursor: cursor})
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", nil
		}
		items = append(items, listedResources(s.name, res.Resources)...)
		return res.NextCursor, nil
	})
	return items, err
}

func (s *running) allTemplates(ctx context.Context) ([]map[string]any, error) {
	var items []map[string]any
	err := s.eachPage(ctx, func(ctx context.Context, session *sdkmcp.ClientSession, cursor string) (string, error) {
		res, err := session.ListResourceTemplates(ctx, &sdkmcp.ListResourceTemplatesParams{Cursor: cursor})
		if err != nil {
			return "", err
		}
		if res == nil {
			return "", nil
		}
		items = append(items, listedTemplates(s.name, res.ResourceTemplates)...)
		return res.NextCursor, nil
	})
	if isMethodNotFound(err) {
		return []map[string]any{}, nil
	}
	return items, err
}

func (s *running) eachPage(ctx context.Context, page func(context.Context, *sdkmcp.ClientSession, string) (string, error)) error {
	cursor := ""
	seen := map[string]bool{}
	for range 1000 {
		var next string
		err := s.callSession(ctx, func(ctx context.Context, session *sdkmcp.ClientSession) error {
			var err error
			next, err = page(ctx, session, cursor)
			return err
		})
		if err != nil {
			return err
		}
		if next == "" || seen[next] {
			return nil
		}
		seen[next] = true
		cursor = next
	}
	return errors.New("resource list did not end")
}

func (s *running) callSession(ctx context.Context, fn func(context.Context, *sdkmcp.ClientSession) error) error {
	if err := s.wait(ctx); err != nil {
		return err
	}
	session, capture, err := s.readySession()
	if err != nil {
		return err
	}
	if capture != nil {
		s.callMu.Lock()
		defer s.callMu.Unlock()
		capture.reset()
		defer capture.take()
	}
	cctx, cancel := context.WithTimeout(ctx, s.spec.Config.Timeout())
	defer cancel()
	return fn(cctx, session)
}

func isMethodNotFound(err error) bool {
	var rpc *jsonrpc.Error
	return err != nil && errors.As(err, &rpc) && rpc.Code == jsonrpc.CodeMethodNotFound
}

func listedResources(server string, items []*sdkmcp.Resource) []map[string]any {
	out := make([]map[string]any, 0)
	for _, item := range items {
		if item == nil || !visibleResource(item.URI, item.MIMEType) {
			continue
		}
		row, ok := withServer(server, item)
		if ok {
			out = append(out, row)
		}
	}
	return out
}

func listedTemplates(server string, items []*sdkmcp.ResourceTemplate) []map[string]any {
	out := make([]map[string]any, 0)
	for _, item := range items {
		if item == nil || !visibleResource(item.URITemplate, item.MIMEType) {
			continue
		}
		row, ok := withServer(server, item)
		if ok {
			out = append(out, row)
		}
	}
	return out
}

var mcpAppMIME = regexp.MustCompile(`(?i);\s*profile\s*=\s*"?mcp-app"?`)

func visibleResource(uri, mime string) bool {
	if strings.HasPrefix(uri, "ui://") {
		return false
	}
	return !mcpAppMIME.MatchString(mime)
}

func withServer(server string, item any) (map[string]any, bool) {
	fields, ok := publicFields(item)
	if !ok {
		return nil, false
	}
	fields["server"] = server
	return fields, true
}

func publicFields(item any) (map[string]any, bool) {
	raw, err := json.Marshal(item)
	if err != nil {
		return nil, false
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, false
	}
	delete(fields, "_meta")
	delete(fields, "icons")
	return fields, true
}

func listPayload(server, key string, items []map[string]any, next string, errs []map[string]string) (ResourceResult, error) {
	if items == nil {
		items = []map[string]any{}
	}
	payload := map[string]any{key: items}
	if server != "" {
		payload["server"] = server
	}
	if next != "" {
		payload["nextCursor"] = next
	}
	if len(errs) > 0 {
		payload["errors"] = errs
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return ResourceResult{}, err
	}
	text, err := presentBlocks([]contentBlock{{kind: "text", text: string(raw)}})
	if err != nil {
		return ResourceResult{}, err
	}
	return ResourceResult{Text: text, Script: raw}, nil
}

func presentRead(server, uri string, contents []*sdkmcp.ResourceContents) (ResourceResult, error) {
	rows := make([]any, 0, len(contents))
	for _, item := range contents {
		if item == nil {
			continue
		}
		row, ok := publicFields(item)
		if ok {
			rows = append(rows, row)
		}
	}
	raw, err := json.Marshal(map[string]any{"server": server, "uri": uri, "contents": rows})
	if err != nil {
		return ResourceResult{}, err
	}
	var blocks []contentBlock
	if len(contents) == 0 {
		blocks = []contentBlock{{kind: "text", text: fmt.Sprintf("Resource %s is empty.", uri)}}
	} else {
		for _, item := range contents {
			if item == nil {
				continue
			}
			if len(contents) > 1 {
				label := item.URI
				if label == "" {
					label = uri
				}
				blocks = append(blocks, contentBlock{kind: "text", text: label + ":"})
			}
			blocks = append(blocks, resourceBlocks(item)...)
		}
		if len(blocks) == 0 {
			blocks = []contentBlock{{kind: "text", text: fmt.Sprintf("Resource %s is empty.", uri)}}
		}
	}
	text, err := presentBlocks(blocks)
	if err != nil {
		return ResourceResult{}, err
	}
	return ResourceResult{Text: text, Script: raw}, nil
}

func resourceBlocks(item *sdkmcp.ResourceContents) []contentBlock {
	mime := item.MIMEType
	if len(item.Blob) > 0 && !strings.HasPrefix(mime, "image/") {
		if textMIME(mime) {
			return []contentBlock{{kind: "text", text: string(item.Blob)}}
		}
		kind := mime
		if kind == "" {
			kind = "unknown type"
		}
		kind += ", " + formatByteSize(len(item.Blob))
		path, err := writePrivateTemp(item.Blob, extensionOf(item.URI))
		if err != nil {
			return []contentBlock{{kind: "text", text: fmt.Sprintf("[Binary resource %s (%s) could not be saved: %s]", item.URI, kind, err.Error())}}
		}
		return []contentBlock{{kind: "text", text: fmt.Sprintf("[Binary resource %s (%s) saved to %s]", item.URI, kind, path)}}
	}
	if len(item.Blob) > 0 && strings.HasPrefix(mime, "image/") {
		return []contentBlock{{kind: "image", data: base64.StdEncoding.EncodeToString(item.Blob), mime: mime}}
	}
	return []contentBlock{{kind: "text", text: item.Text}}
}

func textMIME(mime string) bool {
	if mime == "" {
		return false
	}
	typ, _, _ := strings.Cut(mime, ";")
	typ = strings.ToLower(strings.TrimSpace(typ))
	return strings.HasPrefix(typ, "text/") || typ == "application/json" || strings.HasSuffix(typ, "+json") || strings.HasSuffix(typ, "+xml")
}

type contentBlock struct {
	kind string
	text string
	data string
	mime string
}

func presentBlocks(blocks []contentBlock) (string, error) {
	if len(blocks) == 0 {
		return "", nil
	}
	var texts []string
	var images []contentBlock
	for _, block := range blocks {
		if block.kind == "image" {
			images = append(images, block)
			continue
		}
		texts = append(texts, block.text)
	}
	combined := strings.Join(texts, "\n")
	if len(combined) <= mcpOutputMaxBytes {
		if len(images) == 0 {
			return combined, nil
		}
		return encodeBlocks(blocks), nil
	}
	cut, lines := truncateMiddle(combined, mcpOutputMaxBytes)
	path, err := writePrivateTemp([]byte(combined), ".txt")
	where := ""
	if err != nil {
		where = fmt.Sprintf("[Could not save the full output: %s]", err.Error())
	} else {
		where = fmt.Sprintf("[Full output: %s (read it with offset/limit)]", path)
	}
	tokens := (len(combined) + 3) / 4
	warning := fmt.Sprintf("Warning: truncated output (original token count: %d)\nTotal output lines: %d\n\n%s\n\n%s", tokens, lines, cut, where)
	if len(images) == 0 {
		return warning, nil
	}
	return encodeBlocks(append([]contentBlock{{kind: "text", text: warning}}, images...)), nil
}

func encodeBlocks(blocks []contentBlock) string {
	content := make([]map[string]any, 0, len(blocks))
	for _, block := range blocks {
		if block.kind == "image" {
			content = append(content, map[string]any{"type": "image", "data": block.data, "mimeType": block.mime})
			continue
		}
		content = append(content, map[string]any{"type": "text", "text": block.text})
	}
	raw, err := json.Marshal(map[string]any{"content": content})
	if err != nil {
		return ""
	}
	return string(raw)
}

func truncateMiddle(content string, maxBytes int) (string, int) {
	buf := []byte(content)
	lines := countLines(content)
	if len(buf) <= maxBytes {
		return content, lines
	}
	boundary := func(index int) bool {
		return index >= len(buf) || buf[index]&0xc0 != 0x80
	}
	headEnd := maxBytes / 2
	for headEnd > 0 && !boundary(headEnd) {
		headEnd--
	}
	tailStart := len(buf) - (maxBytes - maxBytes/2)
	for tailStart < len(buf) && !boundary(tailStart) {
		tailStart++
	}
	removed := utf8.RuneCount(buf[headEnd:tailStart])
	return fmt.Sprintf("%s…%d chars truncated…%s", string(buf[:headEnd]), removed, string(buf[tailStart:])), lines
}

func countLines(content string) int {
	if content == "" {
		return 0
	}
	n := strings.Count(content, "\n")
	if strings.HasSuffix(content, "\n") {
		return n
	}
	return n + 1
}

func formatByteSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1fKB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1fMB", float64(n)/(1024*1024))
	}
}

var fileExt = regexp.MustCompile(`\.[A-Za-z0-9]{1,8}$`)

func extensionOf(uri string) string {
	path := uri
	if u, err := url.Parse(uri); err == nil && u.IsAbs() && u.Path != "" {
		path = u.Path
	}
	if i := strings.LastIndex(path, "/"); i >= 0 {
		path = path[i+1:]
	}
	if ext := fileExt.FindString(path); ext != "" {
		return ext
	}
	return ".bin"
}

func writePrivateTemp(data []byte, ext string) (string, error) {
	ext = cleanExt(ext)
	dir := os.TempDir()
	var last error
	for range 8 {
		path := filepath.Join(dir, "pigo-mcp-"+randomHex(8)+ext)
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			if os.IsExist(err) {
				last = err
				continue
			}
			return "", err
		}
		_, werr := f.Write(data)
		cerr := f.Close()
		if werr != nil || cerr != nil {
			_ = os.Remove(path)
			if werr != nil {
				return "", werr
			}
			return "", cerr
		}
		if err := os.Chmod(path, 0o600); err != nil {
			return "", err
		}
		return path, nil
	}
	if last == nil {
		last = errors.New("could not create temp file")
	}
	return "", last
}

func cleanExt(ext string) string {
	if fileExt.MatchString("x" + ext) {
		return ext
	}
	return ".bin"
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "fallback"
	}
	return hex.EncodeToString(buf)
}

func stringArg(args map[string]any, key string) (string, error) {
	if args == nil {
		return "", nil
	}
	value, ok := args[key]
	if !ok || value == nil {
		return "", nil
	}
	text, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a string", key)
	}
	return strings.TrimSpace(text), nil
}

func stringProp(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func listParamsSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server": stringProp("MCP server name. Omit to list every server with resources."),
			"cursor": stringProp("Opaque cursor from a previous call with the same server; omit for the first page."),
		},
		"additionalProperties": false,
	}
}

func readParamsSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server": stringProp("MCP server name exactly as configured. Must match the 'server' field returned by list_mcp_resources."),
			"uri":    stringProp("Resource URI to read. Must be one of the URIs returned by list_mcp_resources."),
		},
		"required":             []any{"server", "uri"},
		"additionalProperties": false,
	}
}

func listResourcesOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server":     map[string]any{"type": "string"},
			"resources":  map[string]any{"type": "array", "items": resourceItemSchema()},
			"nextCursor": map[string]any{"type": "string"},
			"errors":     listingErrorsSchema(),
		},
		"required": []any{"resources"},
	}
}

func listTemplatesOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server":            map[string]any{"type": "string"},
			"resourceTemplates": map[string]any{"type": "array", "items": templateItemSchema()},
			"nextCursor":        map[string]any{"type": "string"},
			"errors":            listingErrorsSchema(),
		},
		"required": []any{"resourceTemplates"},
	}
}

func resourceItemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server":      map[string]any{"type": "string"},
			"uri":         map[string]any{"type": "string"},
			"name":        map[string]any{"type": "string"},
			"title":       map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"mimeType":    map[string]any{"type": "string"},
			"size":        map[string]any{"type": "number"},
		},
		"required": []any{"server", "uri", "name"},
	}
}

func templateItemSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server":      map[string]any{"type": "string"},
			"uriTemplate": map[string]any{"type": "string", "description": "RFC 6570 URI template"},
			"name":        map[string]any{"type": "string"},
			"title":       map[string]any{"type": "string"},
			"description": map[string]any{"type": "string"},
			"mimeType":    map[string]any{"type": "string"},
		},
		"required": []any{"server", "uriTemplate", "name"},
	}
}

func listingErrorsSchema() map[string]any {
	return map[string]any{
		"type":        "array",
		"description": "Servers that could not be listed",
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"server": map[string]any{"type": "string"},
				"error":  map[string]any{"type": "string"},
			},
			"required": []any{"server", "error"},
		},
	}
}

func readOutputSchema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"server": map[string]any{"type": "string"},
			"uri":    map[string]any{"type": "string"},
			"contents": map[string]any{
				"type": "array",
				"items": map[string]any{
					"anyOf": []any{
						map[string]any{
							"type": "object",
							"properties": map[string]any{
								"uri":      map[string]any{"type": "string"},
								"mimeType": map[string]any{"type": "string"},
								"text":     map[string]any{"type": "string"},
							},
							"required": []any{"uri", "text"},
						},
						map[string]any{
							"type": "object",
							"properties": map[string]any{
								"uri":      map[string]any{"type": "string"},
								"mimeType": map[string]any{"type": "string"},
								"blob":     map[string]any{"type": "string", "description": "base64"},
							},
							"required": []any{"uri", "blob"},
						},
					},
				},
			},
		},
		"required": []any{"server", "uri", "contents"},
	}
}
