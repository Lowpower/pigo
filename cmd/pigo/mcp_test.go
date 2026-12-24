package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/mcp/oauth"
)

func TestMCPAddJSONLoadsAndRemoveKeepsCredentials(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)

	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{
		"mcp", "add", "docs",
		"--description", "Docs",
		"--exposure", "direct",
		"--oauth-client-id", "cid",
		"--oauth-client-name", "pigo",
		"--oauth-callback-port", "8787",
		"--bearer-token-env-var", "MCP_TOKEN",
		"--header", "X-Test=1",
		"--url", "https://mcp.example/mcp",
	})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	got, diags := mcp.Load(agent, cwd, true)
	if len(diags) != 0 || len(got) != 1 {
		t.Fatalf("servers=%+v diags=%v", got, diags)
	}
	docs := got[0]
	if docs.Name != "docs" || docs.Config.URL != "https://mcp.example/mcp" || docs.Config.ExposureValue() != "direct" {
		t.Fatalf("loaded=%+v", docs)
	}
	if docs.Config.BearerTokenEnvVar != "MCP_TOKEN" || docs.Config.Headers["X-Test"] != "1" {
		t.Fatalf("headers=%v bearer=%s", docs.Config.Headers, docs.Config.BearerTokenEnvVar)
	}
	settings, err := mcp.OAuthSettings(docs.Config)
	if err != nil || settings.ClientID != "cid" || settings.CallbackPort != 8787 || settings.ClientName != "pigo" {
		t.Fatalf("oauth=%+v err=%v raw=%s", settings, err, docs.Config.Raw)
	}

	store := oauth.Open(agent)
	if err := store.Save("docs", docs.Config.URL, oauth.Record{Tokens: &oauth.Tokens{AccessToken: "keep"}}); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd()
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "remove", "docs"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	left, _ := mcp.Load(agent, cwd, true)
	if len(left) != 0 {
		t.Fatalf("still loaded: %+v", left)
	}
	if rec, ok, err := store.Load("docs", "https://mcp.example/mcp"); err != nil || !ok || rec.Tokens.AccessToken != "keep" {
		t.Fatalf("credentials removed: %+v ok=%v err=%v", rec.Tokens, ok, err)
	}
}

func TestMCPAddLocalRefusesUntrustedProject(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "add", "--local", "demo", "--", "demo-server"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "not trusted") {
		t.Fatalf("err=%v out=%s", err, out.String())
	}
}

func TestMCPListJSON(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)
	body := `{"mcpServers":{"off":{"command":"not-started","enabled":false}}}`
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "list", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if strings.Contains(out.String(), "resourceTemplates") {
		t.Fatalf("counts leaked: %s", out.String())
	}
	var entries []mcp.ListEntry
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatal(err, out.String())
	}
	if len(entries) != 1 || entries[0].Name != "off" || entries[0].Status != "disabled" || entries[0].Resources {
		t.Fatalf("entries=%+v\n%s", entries, out.String())
	}
	if strings.Contains(out.String(), `"resources"`) {
		t.Fatalf("disabled server reported resources: %s", out.String())
	}
}

func TestMCPListPrintsUndeclarableNote(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)

	srv := httptest.NewServer(vectorSearchMCPServer())
	t.Cleanup(srv.Close)
	body := `{"mcpServers":{"docs":{"url":"` + srv.URL + `","exposure":"direct"}}}`
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "list"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	want := "vector only reachable from codemode (parameter names providers reject)"
	if !strings.Contains(out.String(), "docs  ready  direct") || !strings.Contains(out.String(), want) {
		t.Fatalf("stdout=%s", out.String())
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "list", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	var entries []mcp.ListEntry
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatal(err, out.String())
	}
	if len(entries) != 1 || entries[0].Note != want {
		t.Fatalf("entries=%+v\n%s", entries, out.String())
	}
}

func vectorSearchMCPServer() http.Handler {
	server := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "0"}, nil)
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"$vectorSearch": map[string]any{"type": "object"},
	}}
	server.AddTool(&sdkmcp.Tool{Name: "vector", Description: "Vector search.", InputSchema: schema}, func(context.Context, *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		return &sdkmcp.CallToolResult{Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "hits"}}}, nil
	})
	return sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return server }, nil)
}

