package auth

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

func loadModelsJSON(t *testing.T, providers map[string]any) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"providers": providers})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
}

func TestBuiltinModelsJSONKeyBeforeEnv(t *testing.T) {
	orig, ok := Lookup("openai")
	if !ok {
		t.Fatal("openai auth missing")
	}
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
		ClearProcessAPIKey("openai")
	})
	t.Setenv("OPENAI_API_KEY", "from-env")
	loadModelsJSON(t, map[string]any{
		"openai": map[string]any{"apiKey": "sk-from-models"},
	})
	RegisterUserJSON()
	p, ok := Lookup("openai")
	if !ok || p.APIKey == nil || len(p.APIKey.Env) == 0 || p.APIKey.Env[0] != "OPENAI_API_KEY" {
		t.Fatalf("openai auth replaced: %+v", p.APIKey)
	}
	s := Open(t.TempDir())
	chk := CheckAuth(s, "openai")
	if chk == nil || chk.Type != TypeAPIKey || chk.Source != "models.json" {
		t.Fatalf("check = %+v", chk)
	}
	res, err := Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-from-models" || res.Source != "models.json" {
		t.Fatalf("resolve = %+v err=%v", res, err)
	}
}

func TestModelsJSONKeyYieldsToStoredAndProcessKey(t *testing.T) {
	orig, ok := Lookup("openai")
	if !ok {
		t.Fatal("openai auth missing")
	}
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
		ClearProcessAPIKey("openai")
	})
	t.Setenv("OPENAI_API_KEY", "from-env")
	loadModelsJSON(t, map[string]any{
		"openai": map[string]any{"apiKey": "sk-from-models"},
	})
	dir := t.TempDir()
	if err := SetAPIKey(dir, "openai", "sk-auth"); err != nil {
		t.Fatal(err)
	}
	p, _ := Lookup("openai")
	s := Open(dir)
	res, err := Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-auth" {
		t.Fatalf("auth.json = %+v err=%v", res, err)
	}
	ClearProcessAPIKey("openai")
	SetProcessAPIKey("openai", "sk-cli")
	t.Cleanup(func() { ClearProcessAPIKey("openai") })
	res, err = Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-cli" {
		t.Fatalf("process key = %+v err=%v", res, err)
	}
}

func TestModelsJSONKeyExpandsAndDoesNotFallThrough(t *testing.T) {
	orig, _ := Lookup("openai")
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
	})
	t.Setenv("OPENAI_API_KEY", "from-env")
	t.Setenv("PIGO_MODELS_KEY", "expanded")
	loadModelsJSON(t, map[string]any{
		"openai": map[string]any{"apiKey": "$PIGO_MODELS_KEY"},
	})
	p, _ := Lookup("openai")
	s := Open(t.TempDir())
	res, err := Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "expanded" || res.Source != "models.json" {
		t.Fatalf("expanded = %+v err=%v", res, err)
	}

	loadModelsJSON(t, map[string]any{
		"openai": map[string]any{"apiKey": "$PIGO_MODELS_KEY_MISSING"},
	})
	if chk := CheckAuth(s, "openai"); chk != nil {
		t.Fatalf("missing env still configured: %+v", chk)
	}
	res, err = Resolve(context.Background(), s, p, ResolveOpts{})
	if err == nil || res != nil {
		t.Fatalf("missing env fell through: %+v err=%v", res, err)
	}
	if strings.Contains(err.Error(), "from-env") {
		t.Fatalf("error mentions env key: %v", err)
	}
}

func TestModelsJSONCommandRunsPerRequestAndCheckSkipsIt(t *testing.T) {
	orig, _ := Lookup("openai")
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
		ClearConfigValueCache()
	})
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	logFile := filepath.Join(dir, "ran")
	if err := os.WriteFile(keyFile, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `!n=$(cat ` + shellQuote(keyFile) + `); printf %s x >> ` + shellQuote(logFile) + `; printf %s "$n"`
	loadModelsJSON(t, map[string]any{
		"openai": map[string]any{"apiKey": cmd},
	})
	p, _ := Lookup("openai")
	s := Open(dir)
	chk := CheckAuth(s, "openai")
	if chk == nil || chk.Source != "models.json" || chk.Type != TypeAPIKey {
		t.Fatalf("check = %+v", chk)
	}
	if _, err := os.Stat(logFile); !os.IsNotExist(err) {
		t.Fatal("check executed the command")
	}
	res, err := Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "one" {
		t.Fatalf("first = %+v err=%v", res, err)
	}
	if err := os.WriteFile(keyFile, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err = Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "two" {
		t.Fatalf("second = %+v err=%v", res, err)
	}
	ran, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if string(ran) != "xx" {
		t.Fatalf("command ran %q, want two executions", ran)
	}
}

func TestCopilotModelsJSONKeyBeforeEnv(t *testing.T) {
	orig, ok := Lookup("github-copilot")
	if !ok {
		t.Fatal("github-copilot auth missing")
	}
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
	})
	t.Setenv("COPILOT_GITHUB_TOKEN", "from-env")
	loadModelsJSON(t, map[string]any{
		"github-copilot": map[string]any{"apiKey": "sk-from-models"},
	})
	p, _ := Lookup("github-copilot")
	res, err := Resolve(context.Background(), Open(t.TempDir()), p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-from-models" || res.Source != "models.json" {
		t.Fatalf("resolve = %+v err=%v", res, err)
	}
}

