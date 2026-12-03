package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveArgLocalExactBeatsNewerPrefix(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	exact := flushNamedSession(t, cwd, agent, "abcd-exact")
	newer := flushNamedSession(t, cwd, agent, "abcd-newer")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(newer.File(), future, future); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveArg(cwd, agent, "abcd-exact", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolveLocal || got.Path != exact.File() {
		t.Fatalf("exact = %+v", got)
	}

	got, err = ResolveArg(cwd, agent, "abcd-n", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolveLocal || got.Path != newer.File() {
		t.Fatalf("prefix = %+v", got)
	}
}

func TestResolveArgGlobalExactThenPrefix(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	flushNamedSession(t, here, agent, "local-only")
	other := flushNamedSession(t, there, agent, "other-project-id")
	prefix := flushNamedSession(t, there, agent, "other-prefix-id")
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(prefix.File(), future, future); err != nil {
		t.Fatal(err)
	}

	got, err := ResolveArg(here, agent, "other-project-id", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolveGlobal || got.Path != other.File() {
		t.Fatalf("global exact = %+v", got)
	}
	if filepath.Clean(got.Cwd) != filepath.Clean(other.Header().Cwd) {
		t.Fatalf("cwd = %s", got.Cwd)
	}

	got, err = ResolveArg(here, agent, "other-prefix", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolveGlobal || got.Path != prefix.File() {
		t.Fatalf("global prefix = %+v", got)
	}
}

func TestResolveArgPathAndMissing(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	sess := flushNamedSession(t, cwd, agent, "kept")

	got, err := ResolveArg(cwd, agent, "missing-id", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolveMissing || got.Arg != "missing-id" {
		t.Fatalf("missing = %+v", got)
	}

	got, err = ResolveArg(cwd, agent, sess.File(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolvePath || got.Path != sess.File() {
		t.Fatalf("path = %+v", got)
	}

	got, err = ResolveArg(cwd, agent, "by-name.jsonl", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolvePath || !strings.HasSuffix(got.Path, "by-name.jsonl") {
		t.Fatalf("jsonl suffix = %+v", got)
	}
}

func TestResolveArgFilenameIsNotAnID(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	flushNamedSession(t, cwd, agent, "unrelated-id")
	dir := StorageDir(cwd, agent, "")
	header := `{"type":"session","version":3,"id":"unrelated-id","timestamp":"2020-01-01T00:00:00.000Z","cwd":"` + cwd + `"}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "session-by-name.jsonl"), []byte(header), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ResolveArg(cwd, agent, "by-name", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != ResolveMissing {
		t.Fatalf("filename match = %+v", got)
	}
}

func TestForkLandsInDestinationProject(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	src := flushNamedSession(t, there, agent, "from-there")
	child, err := src.Fork(here, agent)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(child.Header().Cwd) != filepath.Clean(here) && filepath.Clean(child.Header().Cwd) != mustAbs(t, here) {
		t.Fatalf("fork cwd = %s", child.Header().Cwd)
	}
	if child.ParentSession() != src.File() {
		t.Fatalf("parent = %s", child.ParentSession())
	}
	found, err := FindExactIDAt(here, agent, child.ID(), "")
	if err != nil || found.File() != child.File() {
		t.Fatalf("dest lookup = %v %v", found, err)
	}
}

func TestMissingCwdPromptAndErrorLeaveHeader(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	sess := flushNamedSession(t, cwd, agent, "gone")
	before, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(cwd); err != nil {
		t.Fatal(err)
	}
	issue, ok := MissingCwd(sess.Header().Cwd, sess.File(), "/fallback")
	if !ok {
		t.Fatal("expected missing cwd")
	}
	if !strings.Contains(issue.Error(), "Stored session working directory does not exist: "+sess.Header().Cwd) ||
		!strings.Contains(issue.Error(), "Session file: "+sess.File()) ||
		!strings.Contains(issue.Error(), "Current working directory: /fallback") {
		t.Fatalf("error = %q", issue.Error())
	}
	prompt := FormatMissingCwdPrompt(issue)
	if !strings.Contains(prompt, "cwd from session file does not exist") || !strings.Contains(prompt, "/fallback") {
		t.Fatalf("prompt = %q", prompt)
	}
	sess.SetRuntimeCwd("/fallback")
	after, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("runtime cwd override rewrote the session file")
	}
	opened, err := Open(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if opened.Header().Cwd != sess.Header().Cwd {
		t.Fatalf("header cwd = %s", opened.Header().Cwd)
	}
}

func flushNamedSession(t *testing.T, cwd, agent, id string) *Manager {
	t.Helper()
	m := NewWithID(cwd, agent, id, "")
	if _, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	return m
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}
