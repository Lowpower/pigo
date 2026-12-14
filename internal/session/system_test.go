package session

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/prompt"
)

func TestReplaySystemAppliesPatchesAndReplace(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	declare := DeclareSystem(map[string]string{
		prompt.SectionPreamble: "base",
		prompt.SectionCwd:      "cwd",
		"skills":               "skill-a",
	}, []ai.Tool{{Name: "read", Description: "read a file"}, {Name: "write", Description: "write a file"}})
	if _, err := m.AppendMessage("system", declare); err != nil {
		t.Fatal(err)
	}
	patch := DiffSystem(ReplaySystem(m.GetBranch("")), map[string]string{
		prompt.SectionPreamble: "base",
		prompt.SectionCwd:      "cwd",
	}, []ai.Tool{{Name: "read", Description: "read a file"}})
	if patch == nil {
		t.Fatal("expected a patch")
	}
	if _, err := m.AppendMessage("system", *patch); err != nil {
		t.Fatal(err)
	}
	got := ReplaySystem(m.GetBranch(""))
	if !got.Declared {
		t.Fatal("expected a declaration")
	}
	if got.Sections[prompt.SectionPreamble] != "base" || got.Sections["skills"] != "" {
		t.Fatalf("sections=%v", got.Sections)
	}
	if !strings.Contains(got.Prompt, "base") || strings.Contains(got.Prompt, "skill-a") {
		t.Fatalf("prompt=%s", got.Prompt)
	}
	if len(got.Tools) != 1 || got.Tools[0].Name != "read" {
		t.Fatalf("tools=%v", got.Tools)
	}

	repl := SystemMessage{Role: "system", Content: "only", Replace: true, Timestamp: 1}
	if _, err := m.AppendMessage("system", repl); err != nil {
		t.Fatal(err)
	}
	got = ReplaySystem(m.GetBranch(""))
	if got.Prompt != "only" || len(got.Tools) != 0 || len(got.Sections) != 0 {
		t.Fatalf("replace result prompt=%q sections=%v tools=%v", got.Prompt, got.Sections, got.Tools)
	}
}

func TestReplaySystemCheckpointDropsKeptSystemMessages(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	if _, err := m.AppendMessage("system", DeclareSystem(map[string]string{prompt.SectionPreamble: "old"}, nil)); err != nil {
		t.Fatal(err)
	}
	keep, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "keep"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("system", PreamblePatch("kept")); err != nil {
		t.Fatal(err)
	}
	check := CheckpointSystem("", map[string]string{prompt.SectionPreamble: "check", prompt.SectionCwd: "dir"}, []ai.Tool{{Name: "read", Description: "r"}})
	if _, err := m.AppendCompaction("sum", keep.ID, 3, CompactionMeta{SystemMessage: &check}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("system", PreamblePatch("after")); err != nil {
		t.Fatal(err)
	}
	got := ReplaySystem(m.GetBranch(""))
	if got.Sections[prompt.SectionPreamble] != "after" || got.Sections[prompt.SectionCwd] != "dir" {
		t.Fatalf("sections=%v", got.Sections)
	}
	if strings.Contains(got.Prompt, "old") || strings.Contains(got.Prompt, "kept") {
		t.Fatalf("pre-checkpoint system leaked: %s", got.Prompt)
	}
	if len(got.Tools) != 1 || got.Tools[0].Name != "read" {
		t.Fatalf("tools=%v", got.Tools)
	}
	msgs := RestoreAIMessages(ContextEntries(m))
	for _, msg := range msgs {
		if strings.Contains(msg.Content, "old") || strings.Contains(msg.Content, "after") || msg.Role == "system" {
			t.Fatalf("system message entered model context: %+v", msg)
		}
	}
}

func TestReplaySystemWithoutCheckpointKeepsTailSystemMessages(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	if _, err := m.AppendMessage("system", DeclareSystem(map[string]string{prompt.SectionPreamble: "old"}, nil)); err != nil {
		t.Fatal(err)
	}
	keep, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "keep"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("system", PreamblePatch("kept")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendCompaction("sum", keep.ID, 3); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("system", PreamblePatch("after")); err != nil {
		t.Fatal(err)
	}
	got := ReplaySystem(m.GetBranch(""))
	if got.Sections[prompt.SectionPreamble] != "after" {
		t.Fatalf("preamble=%q", got.Sections[prompt.SectionPreamble])
	}
	if strings.Contains(got.Prompt, "old") {
		t.Fatalf("summarized system leaked: %s", got.Prompt)
	}
}

func TestSystemMessageJSONShape(t *testing.T) {
	msg := DeclareSystem(map[string]string{
		prompt.SectionPreamble: "base",
		prompt.SectionCwd:      "/tmp",
	}, []ai.Tool{{Name: "read", Description: "read a file", Parameters: map[string]any{"type": "object"}}})
	raw, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got["role"] != "system" || got["content"] != "" {
		t.Fatalf("declare=%v", got)
	}
	if _, ok := got["replace"]; ok {
		t.Fatalf("replace should be omitted: %v", got)
	}
	sections, _ := got["sections"].(map[string]any)
	if sections[prompt.SectionPreamble] != "base" || sections[prompt.SectionCwd] != "/tmp" {
		t.Fatalf("sections=%v", sections)
	}
	added, _ := got["toolsAdded"].([]any)
	if len(added) != 1 {
		t.Fatalf("toolsAdded=%v", got["toolsAdded"])
	}

	patch := DiffSystem(ReplayResult{Declared: true, Sections: map[string]string{
		prompt.SectionPreamble: "base",
		"extra":                "x",
	}, Tools: []ai.Tool{{Name: "write", Description: "w"}}}, map[string]string{
		prompt.SectionPreamble: "base",
	}, nil)
	if patch == nil {
		t.Fatal("expected patch")
	}
	raw, err = json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	got = map[string]any{}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	sections, _ = got["sections"].(map[string]any)
	if _, ok := sections["extra"]; !ok || sections["extra"] != nil {
		t.Fatalf("extra should be null: %v", sections)
	}
	if _, ok := got["toolsAdded"]; ok {
		t.Fatalf("toolsAdded=%v", got["toolsAdded"])
	}
	removed, _ := got["toolsRemoved"].([]any)
	if len(removed) != 1 {
		t.Fatalf("toolsRemoved=%v", got["toolsRemoved"])
	}
}

func TestUnknownSectionOrderIsPreserved(t *testing.T) {
	raw := []byte(`{"role":"system","content":"","sections":{"zeta":"z-body","alpha":"a-body"},"timestamp":1}`)
	var msg SystemMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatal(err)
	}
	m := New(t.TempDir(), t.TempDir())
	if _, err := m.AppendMessage("system", msg); err != nil {
		t.Fatal(err)
	}
	got := ReplaySystem(m.GetBranch(""))
	z := strings.Index(got.Prompt, "z-body")
	a := strings.Index(got.Prompt, "a-body")
	if z < 0 || a < 0 || z > a {
		t.Fatalf("prompt=%s", got.Prompt)
	}
}

func TestCompactionSystemMessageRoundTrip(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	u, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "yo"}); err != nil {
		t.Fatal(err)
	}
	check := CheckpointSystem("", map[string]string{prompt.SectionPreamble: "snap"}, []ai.Tool{{Name: "read", Description: "r"}})
	if _, err := m.AppendCompaction("sum", u.ID, 7, CompactionMeta{SystemMessage: &check}); err != nil {
		t.Fatal(err)
	}
	opened, err := Open(m.File())
	if err != nil {
		t.Fatal(err)
	}
	got := ReplaySystem(opened.GetBranch(""))
	if got.Sections[prompt.SectionPreamble] != "snap" || len(got.Tools) != 1 {
		t.Fatalf("replay=%+v", got)
	}
}

