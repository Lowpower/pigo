package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/models"
)

func TestAuthPrintAndCheckCLI(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	s := auth.Open(dir)
	_, err := s.Modify("anthropic", func(*auth.Credential) (*auth.Credential, error) {
		return &auth.Credential{Type: auth.TypeAPIKey, Key: "sk-test"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	root := newRootCmd()
	root.SetArgs([]string{"auth", "print-api-key", "--provider", "anthropic"})
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if strings.TrimSpace(out.String()) != "sk-test" {
		t.Fatalf("print-api-key: %q", out.String())
	}

	root = newRootCmd()
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "print-bearer-token", "--provider", "anthropic"})
	if err := root.Execute(); err == nil {
		t.Fatal("expected bearer error for api_key provider")
	}

	_, _ = s.Modify("openai-codex", func(*auth.Credential) (*auth.Credential, error) {
		return &auth.Credential{
			Type:    auth.TypeOAuth,
			Access:  "oauth-access",
			Refresh: "oauth-refresh",
			Expires: time.Now().Add(2 * time.Hour).UnixMilli(),
		}, nil
	})
	root = newRootCmd()
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "print-bearer-token", "--provider", "openai-codex", "--min-expiry", "30m"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if strings.TrimSpace(out.String()) != "oauth-access" {
		t.Fatalf("bearer: %q", out.String())
	}

	root = newRootCmd()
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "check", "--provider", "openai-codex", "--no-refresh", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), `"authType":"oauth"`) || strings.Contains(out.String(), `"source"`) {
		t.Fatalf("check json: %s", out.String())
	}

	root = newRootCmd()
	out.Reset()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "check", "--provider", "openai-codex"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if strings.TrimSpace(out.String()) != "openai-codex: ok (oauth)" {
		t.Fatalf("stored oauth text = %q", out.String())
	}
	_ = os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0o600)
}

func TestAuthCheckReportsModelsJSON(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	t.Setenv("OPENAI_API_KEY", "from-env")
	t.Cleanup(models.ClearOverlays)
	body := []byte(`{"providers":{"openai":{"apiKey":"sk-from-models"}}}`)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}

	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "check", "--provider", "openai", "--credentials"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	text := out.String()
	if !strings.Contains(text, "openai: ok (api_key, models.json)\n") || !strings.Contains(text, "sk-from-models") || strings.Contains(text, "from-env") {
		t.Fatalf("check = %q", text)
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "check", "--provider", "openai", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), `"source":"models.json"`) || !strings.Contains(out.String(), `"authType":"api_key"`) {
		t.Fatalf("json = %s", out.String())
	}

	out.Reset()
	root = newRootCmd()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "print-api-key", "--provider", "openai"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if strings.TrimSpace(out.String()) != "sk-from-models" {
		t.Fatalf("print-api-key = %q", out.String())
	}
}

func TestAuthCheckNoRefreshSkipsModelsJSONCommand(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	t.Cleanup(models.ClearOverlays)
	log := filepath.Join(dir, "ran")
	raw, err := json.Marshal(map[string]any{
		"providers": map[string]any{
			"openai": map[string]any{"apiKey": `!printf %s x >> '` + log + `'; printf %s secret`},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "models.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	root := newRootCmd()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"auth", "check", "--provider", "openai", "--no-refresh", "--credentials"})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), "openai: ok (api_key, models.json)") || strings.Contains(out.String(), "secret") {
		t.Fatalf("check = %q", out.String())
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("no-refresh executed the command")
	}
}

func TestAuthCheckExitCodes(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	t.Setenv("OPENAI_API_KEY", "")
	t.Cleanup(models.ClearOverlays)

	root := newRootCmd()
	var stdout, stderr bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"auth", "check", "--provider", "openai", "--json"})
	err := root.Execute()
	if cmdExitCode(err) != 1 {
		t.Fatalf("not_ready exit=%d err=%v stdout=%s stderr=%s", cmdExitCode(err), err, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), `"status":"not_ready"`) || strings.Contains(stderr.String(), "Error:") {
		t.Fatalf("stdout=%s stderr=%s", stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	body := []byte(`{"providers":{"openai":{"apiKey":"!false"}}}`)
	if err := os.WriteFile(filepath.Join(dir, "models.json"), body, 0o600); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"auth", "check", "--provider", "openai"})
	err = root.Execute()
	if cmdExitCode(err) != 2 {
		t.Fatalf("invalid exit=%d err=%v stdout=%s stderr=%s", cmdExitCode(err), err, stdout.String(), stderr.String())
	}
	if strings.TrimSpace(stdout.String()) != "openai: invalid_state" || strings.Contains(stderr.String(), "Error:") {
		t.Fatalf("stdout=%q stderr=%s", stdout.String(), stderr.String())
	}

	stdout.Reset()
	stderr.Reset()
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	root = newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"auth", "check", "--provider", "openai"})
	err = root.Execute()
	if cmdExitCode(err) != 2 || !strings.Contains(stderr.String(), "Error:") {
		t.Fatalf("broken models.json exit=%d err=%v stderr=%s", cmdExitCode(err), err, stderr.String())
	}

	if err := os.Remove(filepath.Join(dir, "models.json")); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	root = newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"auth", "check"})
	err = root.Execute()
	if cmdExitCode(err) != 2 || !strings.Contains(stderr.String(), "auth checks require") {
		t.Fatalf("missing provider exit=%d err=%v stderr=%s", cmdExitCode(err), err, stderr.String())
	}

	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	stderr.Reset()
	root = newRootCmd()
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	root.SetArgs([]string{"auth", "print-api-key", "--provider", "openai"})
	err = root.Execute()
	var coded *exitError
	if err == nil || errors.As(err, &coded) || cmdExitCode(err) != 1 {
		t.Fatalf("print-api-key err=%v coded=%v", err, coded)
	}
}