func TestMCPAddCwd(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)

	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "add", "demo", "--cwd", "rel/dir", "--", "demo-server"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	got, diags := mcp.Load(agent, cwd, true)
	if len(diags) != 0 || len(got) != 1 {
		t.Fatalf("servers=%+v diags=%v", got, diags)
	}
	if got[0].Config.Command != "demo-server" || got[0].Config.Cwd != "rel/dir" {
		t.Fatalf("loaded=%+v", got[0].Config)
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "add", "demo", "--", "other-server"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	got, diags = mcp.Load(agent, cwd, true)
	if len(diags) != 0 || len(got) != 1 || got[0].Config.Command != "other-server" || got[0].Config.Cwd != "rel/dir" {
		t.Fatalf("cwd not kept: %+v diags=%v", got, diags)
	}
}

func TestMCPAddCwdRejectsHTTP(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)

	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "add", "docs", "--cwd", "/tmp", "--url", "https://mcp.example/mcp"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "--cwd is only for a stdio server") {
		t.Fatalf("err=%v out=%s", err, out.String())
	}
	if _, statErr := os.Stat(filepath.Join(agent, "mcp.json")); !os.IsNotExist(statErr) {
		t.Fatalf("mcp.json was written: %v", statErr)
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"mcp", "add", "docs", "--cwd", "/tmp", "--header", "X-Test=1", "--", "demo-server"})
	err = root.Execute()
	if err == nil || !strings.Contains(err.Error(), "--cwd is only for a stdio server") {
		t.Fatalf("header+cwd err=%v out=%s", err, out.String())
	}
	if _, statErr := os.Stat(filepath.Join(agent, "mcp.json")); !os.IsNotExist(statErr) {
		t.Fatalf("mcp.json was written: %v", statErr)
	}
}

func TestMCPListExitCode(t *testing.T) {
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	cwd := t.TempDir()
	t.Chdir(cwd)

	body := `{"mcpServers":{"bad":{"command":"pigo-mcp-missing-bin","timeout":1}}}`
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"mcp", "list"})
	err := root.Execute()
	if cmdExitCode(err) != 1 {
		t.Fatalf("exit=%d err=%v\nstdout=%s\nstderr=%s", cmdExitCode(err), err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "bad  failed") {
		t.Fatalf("stdout=%s", stdout.String())
	}
	if strings.Contains(stderr.String(), "Error:") {
		t.Fatalf("stderr=%s", stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := os.WriteFile(filepath.Join(agent, "mcp.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"mcp", "list", "--json"})
	err = root.Execute()
	if cmdExitCode(err) != 1 {
		t.Fatalf("bad json exit=%d err=%v\nstdout=%s\nstderr=%s", cmdExitCode(err), err, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "No MCP servers.") || !strings.Contains(stderr.String(), "Warning:") {
		t.Fatalf("stdout=%s stderr=%s", stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "Error:") {
		t.Fatalf("stderr=%s", stderr.String())
	}
	var entries []mcp.ListEntry
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil {
		t.Fatal(err, stdout.String())
	}
	if len(entries) != 0 {
		t.Fatalf("entries=%+v", entries)
	}
}

func TestMCPAndAuthHelpMentionsExit(t *testing.T) {
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetArgs([]string{"mcp", "add", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--cwd") || !strings.Contains(out.String(), "stdio") {
		t.Fatalf("add help=%s", out.String())
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"mcp", "list", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Exits 1") {
		t.Fatalf("list help=%s", out.String())
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetArgs([]string{"auth", "check", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Exits 0") {
		t.Fatalf("check help=%s", out.String())
	}
}

func TestNoMCPFlagIsKnown(t *testing.T) {
	rest, unknown := peelUnknownFlags([]string{"--no-mcp", "-p", "hi"})
	if len(unknown) != 0 || strings.Join(rest, ",") != "--no-mcp,-p,hi" {
		t.Fatalf("rest=%v unknown=%v", rest, unknown)
	}
	if newRootCmd().Flags().Lookup("no-mcp") == nil {
		t.Fatal("missing --no-mcp")
	}
}
