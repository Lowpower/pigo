package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Provider != "anthropic" {
		t.Errorf("provider: got %q, want %q", cfg.Provider, "anthropic")
	}
	if cfg.Model != "claude-opus-5-5" {
		t.Errorf("model: got %q, want %q", cfg.Model, "claude-opus-5-5")
	}
	if cfg.Theme != "system" {
		t.Errorf("theme: got %q, want %q", cfg.Theme, "system")
	}
	if cfg.Thinking != "medium" {
		t.Errorf("thinking: got %q, want %q", cfg.Thinking, "medium")
	}
}

func TestLoadThinkingOffPreserved(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"thinking":"off"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Thinking != "off" {
		t.Fatalf("thinking=%q, want off", cfg.Thinking)
	}
}

func TestLoadEnvOverride(t *testing.T) {
	t.Setenv("PIGO_PROVIDER", "openai")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load returned error: %v", err)
	}
	if cfg.Provider != "openai" {
		t.Errorf("provider: got %q, want %q", cfg.Provider, "openai")
	}
}

func TestLoadSettingsStripsBOM(t *testing.T) {
	dir := t.TempDir()
	raw := "\ufeff" + `{
  "theme": "light",
  "defaultThinkingLevel": "high",
  "packages": ["npm:@foo/bar"],
  "keepMe": true
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "light" {
		t.Fatalf("theme=%q", cfg.Theme)
	}
	if cfg.Thinking != "high" {
		t.Fatalf("thinking=%q, want defaultThinkingLevel", cfg.Thinking)
	}
	if len(cfg.Packages) != 1 || cfg.Packages[0].Source != "npm:@foo/bar" {
		t.Fatalf("packages=%+v", cfg.Packages)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(string(b), "\ufeff") {
		t.Fatalf("save wrote a BOM: %q", b[:3])
	}
	if !strings.Contains(string(b), `"keepMe": true`) || !strings.Contains(string(b), `"theme": "light"`) {
		t.Fatalf("saved file dropped keys: %s", b)
	}
}

func TestLoadSettingsKeyNames(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"defaultProvider":"openai","defaultModel":"gpt-4o","theme":"light"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ResolvedProvider() != "openai" || cfg.ResolvedModel() != "gpt-4o" || cfg.Theme != "light" {
		t.Fatalf("got provider=%s model=%s theme=%s", cfg.ResolvedProvider(), cfg.ResolvedModel(), cfg.Theme)
	}
}

func TestLoadContainerSettings(t *testing.T) {
	dir := t.TempDir()
	body := `{"container":{"image":"alpine:3","mounts":[{"host":"/tmp/data","container":"/data"}],"env":["TERM"],"network":true}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ContainerImage() != "alpine:3" {
		t.Fatalf("image=%q", cfg.ContainerImage())
	}
	if len(cfg.Container.Mounts) != 1 || cfg.Container.Mounts[0].Host != "/tmp/data" {
		t.Fatalf("mounts=%+v", cfg.Container.Mounts)
	}
	if len(cfg.Container.Env) != 1 || cfg.Container.Env[0] != "TERM" {
		t.Fatalf("env=%v", cfg.Container.Env)
	}
	if !cfg.ContainerNetwork() {
		t.Fatal("expected container.network true")
	}
}

func TestLoadRetryDefaultsAndOverride(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.RetryEnabled() || cfg.RetryMaxRetries() != 3 || cfg.RetryBaseDelayMs() != 2000 {
		t.Fatalf("defaults enabled=%v max=%d delay=%d", cfg.RetryEnabled(), cfg.RetryMaxRetries(), cfg.RetryBaseDelayMs())
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"retry":{"enabled":false,"maxRetries":0,"baseDelayMs":50}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RetryEnabled() || cfg.RetryMaxRetries() != 0 || cfg.RetryBaseDelayMs() != 50 {
		t.Fatalf("override enabled=%v max=%d delay=%d", cfg.RetryEnabled(), cfg.RetryMaxRetries(), cfg.RetryBaseDelayMs())
	}
}

func TestLoadThinkingAndIdleTimeout(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPIdleTimeout() != 5*time.Minute {
		t.Fatalf("default idle = %s", cfg.HTTPIdleTimeout())
	}
	dir := t.TempDir()
	raw := `{"thinkingBudgets":{"high":42},"modelThinkingLevels":{"openai/gpt-4o":"low"},"httpIdleTimeoutMs":0}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThinkingBudgets["high"] != 42 {
		t.Fatalf("budgets=%v", cfg.ThinkingBudgets)
	}
	if cfg.ModelThinkingLevel("openai", "gpt-4o") != "low" {
		t.Fatalf("level=%q", cfg.ModelThinkingLevel("openai", "gpt-4o"))
	}
	if cfg.HTTPIdleTimeout() != 0 {
		t.Fatalf("0 should disable timeout, got %s", cfg.HTTPIdleTimeout())
	}
}

func TestThinkingDisplayLoadSaveAndProjectOverlay(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"thinkingDisplay":"omitted"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThinkingDisplay != "omitted" {
		t.Fatalf("display=%q", cfg.ThinkingDisplay)
	}
	cfg.ThinkingDisplay = "summarized"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ThinkingDisplay != "summarized" {
		t.Fatalf("saved display=%q", cfg.ThinkingDisplay)
	}

	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"thinkingDisplay":"omitted"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ApplyProject(cfg, cwd, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.ThinkingDisplay != "omitted" {
		t.Fatalf("project display=%q", got.ThinkingDisplay)
	}
}

func TestLoadTreeSettings(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DoubleEscape() != "tree" || cfg.TreeFilter() != "default" || cfg.BranchSummarySkipPrompt() {
		t.Fatalf("defaults escape=%s filter=%s skip=%v", cfg.DoubleEscape(), cfg.TreeFilter(), cfg.BranchSummarySkipPrompt())
	}
	dir := t.TempDir()
	raw := `{"doubleEscapeAction":"none","treeFilterMode":"user-only","branchSummary":{"skipPrompt":true,"reserveTokens":100}}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DoubleEscape() != "none" || cfg.TreeFilter() != "user-only" || !cfg.BranchSummarySkipPrompt() || cfg.BranchSummaryReserveTokens() != 100 {
		t.Fatalf("got escape=%s filter=%s skip=%v reserve=%d", cfg.DoubleEscape(), cfg.TreeFilter(), cfg.BranchSummarySkipPrompt(), cfg.BranchSummaryReserveTokens())
	}
}

func TestLoadPackagesAndMergeSave(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "defaultProvider": "openai",
  "defaultModel": "gpt-4o",
  "theme": "light",
  "packages": ["npm:@foo/bar", {"source": "git:github.com/a/b", "extensions": ["bin/x"]}],
  "extensions": ["./local.js"],
  "customKeep": true
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Packages) != 2 || cfg.Packages[0].Source != "npm:@foo/bar" {
		t.Fatalf("packages=%+v", cfg.Packages)
	}
	if !cfg.Packages[1].Filtered() || len(cfg.Packages[1].Extensions) != 1 {
		t.Fatalf("filtered entry=%+v", cfg.Packages[1])
	}
	if len(cfg.Extensions) != 1 {
		t.Fatalf("extensions=%v", cfg.Extensions)
	}
	cfg.Theme = "dark"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"customKeep"`) {
		t.Fatalf("lost extra key: %s", s)
	}
	if !strings.Contains(s, "npm:@foo/bar") || !strings.Contains(s, `"dark"`) {
		t.Fatalf("missing merged fields: %s", s)
	}
}

func TestSaveDoesNotPersistSessionOnlyModel(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{DefaultProvider: "openai", DefaultModel: "gpt-4o", Provider: "anthropic", Model: "claude-haiku-4", Theme: "default"}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DefaultProvider != "openai" || loaded.DefaultModel != "gpt-4o" {
		t.Fatalf("saved default = %s/%s", loaded.DefaultProvider, loaded.DefaultModel)
	}
	if loaded.ResolvedProvider() != "openai" || loaded.ResolvedModel() != "gpt-4o" {
		t.Fatalf("load should restore the saved default as current, got %s/%s", loaded.ResolvedProvider(), loaded.ResolvedModel())
	}
}

func TestExternalEditorCommand(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	cfg := Config{}
	if got := cfg.ExternalEditorCommand(); got != "nano" && got != "notepad" {
		t.Fatalf("default editor = %q", got)
	}
	t.Setenv("EDITOR", "vim")
	if got := cfg.ExternalEditorCommand(); got != "vim" {
		t.Fatalf("EDITOR = %q", got)
	}
	t.Setenv("VISUAL", "emacs")
	if got := cfg.ExternalEditorCommand(); got != "emacs" {
		t.Fatalf("VISUAL = %q", got)
	}
	cfg.ExternalEditor = "code --wait"
	if got := cfg.ExternalEditorCommand(); got != "code --wait" {
		t.Fatalf("settings override = %q", got)
	}
}

func TestLoadTerminalShowImages(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.ShowImages() {
		t.Fatal("showImages should default to true")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"terminal":{"showImages":false}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ShowImages() {
		t.Fatal("showImages=false should stick")
	}
}

func TestLoadBlockImages(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.BlockImages() {
		t.Fatal("blockImages should default to false")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"images":{"blockImages":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.BlockImages() {
		t.Fatal("blockImages=true should stick")
	}
}

func TestSavePreservesTerminalShowImages(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"terminal":{"showImages":false,"keepMe":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"showImages": false`) {
		t.Fatalf("lost showImages: %s", s)
	}
	if !strings.Contains(s, `"keepMe"`) {
		t.Fatalf("lost extra terminal key: %s", s)
	}
}

