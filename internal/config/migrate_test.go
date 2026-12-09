package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func writeSettings(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func settingsDoc(t *testing.T, dir string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("settings json: %v\n%s", err, b)
	}
	return doc
}

func TestLoadQueueModeMigratesInMemoryOnly(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"queueMode":"all","keepMe":true}`)
	path := writeSettings(t, dir, string(raw))

	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SteeringMode != "all" {
		t.Fatalf("steeringMode=%q", cfg.SteeringMode)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("load rewrote file: %s", got)
	}

	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	if _, ok := doc["queueMode"]; ok {
		t.Fatalf("queueMode kept: %#v", doc["queueMode"])
	}
	if doc["steeringMode"] != "all" || doc["keepMe"] != true {
		t.Fatalf("saved=%v", doc)
	}
}

func TestQueueModeKeptWhenSteeringModeSet(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"queueMode":"all","steeringMode":"one-at-a-time"}`)
	path := writeSettings(t, dir, string(raw))

	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SteeringMode != "one-at-a-time" {
		t.Fatalf("steeringMode=%q", cfg.SteeringMode)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("load rewrote file: %s", got)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	if doc["queueMode"] != "all" || doc["steeringMode"] != "one-at-a-time" {
		t.Fatalf("saved queueMode=%#v steeringMode=%#v", doc["queueMode"], doc["steeringMode"])
	}
}

func TestWebsocketsMigratesToTransport(t *testing.T) {
	t.Run("true", func(t *testing.T) {
		dir := t.TempDir()
		raw := []byte(`{"websockets":true}`)
		path := writeSettings(t, dir, string(raw))
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Transport != "websocket" {
			t.Fatalf("transport=%q", cfg.Transport)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, raw) {
			t.Fatalf("load rewrote file: %s", got)
		}
		if err := Save(dir, cfg); err != nil {
			t.Fatal(err)
		}
		doc := settingsDoc(t, dir)
		if _, ok := doc["websockets"]; ok || doc["transport"] != "websocket" {
			t.Fatalf("saved=%v", doc)
		}
	})
	t.Run("false", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, `{"websockets":false}`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Transport != "sse" {
			t.Fatalf("transport=%q", cfg.Transport)
		}
		if err := Save(dir, cfg); err != nil {
			t.Fatal(err)
		}
		doc := settingsDoc(t, dir)
		if _, ok := doc["websockets"]; ok || doc["transport"] != "sse" {
			t.Fatalf("saved=%v", doc)
		}
	})
	t.Run("transport already set", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, `{"websockets":true,"transport":"sse"}`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Transport != "sse" {
			t.Fatalf("transport=%q", cfg.Transport)
		}
		if err := Save(dir, cfg); err != nil {
			t.Fatal(err)
		}
		doc := settingsDoc(t, dir)
		if doc["websockets"] != true || doc["transport"] != "sse" {
			t.Fatalf("saved websockets=%#v transport=%#v", doc["websockets"], doc["transport"])
		}
	})
	t.Run("non-bool", func(t *testing.T) {
		dir := t.TempDir()
		writeSettings(t, dir, `{"websockets":"yes"}`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Transport != "" {
			t.Fatalf("transport=%q", cfg.Transport)
		}
		if err := Save(dir, cfg); err != nil {
			t.Fatal(err)
		}
		doc := settingsDoc(t, dir)
		if doc["websockets"] != "yes" {
			t.Fatalf("websockets=%#v", doc["websockets"])
		}
		if _, ok := doc["transport"]; ok {
			t.Fatalf("transport written: %#v", doc["transport"])
		}
	})
}

