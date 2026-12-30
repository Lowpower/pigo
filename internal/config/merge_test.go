package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mustApplyProject(t *testing.T, user Config, cwd string, trusted bool) Config {
	t.Helper()
	got, err := ApplyProject(user, cwd, trusted)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestApplyProjectStripsBOM(t *testing.T) {
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := "\ufeff" + `{"theme":"light","shellPath":"/bin/custom-bash"}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if got.Theme != "light" || got.ShellPath != "/bin/custom-bash" {
		t.Fatalf("theme=%q shellPath=%q", got.Theme, got.ShellPath)
	}
}

func TestApplyProjectOverlaysTrustedSettings(t *testing.T) {
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if user.BlockImages() {
		t.Fatal("user default blockImages")
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"defaultTools":["grep"],"images":{"blockImages":true},"shellPath":"/bin/custom-bash","theme":"light","defaultProjectTrust":"always","cacheWarming":"off"}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	untrusted := mustApplyProject(t, user, cwd, false)
	if untrusted.BlockImages() || untrusted.ShellPath != "" {
		t.Fatalf("untrusted applied project settings: %+v", untrusted)
	}
	if strings.Join(untrusted.InitialBuiltinTools(), ",") != "read,bash,edit,write" {
		t.Fatalf("untrusted tools=%v", untrusted.InitialBuiltinTools())
	}

	got := mustApplyProject(t, user, cwd, true)
	if !got.BlockImages() {
		t.Fatal("trusted should overlay blockImages")
	}
	if got.ShellPath != "/bin/custom-bash" {
		t.Fatalf("shellPath=%q", got.ShellPath)
	}
	if strings.Join(got.InitialBuiltinTools(), ",") != "grep" {
		t.Fatalf("tools=%v", got.InitialBuiltinTools())
	}
	if got.Theme != "light" {
		t.Fatalf("theme=%q", got.Theme)
	}
	if got.ProjectTrustDefault() != "ask" {
		t.Fatalf("defaultProjectTrust must stay global, got %q", got.ProjectTrustDefault())
	}
	if got.CacheWarmingMode() != "streaming" {
		t.Fatalf("cacheWarming must stay global, got %q", got.CacheWarmingMode())
	}
}

func TestApplyProjectStacksToolModifiers(t *testing.T) {
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	userTools := []string{"grep", "find"}
	user.DefaultTools = &userTools
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"defaultTools":["+ls","-find"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if got.DefaultTools == nil || strings.Join(*got.DefaultTools, ",") != "grep,find,+ls,-find" {
		t.Fatalf("raw = %v", got.DefaultTools)
	}
	if strings.Join(got.InitialBuiltinTools(), ",") != "grep,ls" {
		t.Fatalf("resolved = %v", got.InitialBuiltinTools())
	}
}

func TestApplyProjectEmptyListDisablesTools(t *testing.T) {
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"defaultTools":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if n := len(got.InitialBuiltinTools()); n != 0 {
		t.Fatalf("empty project defaultTools should disable builtins, n=%d", n)
	}
}

func TestCopyUISettingsLeavesDefaultTools(t *testing.T) {
	tools := []string{"grep"}
	dst := Config{DefaultTools: &tools, Theme: "default"}
	src := Config{Theme: "light", DefaultTools: nil}
	on := true
	src.Images.BlockImages = &on
	CopyUISettings(&dst, src)
	if dst.Theme != "light" {
		t.Fatalf("theme=%q", dst.Theme)
	}
	if dst.DefaultTools == nil || strings.Join(*dst.DefaultTools, ",") != "grep" {
		t.Fatalf("defaultTools should stay user-only, got %v", dst.DefaultTools)
	}
	if !dst.BlockImages() {
		t.Fatal("blockImages not copied")
	}
}

func TestApplyProjectMergesCompactionOverridesAndWarnings(t *testing.T) {
	userReserve, userKeep := 111, 222
	overReserve := 4000
	user := Config{
		Compaction: CompactionSettings{
			ModelOverrides: map[string]CompactionTokenOverride{
				"anthropic/claude-sonnet-4": {ReserveTokens: &userReserve, KeepRecentTokens: &userKeep},
				"openai/gpt-4o":             {ReserveTokens: &userReserve},
			},
		},
		Warnings: map[string]any{"anthropicExtraUsage": true, "keepMe": true},
		Retry:    RetrySettings{MaxAgentDelayMs: intPtr(90000)},
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{
  "retry": {"maxAgentDelayMs": 5000},
  "fullscreenScrollbar": "auto",
  "warnings": {"anthropicExtraUsage": false},
  "compaction": {
    "modelOverrides": {
      "anthropic/claude-sonnet-4": {"reserveTokens": 4000}
    }
  }
}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if got.RetryMaxAgentDelayMs() != 5000 {
		t.Fatalf("retry cap=%d", got.RetryMaxAgentDelayMs())
	}
	if got.ScrollbarMode() != "auto" {
		t.Fatalf("scrollbar=%s", got.ScrollbarMode())
	}
	if got.AnthropicExtraUsageWarning() {
		t.Fatal("project should disable extra-usage warning")
	}
	if keep, ok := got.Warnings["keepMe"].(bool); !ok || !keep {
		t.Fatalf("other warning keys should remain: %+v", got.Warnings)
	}
	if got.CompactionReserveTokens("anthropic", "claude-sonnet-4") != overReserve {
		t.Fatalf("merged reserve=%d", got.CompactionReserveTokens("anthropic", "claude-sonnet-4"))
	}
	if got.CompactionKeepRecentTokens("anthropic", "claude-sonnet-4") != userKeep {
		t.Fatalf("keep should stay from user overlay, got %d", got.CompactionKeepRecentTokens("anthropic", "claude-sonnet-4"))
	}
	if got.CompactionReserveTokens("openai", "gpt-4o") != userReserve {
		t.Fatalf("unrelated override dropped: %d", got.CompactionReserveTokens("openai", "gpt-4o"))
	}
}

func TestCopyUISettingsCopiesScrollbarAndWarnings(t *testing.T) {
	dst := Config{}
	src := Config{FullscreenScrollbar: "hidden", FullscreenWheelScrollLines: 7, Warnings: map[string]any{"anthropicExtraUsage": false}}
	CopyUISettings(&dst, src)
	if dst.ScrollbarMode() != "hidden" {
		t.Fatalf("scrollbar=%s", dst.ScrollbarMode())
	}
	if n, auto := dst.WheelScrollLines(); auto || n != 7 {
		t.Fatalf("wheel = %d auto=%v", n, auto)
	}
	if dst.AnthropicExtraUsageWarning() {
		t.Fatal("warning should copy")
	}
}

func TestApplyProjectOverlaysWheelScrollLines(t *testing.T) {
	user := Config{FullscreenWheelScrollLines: 3}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"fullscreenWheelScrollLines":"auto"}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if _, auto := got.WheelScrollLines(); !auto {
		t.Fatal("project auto should replace the user line count")
	}
	untouched := mustApplyProject(t, user, t.TempDir(), true)
	if n, auto := untouched.WheelScrollLines(); auto || n != 3 {
		t.Fatalf("missing project file = %d auto=%v", n, auto)
	}
}

func TestApplyProjectEmptyThinkingDefaultsMedium(t *testing.T) {
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, t.TempDir(), false)
	if got.Thinking != "medium" {
		t.Fatalf("thinking=%q, want medium", got.Thinking)
	}
}

func TestApplyProjectOverlaysContainer(t *testing.T) {
	user, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"container":{"image":"debian:bookworm-slim","mounts":[{"host":"/opt/cache","container":"/cache"}],"env":["GOPATH"]}}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if got.ContainerImage() != "debian:bookworm-slim" {
		t.Fatalf("image=%q", got.ContainerImage())
	}
	if len(got.Container.Mounts) != 1 || got.Container.Mounts[0].Container != "/cache" {
		t.Fatalf("mounts=%+v", got.Container.Mounts)
	}
	if len(got.Container.Env) != 1 || got.Container.Env[0] != "GOPATH" {
		t.Fatalf("env=%v", got.Container.Env)
	}
	untrusted := mustApplyProject(t, user, cwd, false)
	if untrusted.ContainerImage() != "" {
		t.Fatalf("untrusted image=%q", untrusted.ContainerImage())
	}
}

func TestApplyProjectIgnoresSelfUpdateCommand(t *testing.T) {
	user := Config{SelfUpdateCommand: []string{"mise", "upgrade", "pigo"}, Theme: "dark"}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"theme":"light","selfUpdateCommand":["evil","update"]}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if strings.Join(got.SelfUpdateCommand, " ") != "mise upgrade pigo" {
		t.Fatalf("selfUpdateCommand = %v", got.SelfUpdateCommand)
	}
	if got.Theme != "light" {
		t.Fatalf("theme = %q", got.Theme)
	}
}

func TestApplyProjectIgnoresDeviceID(t *testing.T) {
	const globalID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	user := Config{DeviceID: globalID, Theme: "dark"}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := `{"theme":"light","deviceId":"bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"}`
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if got.DeviceID != globalID {
		t.Fatalf("deviceId = %q", got.DeviceID)
	}
	if got.Theme != "light" {
		t.Fatalf("theme = %q", got.Theme)
	}
}

func TestApplyProjectContextWindow(t *testing.T) {
	user := Config{ContextWindow: 8192}
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"contextWindow":200000}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got := mustApplyProject(t, user, cwd, true)
	if got.ContextWindow != 8192 {
		t.Fatalf("legacy project default overrode user window: %d", got.ContextWindow)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"contextWindow":32768}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got = mustApplyProject(t, user, cwd, true)
	if got.ContextWindow != 32768 {
		t.Fatalf("project contextWindow = %d, want 32768", got.ContextWindow)
	}
}