func TestLoadMarkdownMermaid(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MermaidMode() != "streaming" {
		t.Fatalf("default mermaid = %q", cfg.MermaidMode())
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"markdown":{"mermaid":"off"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MermaidMode() != "off" {
		t.Fatalf("loaded %q", cfg.MermaidMode())
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"markdown":{"mermaid":"sometimes"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MermaidMode() != "streaming" {
		t.Fatalf("invalid should fall back, got %q", cfg.MermaidMode())
	}
}

func TestSavePreservesMarkdownMermaid(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"markdown":{"mermaid":"final","keepMe":true}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"mermaid": "final"`) {
		t.Fatalf("lost mermaid: %s", s)
	}
	if !strings.Contains(s, `"keepMe"`) {
		t.Fatalf("lost extra markdown key: %s", s)
	}
}

func TestLoadTuiMode(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TuiMode() != "fullscreen" || cfg.FullscreenExit() != "transcript" {
		t.Fatalf("defaults mode=%s exit=%s", cfg.TuiMode(), cfg.FullscreenExit())
	}
	regularDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(regularDir, "settings.json"), []byte(`{"tuiMode":"regular"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(regularDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TuiMode() != "regular" {
		t.Fatalf("explicit regular mode=%s", cfg.TuiMode())
	}
	dir := t.TempDir()
	raw := `{"tuiMode":"fullscreen","fullscreenExitOutput":"resume-hint"}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TuiMode() != "fullscreen" || cfg.FullscreenExit() != "resume-hint" {
		t.Fatalf("got mode=%s exit=%s", cfg.TuiMode(), cfg.FullscreenExit())
	}
}

func TestLoadAndSaveExternalEditor(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"externalEditor":"hx"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ExternalEditor != "hx" {
		t.Fatalf("loaded %q", cfg.ExternalEditor)
	}
	cfg.ExternalEditor = "nvim"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"externalEditor": "nvim"`) {
		t.Fatalf("saved: %s", b)
	}
}

func TestLoadAndSaveSelfUpdateCommand(t *testing.T) {
	dir := t.TempDir()
	raw := `{"selfUpdateCommand":["mise","use","-g","pigo@{version}"]}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PIGO_SELF_UPDATE_COMMAND", "ignored because Load does not apply this env")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(cfg.SelfUpdateCommand, " ") != "mise use -g pigo@{version}" {
		t.Fatalf("loaded %v", cfg.SelfUpdateCommand)
	}
	cfg.SelfUpdateCommand = []string{"nix", "profile", "upgrade", "pigo"}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"selfUpdateCommand"`) || !strings.Contains(string(b), `"nix"`) {
		t.Fatalf("saved: %s", b)
	}
}

func TestChangelogSettings(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"lastChangelogVersion":"0.0.0","collapseChangelog":true,"enableInstallTelemetry":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LastChangelogVersion != "0.0.0" || !cfg.CollapsedChangelog() || cfg.InstallTelemetryEnabled() {
		t.Fatalf("got last=%q collapse=%v tel=%v", cfg.LastChangelogVersion, cfg.CollapsedChangelog(), cfg.InstallTelemetryEnabled())
	}
	fresh, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if fresh.LastChangelogVersion != "" || fresh.CollapsedChangelog() || !fresh.InstallTelemetryEnabled() {
		t.Fatalf("defaults last=%q collapse=%v tel=%v", fresh.LastChangelogVersion, fresh.CollapsedChangelog(), fresh.InstallTelemetryEnabled())
	}
}

func TestDefaultToolsLoadAndSave(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.InitialBuiltinTools(); strings.Join(got, ",") != "read,bash,edit,write" {
		t.Fatalf("unset defaultTools = %v", got)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"defaultTools":["grep","find"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.InitialBuiltinTools(); strings.Join(got, ",") != "grep,find" {
		t.Fatalf("loaded = %v", got)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"defaultTools"`) || !strings.Contains(string(b), `"grep"`) {
		t.Fatalf("saved: %s", b)
	}
	emptyDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(emptyDir, "settings.json"), []byte(`{"defaultTools":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(emptyDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultTools == nil || len(*cfg.DefaultTools) != 0 {
		t.Fatalf("empty list should be set, got %v", cfg.DefaultTools)
	}
	if n := len(cfg.InitialBuiltinTools()); n != 0 {
		t.Fatalf("empty defaultTools should yield no builtins, n=%d", n)
	}
}

func TestCodemodeSettings(t *testing.T) {
	fresh, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if fresh.CodemodeMode() != "on" || fresh.CodemodeInlineBudget() != 3000 {
		t.Fatalf("defaults mode=%s budget=%d", fresh.CodemodeMode(), fresh.CodemodeInlineBudget())
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"codemode":{"mode":"only","inlineBudget":0}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CodemodeMode() != "only" || cfg.CodemodeInlineBudget() != 0 {
		t.Fatalf("loaded mode=%s budget=%d", cfg.CodemodeMode(), cfg.CodemodeInlineBudget())
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	again, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.CodemodeMode() != "only" || again.CodemodeInlineBudget() != 0 {
		t.Fatalf("saved mode=%s budget=%d", again.CodemodeMode(), again.CodemodeInlineBudget())
	}
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "settings.json"), []byte(`{"codemode":{"mode":"sideways"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(bad)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CodemodeMode() != "on" {
		t.Fatalf("invalid mode %s", cfg.CodemodeMode())
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(ProjectDir(cwd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ProjectDir(cwd), "settings.json"), []byte(`{"codemode":{"mode":"only"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	over, err := ApplyProject(fresh, cwd, true)
	if err != nil {
		t.Fatal(err)
	}
	if over.CodemodeMode() != "only" || over.CodemodeInlineBudget() != 3000 {
		t.Fatalf("overlay mode=%s budget=%d", over.CodemodeMode(), over.CodemodeInlineBudget())
	}
}

func TestLoadNestedCompactionAndThinkingAlias(t *testing.T) {
	dir := t.TempDir()
	raw := `{"compaction":{"enabled":false,"reserveTokens":1,"keepRecentTokens":2},"defaultThinkingLevel":"high","sessionDir":"/tmp/sessions","quietStartup":true,"httpProxy":"http://127.0.0.1:9","enableSkillCommands":false,"enabledModels":["openai/*"]}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.CompactionEnabled() || cfg.ReserveTokens != 1 || cfg.KeepRecentTokens != 2 {
		t.Fatalf("compaction enabled=%v reserve=%d keep=%d", cfg.CompactionEnabled(), cfg.ReserveTokens, cfg.KeepRecentTokens)
	}
	if cfg.Thinking != "high" {
		t.Fatalf("thinking=%q", cfg.Thinking)
	}
	if cfg.SessionDir != "/tmp/sessions" || !cfg.QuietStartup() || cfg.HTTPProxy != "http://127.0.0.1:9" {
		t.Fatalf("sessionDir=%q quiet=%v proxy=%q", cfg.SessionDir, cfg.QuietStartup(), cfg.HTTPProxy)
	}
	if cfg.SkillCommandsEnabled() {
		t.Fatal("enableSkillCommands=false")
	}
	if len(cfg.EnabledModels) != 1 || cfg.EnabledModels[0] != "openai/*" {
		t.Fatalf("enabledModels=%v", cfg.EnabledModels)
	}
}

func TestApplyProjectOverlayAndUntrusted(t *testing.T) {
	agent := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "settings.json"), []byte(`{"theme":"dark","thinking":"low","keepMe":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"theme":"light","compaction":{"enabled":false}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	base, err := Load(agent)
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := ApplyProject(base, cwd, true)
	if err != nil {
		t.Fatal(err)
	}
	if trusted.Theme != "light" || trusted.CompactionEnabled() {
		t.Fatalf("trusted theme=%s compact=%v", trusted.Theme, trusted.CompactionEnabled())
	}
	untrusted, err := ApplyProject(base, cwd, false)
	if err != nil {
		t.Fatal(err)
	}
	if untrusted.Theme != "dark" || !untrusted.CompactionEnabled() {
		t.Fatalf("untrusted theme=%s compact=%v", untrusted.Theme, untrusted.CompactionEnabled())
	}
}

func TestSaveWritesNestedCompactionAndKeepsUnknown(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"keepMe":true,"compactionEnabled":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	off := false
	cfg.CompactionOn = &off
	cfg.ReserveTokens = 3
	cfg.KeepRecentTokens = 4
	cfg.SessionDir = "/s"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.Contains(s, `"keepMe"`) || !strings.Contains(s, `"compaction"`) || !strings.Contains(s, `"sessionDir"`) {
		t.Fatalf("saved: %s", s)
	}
}

func TestEnabledModelsThreeStates(t *testing.T) {
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnabledModels != nil {
		t.Fatalf("missing file: %v", cfg.EnabledModels)
	}

	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"enabledModels":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnabledModels == nil || len(cfg.EnabledModels) != 0 {
		t.Fatalf("empty array: %#v", cfg.EnabledModels)
	}

	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"enabledModels":null}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnabledModels != nil {
		t.Fatalf("null: %#v", cfg.EnabledModels)
	}
	cfg.Theme = "dark"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), `"enabledModels"`) {
		t.Fatalf("saving unrelated change rewrote null enabledModels: %s", b)
	}

	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"enabledModels":["anthropic/claude-sonnet-4"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.EnabledModels) != 1 || cfg.EnabledModels[0] != "anthropic/claude-sonnet-4" {
		t.Fatalf("list: %#v", cfg.EnabledModels)
	}
}

func TestSaveEnabledModelsDeleteAndKeep(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{DefaultProvider: "openai", DefaultModel: "gpt-4o", Theme: "default", EnabledModels: []string{"openai/gpt-4o"}}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"enabledModels"`) || !strings.Contains(string(b), "openai/gpt-4o") {
		t.Fatalf("write: %s", b)
	}
	cfg.Theme = "dark"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"enabledModels"`) || !strings.Contains(string(b), `"dark"`) {
		t.Fatalf("preserve: %s", b)
	}
	cfg.EnabledModels = nil
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "enabledModels") {
		t.Fatalf("delete: %s", b)
	}
}

func TestSaveEnabledModelsEmptyArray(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Theme: "default", EnabledModels: []string{}}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"enabledModels"`) {
		t.Fatalf("empty array should write the key: %s", b)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.EnabledModels == nil {
		t.Fatal("empty array loaded as nil")
	}
}

func TestLoadRetryProviderAndDisplaySettings(t *testing.T) {
	dir := t.TempDir()
	raw := `{
  "retry":{"enabled":true,"maxRetries":2,"baseDelayMs":10,"provider":{"timeoutMs":1000,"maxRetries":4,"maxRetryDelayMs":60000}},
  "terminal":{"showImages":true,"imageWidthCells":80,"hyperlinks":"auto"},
  "images":{"blockImages":false,"autoResize":false},
  "markdown":{"mermaid":"final","codeBlockIndent":"\t"}
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Retry.Provider == nil || cfg.Retry.Provider.TimeoutMs == nil || *cfg.Retry.Provider.TimeoutMs != 1000 {
		t.Fatalf("retry.provider=%+v", cfg.Retry.Provider)
	}
	if cfg.Retry.Provider.MaxRetries == nil || *cfg.Retry.Provider.MaxRetries != 4 {
		t.Fatalf("provider.maxRetries=%v", cfg.Retry.Provider.MaxRetries)
	}
	if cfg.Terminal.ImageWidthCells == nil || *cfg.Terminal.ImageWidthCells != 80 {
		t.Fatalf("imageWidthCells=%v", cfg.Terminal.ImageWidthCells)
	}
	if cfg.Terminal.Hyperlinks != "auto" {
		t.Fatalf("hyperlinks=%v", cfg.Terminal.Hyperlinks)
	}
	if cfg.Images.AutoResize == nil || *cfg.Images.AutoResize {
		t.Fatalf("autoResize=%v", cfg.Images.AutoResize)
	}
	if cfg.Markdown.CodeBlockIndent != "\t" {
		t.Fatalf("codeBlockIndent=%q", cfg.Markdown.CodeBlockIndent)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"timeoutMs"`, `"imageWidthCells"`, `"hyperlinks"`, `"autoResize"`, `"codeBlockIndent"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
}

func TestLoadCompactionModelOverridesRetryCapAndWarnings(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RetryMaxAgentDelayMs() != 60000 {
		t.Fatalf("default cap=%d", cfg.RetryMaxAgentDelayMs())
	}
	if cfg.CapRetryDelayMs(90000) != 60000 {
		t.Fatalf("uncapped 90s should clamp to 60s, got %d", cfg.CapRetryDelayMs(90000))
	}
	if !cfg.AnthropicExtraUsageWarning() {
		t.Fatal("warning default true")
	}
	if cfg.CompactionReserveTokens("anthropic", "claude-sonnet-4") != 16384 {
		t.Fatalf("default reserve=%d", cfg.CompactionReserveTokens("anthropic", "claude-sonnet-4"))
	}

	dir := t.TempDir()
	raw := `{
  "retry": {"maxAgentDelayMs": 5000},
  "warnings": {"anthropicExtraUsage": false},
  "compaction": {
    "reserveTokens": 1000,
    "keepRecentTokens": 2000,
    "modelOverrides": {
      "anthropic/claude-opus-4": {"reserveTokens": 4000, "keepRecentTokens": 150}
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RetryMaxAgentDelayMs() != 5000 || cfg.CapRetryDelayMs(90000) != 5000 {
		t.Fatalf("cap=%d clamped=%d", cfg.RetryMaxAgentDelayMs(), cfg.CapRetryDelayMs(90000))
	}
	if cfg.AnthropicExtraUsageWarning() {
		t.Fatal("warning should be off")
	}
	if cfg.CompactionReserveTokens("openai", "gpt-4o") != 1000 {
		t.Fatalf("global reserve=%d", cfg.CompactionReserveTokens("openai", "gpt-4o"))
	}
	if cfg.CompactionReserveTokens("anthropic", "claude-opus-4") != 4000 {
		t.Fatalf("override reserve=%d", cfg.CompactionReserveTokens("anthropic", "claude-opus-4"))
	}
	if cfg.CompactionKeepRecentTokens("anthropic", "claude-opus-4") != 150 {
		t.Fatalf("override keep=%d", cfg.CompactionKeepRecentTokens("anthropic", "claude-opus-4"))
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{`"maxAgentDelayMs"`, `"modelOverrides"`, `"anthropicExtraUsage"`} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
}

func TestLoadFullscreenWheelScrollLines(t *testing.T) {
	var unset Config
	if n, auto := unset.WheelScrollLines(); !auto || n != 0 {
		t.Fatalf("unset = %d auto=%v", n, auto)
	}

	auto := Config{FullscreenWheelScrollLines: "auto"}
	if n, isAuto := auto.WheelScrollLines(); !isAuto || n != 0 {
		t.Fatalf("auto = %d auto=%v", n, isAuto)
	}
	bad := Config{FullscreenWheelScrollLines: "nope"}
	if _, isAuto := bad.WheelScrollLines(); !isAuto {
		t.Fatal("unrecognized wheel setting should be auto")
	}
	half := Config{FullscreenWheelScrollLines: 0.5}
	if n, isAuto := half.WheelScrollLines(); isAuto || n != 1 {
		t.Fatalf("0.5 = %d auto=%v", n, isAuto)
	}
	frac := Config{FullscreenWheelScrollLines: 3.7}
	if n, isAuto := frac.WheelScrollLines(); isAuto || n != 3 {
		t.Fatalf("3.7 = %d auto=%v", n, isAuto)
	}
	wide := Config{FullscreenWheelScrollLines: 150}
	if n, isAuto := wide.WheelScrollLines(); isAuto || n != 100 {
		t.Fatalf("150 = %d auto=%v", n, isAuto)
	}

	dir := t.TempDir()
	raw := `{"fullscreenWheelScrollLines":3}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, isAuto := cfg.WheelScrollLines(); isAuto || n != 3 {
		t.Fatalf("loaded = %d auto=%v", n, isAuto)
	}
	cfg.FullscreenWheelScrollLines = 150.9
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"fullscreenWheelScrollLines": 100`) {
		t.Fatalf("saved = %s", b)
	}
	loaded, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n, isAuto := loaded.WheelScrollLines(); isAuto || n != 100 {
		t.Fatalf("reloaded = %d auto=%v", n, isAuto)
	}
}

func TestLoadFullscreenScrollbarModes(t *testing.T) {
	var unset Config
	if unset.ScrollbarMode() != "auto" || !unset.ScrollbarEnabled() || unset.ScrollbarVisible(0) || !unset.ScrollbarVisible(2) {
		t.Fatal("unset scrollbar should act as auto")
	}
	off := Config{FullscreenScrollbar: false}
	if off.ScrollbarMode() != "hidden" || off.ScrollbarEnabled() || off.ScrollbarVisible(3) {
		t.Fatal("bool false should hide")
	}
	on := Config{FullscreenScrollbar: true}
	if on.ScrollbarMode() != "always" || !on.ScrollbarVisible(0) {
		t.Fatal("bool true should stay always")
	}
	bad := Config{FullscreenScrollbar: "nope"}
	if bad.ScrollbarMode() != "always" {
		t.Fatal("unrecognized scrollbar should stay always")
	}
	auto := Config{FullscreenScrollbar: "auto"}
	if auto.ScrollbarMode() != "auto" || !auto.ScrollbarEnabled() {
		t.Fatal("auto should be enabled")
	}
	if auto.ScrollbarVisible(0) || !auto.ScrollbarVisible(2) {
		t.Fatal("auto visible only when scrolled")
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"fullscreenScrollbar":"hidden"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ScrollbarMode() != "hidden" {
		t.Fatalf("loaded mode=%s", cfg.ScrollbarMode())
	}
}

func TestLoadContextWindowUnsetAndLegacyDefault(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ContextWindow != 0 {
		t.Fatalf("missing contextWindow = %d, want 0", cfg.ContextWindow)
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"contextWindow":200000}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ContextWindow != 0 {
		t.Fatalf("legacy 200000 = %d, want unset", cfg.ContextWindow)
	}
}

func TestLoadContextWindowExplicit(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"contextWindow":32768}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ContextWindow != 32768 {
		t.Fatalf("contextWindow = %d, want 32768", cfg.ContextWindow)
	}
}

func TestLoadContextWindowFromEnv(t *testing.T) {
	t.Setenv("PIGO_CONTEXTWINDOW", "32768")
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ContextWindow != 32768 {
		t.Fatalf("env contextWindow = %d, want 32768", cfg.ContextWindow)
	}

	t.Setenv("PIGO_CONTEXTWINDOW", "200000")
	cfg, err = Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ContextWindow != 0 {
		t.Fatalf("env legacy default = %d, want unset", cfg.ContextWindow)
	}
}

func TestSaveContextWindowOmitAndWrite(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"contextWindow":200000,"keepMe":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "contextWindow") {
		t.Fatalf("unset contextWindow should be removed: %s", s)
	}
	if !strings.Contains(s, `"keepMe"`) {
		t.Fatalf("lost extra key: %s", s)
	}

	cfg.ContextWindow = 32768
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"contextWindow": 32768`) {
		t.Fatalf("explicit contextWindow missing: %s", b)
	}
}

func TestSessionShareDestinationLoadSave(t *testing.T) {
	cfg, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionShareDestination != "" || cfg.ShareDestination() != "auto" {
		t.Fatalf("missing file dest=%q effective=%q", cfg.SessionShareDestination, cfg.ShareDestination())
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"theme":"dark"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionShareDestination != "" || cfg.ShareDestination() != "auto" {
		t.Fatalf("missing key dest=%q effective=%q", cfg.SessionShareDestination, cfg.ShareDestination())
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "sessionShareDestination") {
		t.Fatalf("unset destination should not be written: %s", b)
	}

	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"sessionShareDestination":"gist"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.SessionShareDestination != "gist" || cfg.ShareDestination() != "gist" {
		t.Fatalf("loaded=%q", cfg.SessionShareDestination)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"sessionShareDestination": "gist"`) {
		t.Fatalf("saved: %s", b)
	}

	cfg.SessionShareDestination = "auto"
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"sessionShareDestination": "auto"`) {
		t.Fatalf("explicit auto missing: %s", b)
	}
}

func TestSessionShareDestinationRejectsInvalid(t *testing.T) {
	for _, raw := range []string{
		`{"sessionShareDestination":"nope"}`,
		`{"sessionShareDestination":""}`,
		`{"sessionShareDestination":null}`,
		`{"sessionShareDestination":"Auto"}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "sessionShareDestination") {
			t.Fatalf("raw %s err=%v", raw, err)
		}
	}
}

func TestApplyProjectSessionShareDestination(t *testing.T) {
	user := Config{SessionShareDestination: "radius"}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cwd, ".pigo", "settings.json")
	if err := os.WriteFile(path, []byte(`{"sessionShareDestination":"gist"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	untrusted, err := ApplyProject(user, cwd, false)
	if err != nil {
		t.Fatal(err)
	}
	if untrusted.ShareDestination() != "radius" {
		t.Fatalf("untrusted dest=%q", untrusted.ShareDestination())
	}
	got, err := ApplyProject(user, cwd, true)
	if err != nil {
		t.Fatal(err)
	}
	if got.ShareDestination() != "gist" {
		t.Fatalf("trusted dest=%q", got.ShareDestination())
	}
	if err := os.WriteFile(path, []byte(`{"sessionShareDestination":"nope"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProject(user, cwd, true); err == nil || !strings.Contains(err.Error(), "sessionShareDestination") {
		t.Fatalf("invalid project err=%v", err)
	}
}

func TestLoadQuietStartupModes(t *testing.T) {
	cases := []struct {
		raw     string
		header  bool
		details bool
		quiet   bool
		saved   string
	}{
		{raw: `{}`, header: true, details: true},
		{raw: `{"quietStartup":false}`, header: true, details: true, saved: `"quietStartup": false`},
		{raw: `{"quietStartup":true}`, header: false, details: false, quiet: true, saved: `"quietStartup": true`},
		{raw: `{"quietStartup":"header"}`, header: true, details: false, saved: `"quietStartup": "header"`},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(tc.raw), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("raw %s: %v", tc.raw, err)
		}
		if cfg.ShowStartupHeader() != tc.header || cfg.ShowStartupDetails() != tc.details || cfg.QuietStartup() != tc.quiet {
			t.Fatalf("raw %s header=%v details=%v quiet=%v", tc.raw, cfg.ShowStartupHeader(), cfg.ShowStartupDetails(), cfg.QuietStartup())
		}
		if tc.saved == "" {
			continue
		}
		if err := Save(dir, cfg); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), tc.saved) {
			t.Fatalf("raw %s saved %s", tc.raw, b)
		}
	}
}

func TestLoadQuietStartupRejectsInvalid(t *testing.T) {
	for _, raw := range []string{
		`{"quietStartup":"yes"}`,
		`{"quietStartup":"true"}`,
		`{"quietStartup":"Header"}`,
		`{"quietStartup":1}`,
		`{"quietStartup":null}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "quietStartup") {
			t.Fatalf("raw %s err=%v", raw, err)
		}
	}
}

func TestApplyProjectQuietStartupHeader(t *testing.T) {
	user := Config{QuietStartupFlag: true}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cwd, ".pigo", "settings.json")
	if err := os.WriteFile(path, []byte(`{"quietStartup":"header"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	untrusted, err := ApplyProject(user, cwd, false)
	if err != nil {
		t.Fatal(err)
	}
	if untrusted.ShowStartupHeader() || !untrusted.QuietStartup() {
		t.Fatalf("untrusted quiet=%v header=%v", untrusted.QuietStartup(), untrusted.ShowStartupHeader())
	}
	got, err := ApplyProject(user, cwd, true)
	if err != nil {
		t.Fatal(err)
	}
	if !got.ShowStartupHeader() || got.ShowStartupDetails() || got.QuietStartup() {
		t.Fatalf("trusted header=%v details=%v quiet=%v flag=%#v", got.ShowStartupHeader(), got.ShowStartupDetails(), got.QuietStartup(), got.QuietStartupFlag)
	}
	if err := os.WriteFile(path, []byte(`{"theme":"light","quietStartup":"yes"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyProject(user, cwd, true); err == nil || !strings.Contains(err.Error(), "quietStartup") {
		t.Fatalf("invalid project err=%v", err)
	}
}

func TestSaveKeepsSchema(t *testing.T) {
	dir := t.TempDir()
	const schema = "https://raw.githubusercontent.com/Lowpower/pigo/main/docs/schemas/settings.schema.json"
	raw := `{
  "$schema": "` + schema + `",
  "theme": "light",
  "keepMe": true
}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "light" {
		t.Fatalf("theme=%q", cfg.Theme)
	}
	if err := Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), schema) || !strings.Contains(string(b), `"keepMe": true`) {
		t.Fatalf("save dropped $schema or keepMe: %s", b)
	}
}
