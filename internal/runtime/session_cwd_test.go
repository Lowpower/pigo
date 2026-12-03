package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/sandbox"
	"github.com/Lowpower/pigo/internal/session"
)

func TestSwitchSessionRebindsToSessionCwd(t *testing.T) {
	restoreWD(t)
	t.Cleanup(func() { sandbox.SetProjectTrusted(true) })

	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	if err := os.MkdirAll(filepath.Join(there, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(there, ".pigo", "settings.json"), []byte(`{"theme":"from-project-b"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(there, "AGENTS.md"), []byte("context-from-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(there, "marker.txt"), []byte("marker-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(here, "marker.txt"), []byte("marker-a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	user, err := config.Load(agent)
	if err != nil {
		t.Fatal(err)
	}
	yes := true
	home, err := New(context.Background(), Options{
		Config:         user,
		UserConfig:     &user,
		Cwd:            here,
		AgentDir:       agent,
		NoExtensions:   true,
		NoMCP:          true,
		TrustOverride:  &yes,
		TrustDefault:   "ask",
		ProjectTrusted: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer home.Close()
	if out, isErr := execTool(t, home, "read", map[string]any{"path": "marker.txt"}); isErr || !strings.Contains(out, "marker-a") {
		t.Fatalf("before read = %q err=%v", out, isErr)
	}

	other := session.New(there, agent)
	if _, err := other.AppendMessage("user", map[string]any{"role": "user", "content": "hello-b"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(other.File())
	if err != nil {
		t.Fatal(err)
	}
	got, err := home.SwitchSession(other.File())
	if err != nil {
		t.Fatal(err)
	}
	if got.ID() != other.ID() {
		t.Fatalf("session = %s", got.ID())
	}
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(wd) != filepath.Clean(there) {
		t.Fatalf("process cwd = %s want %s", wd, there)
	}
	if home.Opts.Config.Theme != "from-project-b" {
		t.Fatalf("theme = %s", home.Opts.Config.Theme)
	}
	if !strings.Contains(home.System, "context-from-b") {
		t.Fatalf("system prompt missing project context:\n%s", home.System)
	}
	if out, isErr := execTool(t, home, "read", map[string]any{"path": "marker.txt"}); isErr || !strings.Contains(out, "marker-b") {
		t.Fatalf("after read = %q err=%v", out, isErr)
	}
	after, err := os.ReadFile(other.File())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("switch rewrote the session file")
	}
}

func TestSwitchSessionMissingCwd(t *testing.T) {
	restoreWD(t)
	agent := t.TempDir()
	cwd := t.TempDir()
	e, err := New(context.Background(), Options{
		Cwd:          t.TempDir(),
		AgentDir:     agent,
		NoExtensions: true,
		NoMCP:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	sess := session.New(cwd, agent)
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "x"}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cwd); err != nil {
		t.Fatal(err)
	}
	wd, _ := os.Getwd()
	if _, err := e.SwitchSession(sess.File()); err == nil || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("err = %v", err)
	}
	if got, _ := os.Getwd(); got != wd {
		t.Fatalf("cwd changed to %s", got)
	}
	after, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("missing cwd rewrote the session file")
	}
	if _, err := e.SwitchSessionAt(sess.File(), e.Opts.Cwd); err != nil {
		t.Fatal(err)
	}
	opened, err := session.Open(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if opened.Header().Cwd != sess.Header().Cwd {
		t.Fatalf("header cwd = %s", opened.Header().Cwd)
	}
}

func execTool(t *testing.T, e *Engine, name string, args map[string]any) (string, bool) {
	t.Helper()
	for _, tool := range e.Tools.List() {
		if tool.Name() == name {
			return tool.Execute(context.Background(), args)
		}
	}
	t.Fatalf("missing tool %s", name)
	return "", true
}

func restoreWD(t *testing.T) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
}
