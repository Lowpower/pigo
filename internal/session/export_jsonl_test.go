package session

import (
	"os"
	"path/filepath"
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
	if err := ExportJSONL(m, path); err != nil {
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
