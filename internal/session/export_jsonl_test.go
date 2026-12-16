package session

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestExportJSONLWritesCurrentBranchOnly(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	m := New(cwd, dir)
	user, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	side, err := m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "side"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Branch(user.ID); err != nil {
		t.Fatal(err)
	}
	current, err := m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "current"})
	if err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "nested", "x.jsonl")
	if _, err := ExportJSONL(m, path); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, side.ID) {
		t.Fatalf("export includes other branch %s\n%s", side.ID, text)
	}
	if strings.Contains(text, "pigo.share") {
		t.Fatalf("export includes share entry\n%s", text)
	}
	live, err := os.ReadFile(m.File())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(live), side.ID) {
		t.Fatal("export rewrote the live session")
	}

	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	h := opened.Header()
	if h.Type != "session" || h.Version != CurrentVersion || h.ID != m.ID() || h.Cwd != m.RuntimeCwd() {
		t.Fatalf("header = %+v", h)
	}
	if h.Name != "" || h.ParentSession != "" || h.Timestamp == "" {
		t.Fatalf("header = %+v", h)
	}
	entries := opened.Entries()
	if len(entries) != 2 || entries[0].ID != user.ID || entries[1].ID != current.ID {
		t.Fatalf("entries = %+v", entries)
	}
	if entries[0].ParentID != nil {
		t.Fatalf("first parentId = %v, want null", *entries[0].ParentID)
	}
	if entries[1].ParentID == nil || *entries[1].ParentID != user.ID {
		t.Fatalf("second parentId = %v, want %s", entries[1].ParentID, user.ID)
	}
	branch := opened.GetBranch("")
	if len(branch) != len(entries) || branch[0].ID != entries[0].ID || branch[1].ID != entries[1].ID {
		t.Fatalf("branch = %+v", branch)
	}
}

func TestExportJSONLDefaultsToTimestampName(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	m := New(cwd, dir)
	if _, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	t.Chdir(out)
	path, err := ExportJSONL(m, "  ")
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^session-[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}-[0-9]{2}-[0-9]{2}-[0-9]{3}Z\.jsonl$`).MatchString(path) {
		t.Fatalf("path = %q", path)
	}
	if _, err := os.Stat(filepath.Join(out, path)); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	entries := opened.Entries()
	if len(entries) != 1 || opened.Header().ID != m.ID() {
		t.Fatalf("opened = %+v entries=%d", opened.Header(), len(entries))
	}
}