func TestDiffSystemSchemaChangeKeepsPlace(t *testing.T) {
	prev := ReplayResult{
		Declared: true,
		Sections: map[string]string{prompt.SectionPreamble: "base"},
		Tools: []ai.Tool{
			{Name: "read", Description: "r"},
			{Name: "write", Description: "w"},
		},
	}
	next := []ai.Tool{
		{Name: "read", Description: "r"},
		{Name: "write", Description: "w2"},
	}
	patch := DiffSystem(prev, prev.Sections, next)
	if patch == nil || len(patch.ToolsRemoved) != 0 || len(patch.ToolsAdded) != 1 || patch.ToolsAdded[0].Name != "write" || patch.ToolsAdded[0].Description != "w2" {
		t.Fatalf("patch=%+v", patch)
	}
}

func TestDiffSystemReordersWithOnePatch(t *testing.T) {
	m := New(t.TempDir(), t.TempDir())
	sections := map[string]string{prompt.SectionPreamble: "base"}
	old := []ai.Tool{
		{Name: "read", Description: "r"},
		{Name: "write", Description: "w"},
		{Name: "edit", Description: "e"},
		{Name: "bash", Description: "b"},
		{Name: "custom", Description: "c"},
	}
	if _, err := m.AppendMessage("system", DeclareSystem(sections, old)); err != nil {
		t.Fatal(err)
	}
	branch := m.GetBranch("")
	first := append(json.RawMessage(nil), branch[0].Message...)

	next := []ai.Tool{
		{Name: "read", Description: "r"},
		{Name: "bash", Description: "b"},
		{Name: "edit", Description: "e"},
		{Name: "write", Description: "w"},
		{Name: "custom", Description: "c"},
	}
	patch := DiffSystem(ReplaySystem(branch), sections, next)
	if patch == nil {
		t.Fatal("expected a reorder patch")
	}
	if got := refNames(patch.ToolsRemoved); got != "write,edit,bash,custom" {
		t.Fatalf("removed=%s", got)
	}
	if got := joinedToolNames(patch.ToolsAdded); got != "bash,edit,write,custom" {
		t.Fatalf("added=%s", got)
	}
	if _, err := m.AppendMessage("system", *patch); err != nil {
		t.Fatal(err)
	}
	branch = m.GetBranch("")
	if len(branch) != 2 {
		t.Fatalf("entries=%d", len(branch))
	}
	if !bytes.Equal(branch[0].Message, first) {
		t.Fatal("history line rewritten")
	}
	got := ReplaySystem(branch)
	if joinedToolNames(got.Tools) != "read,bash,edit,write,custom" {
		t.Fatalf("replay=%v", got.Tools)
	}
	if again := DiffSystem(got, sections, next); again != nil {
		t.Fatalf("second diff=%+v", again)
	}
}

func joinedToolNames(tools []ai.Tool) string {
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	return strings.Join(names, ",")
}

func refNames(refs []ToolRef) string {
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = ref.Name
	}
	return strings.Join(names, ",")
}
