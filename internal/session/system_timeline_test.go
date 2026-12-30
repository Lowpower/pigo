package session

import (
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/prompt"
)

func TestMidConvoSystemKeepsLaterPromptUpdates(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	if _, err := m.AppendMessage("system", DeclareSystem(map[string]string{prompt.SectionPreamble: "prompt v1"}, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "ok"}); err != nil {
		t.Fatal(err)
	}
	patch := DiffSystem(ReplaySystem(m.GetBranch("")), map[string]string{prompt.SectionPreamble: "prompt v2"}, nil)
	if patch == nil {
		t.Fatal("expected prompt patch")
	}
	if _, err := m.AppendMessage("system", *patch); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "continue"}); err != nil {
		t.Fatal(err)
	}

	baseline, updates := MidConvoSystem(ContextEntries(m))
	if baseline != "prompt v1" {
		t.Fatalf("baseline = %q", baseline)
	}
	if len(updates) != 1 || updates[0].Before != 2 || updates[0].Content != "prompt v2" {
		t.Fatalf("updates = %+v", updates)
	}
}

func TestMidConvoSystemIgnoresToolOnlyPatch(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	if _, err := m.AppendMessage("system", DeclareSystem(map[string]string{prompt.SectionPreamble: "base"}, []ai.Tool{{Name: "read"}})); err != nil {
		t.Fatal(err)
	}
	patch := DiffSystem(ReplaySystem(m.GetBranch("")), map[string]string{prompt.SectionPreamble: "base"}, []ai.Tool{{Name: "read"}, {Name: "write"}})
	if patch == nil {
		t.Fatal("expected tool patch")
	}
	if _, err := m.AppendMessage("system", *patch); err != nil {
		t.Fatal(err)
	}
	baseline, updates := MidConvoSystem(ContextEntries(m))
	if baseline != "base" || len(updates) != 0 {
		t.Fatalf("baseline=%q updates=%+v", baseline, updates)
	}
}