func TestSkillsObjectMigrates(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"skills":{"enableSkillCommands":false,"customDirectories":["/tmp/skills"]},"extensions":["-builtin:mcp"]}`)
	path := writeSettings(t, dir, string(raw))
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnableSkillCommands == nil || *cfg.EnableSkillCommands {
		t.Fatalf("enableSkillCommands=%v", cfg.EnableSkillCommands)
	}
	if len(cfg.Skills) != 1 || cfg.Skills[0] != "/tmp/skills" {
		t.Fatalf("skills=%v", cfg.Skills)
	}
	if len(cfg.Extensions) != 1 || cfg.Extensions[0] != "-builtin:mcp" {
		t.Fatalf("extensions=%v", cfg.Extensions)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("load rewrote file: %s", got)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	skills, ok := doc["skills"].([]any)
	if !ok || len(skills) != 1 || skills[0] != "/tmp/skills" {
		t.Fatalf("skills=%#v", doc["skills"])
	}
	if doc["enableSkillCommands"] != false {
		t.Fatalf("enableSkillCommands=%#v", doc["enableSkillCommands"])
	}
	ext, ok := doc["extensions"].([]any)
	if !ok || len(ext) != 1 || ext[0] != "-builtin:mcp" {
		t.Fatalf("extensions=%#v", doc["extensions"])
	}
}

func TestSkillsObjectKeepsTopLevelEnable(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"enableSkillCommands":true,"skills":{"enableSkillCommands":false,"customDirectories":["/tmp/skills"]}}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnableSkillCommands == nil || !*cfg.EnableSkillCommands {
		t.Fatalf("enableSkillCommands=%v", cfg.EnableSkillCommands)
	}
	if len(cfg.Skills) != 1 || cfg.Skills[0] != "/tmp/skills" {
		t.Fatalf("skills=%v", cfg.Skills)
	}
}

func TestSkillsObjectWithoutDirectoriesDeletesKey(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"skills":{"enableSkillCommands":true,"customDirectories":[]},"extensions":["x"]}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnableSkillCommands == nil || !*cfg.EnableSkillCommands {
		t.Fatalf("enableSkillCommands=%v", cfg.EnableSkillCommands)
	}
	if cfg.Skills != nil {
		t.Fatalf("skills=%v", cfg.Skills)
	}
	if len(cfg.Extensions) != 1 || cfg.Extensions[0] != "x" {
		t.Fatalf("extensions=%v", cfg.Extensions)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	if _, ok := doc["skills"]; ok {
		t.Fatalf("skills kept: %#v", doc["skills"])
	}
	if doc["enableSkillCommands"] != true {
		t.Fatalf("enableSkillCommands=%#v", doc["enableSkillCommands"])
	}
}

func TestSkillsObjectNonStringDirectoriesDropped(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"skills":{"customDirectories":["/tmp/skills",1]},"extensions":["x"]}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Skills != nil {
		t.Fatalf("skills=%v", cfg.Skills)
	}
	if len(cfg.Extensions) != 1 || cfg.Extensions[0] != "x" {
		t.Fatalf("extensions=%v", cfg.Extensions)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	if _, ok := doc["skills"]; ok {
		t.Fatalf("skills kept: %#v", doc["skills"])
	}
}

func TestSkillsArrayUnchanged(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"skills":["/tmp/skills"],"extensions":["x"]}`)
	path := writeSettings(t, dir, string(raw))
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Skills) != 1 || cfg.Skills[0] != "/tmp/skills" {
		t.Fatalf("skills=%v", cfg.Skills)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("load rewrote file: %s", got)
	}
}

func TestRetryMaxDelayMigrates(t *testing.T) {
	dir := t.TempDir()
	raw := []byte(`{"retry":{"enabled":false,"maxRetries":1,"baseDelayMs":10,"maxDelayMs":60000}}`)
	path := writeSettings(t, dir, string(raw))
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RetryEnabled() || cfg.RetryMaxRetries() != 1 || cfg.RetryBaseDelayMs() != 10 {
		t.Fatalf("retry enabled=%v max=%d base=%d", cfg.RetryEnabled(), cfg.RetryMaxRetries(), cfg.RetryBaseDelayMs())
	}
	if cfg.Retry.Provider == nil || cfg.Retry.Provider.MaxRetryDelayMs == nil || *cfg.Retry.Provider.MaxRetryDelayMs != 60000 {
		t.Fatalf("provider=%+v", cfg.Retry.Provider)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("load rewrote file: %s", got)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	retry, _ := doc["retry"].(map[string]any)
	if _, ok := retry["maxDelayMs"]; ok {
		t.Fatalf("maxDelayMs kept: %#v", retry["maxDelayMs"])
	}
	provider, _ := retry["provider"].(map[string]any)
	if provider["maxRetryDelayMs"] != float64(60000) {
		t.Fatalf("provider=%#v", provider)
	}
	if retry["enabled"] != false || retry["maxRetries"] != float64(1) || retry["baseDelayMs"] != float64(10) {
		t.Fatalf("retry=%#v", retry)
	}
}

func TestRetryMaxDelayDoesNotOverrideProvider(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"retry":{"maxDelayMs":1000,"provider":{"maxRetryDelayMs":50,"timeoutMs":10}}}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Retry.Provider == nil || cfg.Retry.Provider.MaxRetryDelayMs == nil || *cfg.Retry.Provider.MaxRetryDelayMs != 50 {
		t.Fatalf("provider=%+v", cfg.Retry.Provider)
	}
	if cfg.Retry.Provider.TimeoutMs == nil || *cfg.Retry.Provider.TimeoutMs != 10 {
		t.Fatalf("timeout=%v", cfg.Retry.Provider.TimeoutMs)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	retry, _ := doc["retry"].(map[string]any)
	if _, ok := retry["maxDelayMs"]; ok {
		t.Fatalf("maxDelayMs kept: %#v", retry)
	}
	provider, _ := retry["provider"].(map[string]any)
	if provider["maxRetryDelayMs"] != float64(50) || provider["timeoutMs"] != float64(10) {
		t.Fatalf("provider=%#v", provider)
	}
}

func TestRetryMaxDelayFillsNullProviderValue(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"retry":{"maxDelayMs":1000,"provider":{"maxRetryDelayMs":null,"timeoutMs":10}}}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Retry.Provider == nil || cfg.Retry.Provider.MaxRetryDelayMs == nil || *cfg.Retry.Provider.MaxRetryDelayMs != 1000 {
		t.Fatalf("provider=%+v", cfg.Retry.Provider)
	}
	if cfg.Retry.Provider.TimeoutMs == nil || *cfg.Retry.Provider.TimeoutMs != 10 {
		t.Fatalf("timeout=%v", cfg.Retry.Provider.TimeoutMs)
	}
}

