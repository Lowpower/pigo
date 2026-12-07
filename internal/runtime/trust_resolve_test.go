package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/trust"
)

func TestResolveTrustPromptSessionDoesNotWrite(t *testing.T) {
	t.Setenv("PIGO_OFFLINE", "1")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"shellPath":"/bin/project-shell","theme":"light"}`)
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	agent := t.TempDir()
	user := config.Config{ShellPath: "/bin/user-shell", Theme: "dark"}
	var prompted int
	e, err := New(context.Background(), Options{
		Cwd:          cwd,
		AgentDir:     agent,
		Config:       user,
		UserConfig:   &user,
		ResolveTrust: true,
		TrustDefault: "ask",
		InputSource:  "tui",
		NoExtensions: true,
		NoTools:      true,
		NoMCP:        true,
		TrustPrompt: func(TrustPromptRequest) (TrustChoice, error) {
			prompted++
			return TrustChoice{Action: TrustActionSession}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if prompted != 1 {
		t.Fatalf("prompted=%d", prompted)
	}
	if !e.Opts.ProjectTrusted || e.ProjectTrust().Source != "session" {
		t.Fatalf("trust=%+v trusted=%v", e.ProjectTrust(), e.Opts.ProjectTrusted)
	}
	if e.Opts.Config.ShellPath != "/bin/project-shell" || e.Opts.Config.Theme != "light" {
		t.Fatalf("config shell=%q theme=%q", e.Opts.Config.ShellPath, e.Opts.Config.Theme)
	}
	if _, ok := trust.Open(agent).Get(cwd); ok {
		t.Fatal("session choice wrote trust.json")
	}
}

func TestResolveTrustSavedSkipsPrompt(t *testing.T) {
	t.Setenv("PIGO_OFFLINE", "1")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	agent := t.TempDir()
	if err := trust.Open(agent).Set(cwd, false); err != nil {
		t.Fatal(err)
	}
	user := config.Config{ShellPath: "/bin/user-shell"}
	prompted := false
	e, err := New(context.Background(), Options{
		Cwd:          cwd,
		AgentDir:     agent,
		Config:       user,
		UserConfig:   &user,
		ResolveTrust: true,
		TrustDefault: "ask",
		InputSource:  "tui",
		NoExtensions: true,
		NoTools:      true,
		NoMCP:        true,
		TrustPrompt: func(TrustPromptRequest) (TrustChoice, error) {
			prompted = true
			return TrustChoice{Action: TrustActionTrust}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if prompted {
		t.Fatal("saved decision should skip the prompt")
	}
	if e.Opts.ProjectTrusted || e.Opts.Config.ShellPath != "/bin/user-shell" {
		t.Fatalf("trusted=%v shell=%q", e.Opts.ProjectTrusted, e.Opts.Config.ShellPath)
	}
}

func TestResolveTrustParentChoice(t *testing.T) {
	t.Setenv("PIGO_OFFLINE", "1")
	parent := t.TempDir()
	cwd := filepath.Join(parent, "child")
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(`{"theme":"light"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	agent := t.TempDir()
	user := config.Config{}
	e, err := New(context.Background(), Options{
		Cwd:          cwd,
		AgentDir:     agent,
		Config:       user,
		UserConfig:   &user,
		ResolveTrust: true,
		TrustDefault: "ask",
		InputSource:  "tui",
		NoExtensions: true,
		NoTools:      true,
		NoMCP:        true,
		TrustPrompt: func(req TrustPromptRequest) (TrustChoice, error) {
			if req.Parent == "" {
				t.Errorf("parent = %q", req.Parent)
			}
			return TrustChoice{Action: TrustActionParent}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if !e.Opts.ProjectTrusted || e.Opts.Config.Theme != "light" {
		t.Fatalf("trusted=%v theme=%q info=%+v", e.Opts.ProjectTrusted, e.Opts.Config.Theme, e.ProjectTrust())
	}
	trusted, path, ok := trust.Open(agent).Lookup(cwd)
	if !ok || !trusted || path != parent {
		t.Fatalf("stored trusted=%v path=%q ok=%v parent=%q", trusted, path, ok, parent)
	}
}

func TestResolveTrustExtensionBeforeStore(t *testing.T) {
	t.Setenv("PIGO_OFFLINE", "1")
	t.Setenv("PIGO_RUNTIME_EXT", "trust-yes")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	agent := t.TempDir()
	if err := trust.Open(agent).Set(cwd, false); err != nil {
		t.Fatal(err)
	}
	user := config.Config{}
	prompted := false
	spec := os.Args[0] + " -test.run=^TestRuntimeHelperProcess$"
	e, err := New(context.Background(), Options{
		Cwd:           cwd,
		AgentDir:      agent,
		Config:        user,
		UserConfig:    &user,
		ResolveTrust:  true,
		TrustDefault:  "ask",
		InputSource:   "tui",
		NoExtensions:  true,
		NoMCP:         true,
		CLIExtensions: []string{spec},
		TrustPrompt: func(TrustPromptRequest) (TrustChoice, error) {
			prompted = true
			return TrustChoice{Action: TrustActionDeny}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if prompted {
		t.Fatal("extension decision should skip the prompt")
	}
	if !e.Opts.ProjectTrusted {
		t.Fatal("extension yes should trust before the saved false")
	}
	if v, ok := trust.Open(agent).Get(cwd); !ok || !v {
		t.Fatalf("remember store = %v %v", v, ok)
	}
}

func TestResolveTrustAskWithoutUIStaysUntrusted(t *testing.T) {
	t.Setenv("PIGO_OFFLINE", "1")
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	user := config.Config{Theme: "dark"}
	e, err := New(context.Background(), Options{
		Cwd:          cwd,
		AgentDir:     t.TempDir(),
		Config:       user,
		UserConfig:   &user,
		ResolveTrust: true,
		TrustDefault: "ask",
		InputSource:  "cli",
		NoExtensions: true,
		NoTools:      true,
		NoMCP:        true,
		TrustPrompt: func(TrustPromptRequest) (TrustChoice, error) {
			t.Fatal("print mode should not prompt")
			return TrustChoice{}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if e.Opts.ProjectTrusted || e.Opts.Config.Theme != "dark" {
		t.Fatalf("trusted=%v theme=%q", e.Opts.ProjectTrusted, e.Opts.Config.Theme)
	}
}
