package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestEditExecutorRecordsDetails(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		Opts:  Options{Cwd: dir},
		Tools: tools.NewBuiltins(tools.Options{Cwd: dir}),
	}
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID:   "c1",
		Name: "edit",
		Args: map[string]any{
			"path":  "note.txt",
			"edits": []any{map[string]any{"oldText": "hello", "newText": "hi"}},
		},
	})
	if isErr || out != "Successfully replaced 1 block(s) in note.txt." {
		t.Fatalf("edit = %q isErr=%v", out, isErr)
	}
	meta := e.takeResultMeta(agent.ToolCall{ID: "c1"})
	var details map[string]any
	if json.Unmarshal(meta.Details, &details) != nil || details["diff"] == "" || details["patch"] == "" || details["firstChangedLine"] == nil {
		t.Fatalf("meta details = %s", meta.Details)
	}
}

func TestPersistTranscriptKeepsEditDetails(t *testing.T) {
	dir := t.TempDir()
	e := &Engine{Opts: Options{Session: session.New(t.TempDir(), dir)}}
	raw := json.RawMessage(`{"diff":"+1 hi","patch":"--- note.txt\n+++ note.txt\n","firstChangedLine":1}`)
	e.PersistTranscript([]agent.Msg{
		{Role: agent.RoleUser, Text: "go"},
		{
			Role: agent.RoleToolResult, ToolCallID: "c1", ToolName: "edit",
			Text: "Successfully replaced 1 block(s) in note.txt.", Details: raw,
		},
	})
	var message string
	for _, entry := range e.Opts.Session.Entries() {
		if strings.Contains(string(entry.Message), `"toolCallId":"c1"`) {
			message = string(entry.Message)
		}
	}
	if !strings.Contains(message, `"details"`) || !strings.Contains(message, `"+1 hi"`) {
		t.Fatalf("session toolResult = %s", message)
	}
	if !strings.Contains(message, `"content":"Successfully replaced 1 block(s) in note.txt."`) {
		t.Fatalf("content = %s", message)
	}
	for _, m := range session.RestoreAIMessages(e.Opts.Session.Entries()) {
		if m.ToolCallID == "c1" && m.Content != "Successfully replaced 1 block(s) in note.txt." {
			t.Fatalf("restored content = %q", m.Content)
		}
	}
}