func TestRetryNonNumberMaxDelayDroppedOnSave(t *testing.T) {
	dir := t.TempDir()
	writeSettings(t, dir, `{"retry":{"enabled":false,"maxDelayMs":"slow"}}`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Retry.Provider != nil {
		t.Fatalf("provider=%+v", cfg.Retry.Provider)
	}
	if cfg.RetryEnabled() {
		t.Fatal("enabled")
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	retry, _ := doc["retry"].(map[string]any)
	if _, ok := retry["maxDelayMs"]; ok {
		t.Fatalf("maxDelayMs kept: %#v", retry)
	}
	if retry["enabled"] != false {
		t.Fatalf("enabled=%#v", retry["enabled"])
	}
}

func TestApplyProjectMigratesLegacyKeysWithoutWriting(t *testing.T) {
	cwd := t.TempDir()
	dir := ProjectDir(cwd)
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`{"queueMode":"all","websockets":false,"skills":{"enableSkillCommands":false,"customDirectories":["/tmp/skills"]},"extensions":["-builtin:mcp"],"retry":{"maxDelayMs":1500}}`)
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := ApplyProject(user, cwd, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.SteeringMode != "all" || got.Transport != "sse" {
		t.Fatalf("steering=%q transport=%q", got.SteeringMode, got.Transport)
	}
	if got.EnableSkillCommands == nil || *got.EnableSkillCommands {
		t.Fatalf("enableSkillCommands=%v", got.EnableSkillCommands)
	}
	if len(got.Skills) != 1 || got.Skills[0] != "/tmp/skills" {
		t.Fatalf("skills=%v", got.Skills)
	}
	if len(got.Extensions) != 1 || got.Extensions[0] != "-builtin:mcp" {
		t.Fatalf("extensions=%v", got.Extensions)
	}
	if got.Retry.Provider == nil || got.Retry.Provider.MaxRetryDelayMs == nil || *got.Retry.Provider.MaxRetryDelayMs != 1500 {
		t.Fatalf("provider=%+v", got.Retry.Provider)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, raw) {
		t.Fatalf("project file rewritten: %s", after)
	}

	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, loaded); err != nil {
		t.Fatal(err)
	}
	doc := settingsDoc(t, dir)
	if _, ok := doc["queueMode"]; ok {
		t.Fatalf("queueMode kept: %#v", doc["queueMode"])
	}
	if _, ok := doc["websockets"]; ok {
		t.Fatalf("websockets kept: %#v", doc["websockets"])
	}
	if doc["steeringMode"] != "all" || doc["transport"] != "sse" || doc["enableSkillCommands"] != false {
		t.Fatalf("saved=%v", doc)
	}
	retry, _ := doc["retry"].(map[string]any)
	if _, ok := retry["maxDelayMs"]; ok {
		t.Fatalf("maxDelayMs kept: %#v", retry)
	}
	provider, _ := retry["provider"].(map[string]any)
	if provider["maxRetryDelayMs"] != float64(1500) {
		t.Fatalf("provider=%#v", provider)
	}
}