func TestCustomModelsJSONKeyExpands(t *testing.T) {
	const id = "co-expand-key"
	t.Cleanup(func() {
		UnregisterProvider(id)
		models.ClearOverlays()
		models.UnregisterProvider(id)
	})
	t.Setenv("PIGO_CUSTOM_KEY", "sk-custom")
	loadModelsJSON(t, map[string]any{
		id: map[string]any{
			"baseUrl": "https://example.invalid/v1",
			"api":     "openai-completions",
			"apiKey":  "$PIGO_CUSTOM_KEY",
			"models":  []any{map[string]any{"id": "m"}},
		},
	})
	RegisterUserJSON()
	p, ok := Lookup(id)
	if !ok || p.APIKey == nil {
		t.Fatalf("lookup = %+v ok=%v", p, ok)
	}
	res, err := Resolve(context.Background(), Open(t.TempDir()), p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-custom" || res.Source != "models.json" {
		t.Fatalf("resolve = %+v err=%v", res, err)
	}
}

func TestCheckProviderModelsJSON(t *testing.T) {
	orig, _ := Lookup("openai")
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
		ClearConfigValueCache()
	})
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte("secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `!printf %s ran >> ` + shellQuote(filepath.Join(dir, "ran")) + `; printf %s secret`
	raw, err := json.Marshal(map[string]any{
		"providers": map[string]any{"openai": map[string]any{"apiKey": "sk-literal"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "models.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	got := CheckProvider(context.Background(), dir, "openai", false, true)
	if got.Status != "ready" || got.AuthType != TypeAPIKey || got.Source != "models.json" || got.Credentials != "sk-literal" {
		t.Fatalf("literal = %+v", got)
	}

	raw, err = json.Marshal(map[string]any{
		"providers": map[string]any{"openai": map[string]any{"apiKey": cmd}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := models.LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	got = CheckProvider(context.Background(), dir, "openai", false, true)
	if got.Status != "ready" || got.Source != "models.json" || got.Credentials != "" {
		t.Fatalf("no-refresh command = %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Fatal("no-refresh executed the command")
	}
	got = CheckProvider(context.Background(), dir, "openai", true, true)
	if got.Status != "ready" || got.Credentials != "secret" || got.Source != "models.json" {
		t.Fatalf("refresh command = %+v", got)
	}
}

func TestResolveConfigValueUncached(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "key")
	if err := os.WriteFile(keyFile, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := `!cat ` + shellQuote(keyFile)
	ClearConfigValueCache()
	t.Cleanup(ClearConfigValueCache)
	got, err := ResolveConfigValueUncached(cmd, nil)
	if err != nil || got != "one" {
		t.Fatalf("uncached = %q err=%v", got, err)
	}
	if err := os.WriteFile(keyFile, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveConfigValue(cmd, nil); got != "two" {
		t.Fatalf("cached first read = %q", got)
	}
	if err := os.WriteFile(keyFile, []byte("three\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ResolveConfigValue(cmd, nil); got != "two" {
		t.Fatalf("cache missed = %q", got)
	}
	got, err = ResolveConfigValueUncached(cmd, nil)
	if err != nil || got != "three" {
		t.Fatalf("uncached after cache = %q err=%v", got, err)
	}
	if _, err := ResolveConfigValueUncached("$PIGO_MODELS_UNSET_VALUE", nil); err == nil {
		t.Fatal("missing env resolved")
	}
}

func TestEmptyAuthJSONKeyUsesModelsJSONBeforeEnv(t *testing.T) {
	orig, ok := Lookup("openai")
	if !ok {
		t.Fatal("openai auth missing")
	}
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
	})
	t.Setenv("OPENAI_API_KEY", "from-env")
	loadModelsJSON(t, map[string]any{
		"openai": map[string]any{"apiKey": "sk-from-models"},
	})
	dir := t.TempDir()
	if err := SetAPIKey(dir, "openai", "   "); err != nil {
		t.Fatal(err)
	}
	p, _ := Lookup("openai")
	s := Open(dir)
	chk := CheckAuth(s, "openai")
	if chk == nil || chk.Source != "models.json" || chk.Type != TypeAPIKey {
		t.Fatalf("check = %+v", chk)
	}
	res, err := Resolve(context.Background(), s, p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-from-models" || res.Source != "models.json" {
		t.Fatalf("resolve = %+v err=%v", res, err)
	}
}

func TestLlamaModelsJSONKeyWithoutBaseURL(t *testing.T) {
	orig, ok := Lookup("llama.cpp")
	if !ok {
		t.Fatal("llama.cpp auth missing")
	}
	t.Cleanup(func() {
		RegisterProvider(orig)
		models.ClearOverlays()
	})
	t.Setenv("LLAMA_BASE_URL", "")
	t.Setenv("LLAMA_API_KEY", "from-env")
	loadModelsJSON(t, map[string]any{
		"llama.cpp": map[string]any{"apiKey": "sk-from-models"},
	})
	p, _ := Lookup("llama.cpp")
	res, err := Resolve(context.Background(), Open(t.TempDir()), p, ResolveOpts{})
	if err != nil || res == nil || res.Auth.APIKey != "sk-from-models" || res.Source != "models.json" {
		t.Fatalf("resolve = %+v err=%v", res, err)
	}
	if res.Auth.BaseURL != "" {
		t.Fatalf("base = %q", res.Auth.BaseURL)
	}
}

func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
