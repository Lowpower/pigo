package runtime

import (
	"bytes"
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tools"
)

type batchCancelTool struct {
	name    string
	started *atomic.Bool
	enter   chan struct{}
	hold    bool
	result  string
}

func (t batchCancelTool) Name() string        { return t.name }
func (t batchCancelTool) Description() string { return t.name }
func (t batchCancelTool) Schema() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (t batchCancelTool) Execute(ctx context.Context, _ map[string]any) (string, bool) {
	t.started.Store(true)
	if t.enter != nil {
		select {
		case <-t.enter:
		default:
			close(t.enter)
		}
	}
	if t.hold {
		select {
		case <-ctx.Done():
			return t.result + "-cancelled", true
		case <-time.After(2 * time.Second):
			return t.result, false
		}
	}
	return t.result, false
}

func TestPrintJSONCancelAfterFirstPersistsToolResults(t *testing.T) {
	cwd := t.TempDir()
	agentDir := t.TempDir()
	sess := session.New(cwd, agentDir)

	var startedA, startedB atomic.Bool
	firstEnter := make(chan struct{})
	reg := tools.NewRegistry(
		batchCancelTool{name: "first", started: &startedA, enter: firstEnter, result: "result-a"},
		batchCancelTool{name: "second", started: &startedB, hold: true, result: "result-b"},
	)

	var calls atomic.Int32
	var secondReq []ai.Message
	e := &Engine{
		Stream: func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
			if calls.Add(1) == 1 {
				return ai.EmitMessage(ctx, &ai.AssistantMessage{
					Role:       ai.RoleAssistant,
					StopReason: ai.StopToolUse,
					Content: []*ai.Content{
						{Type: ai.KindToolCall, ToolID: "call_a", ToolName: "first", Arguments: map[string]any{}},
						{Type: ai.KindToolCall, ToolID: "call_b", ToolName: "second", Arguments: map[string]any{}},
					},
				}), nil
			}
			secondReq = append([]ai.Message(nil), req.Messages...)
			return ai.EmitMessage(ctx, &ai.AssistantMessage{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopStop,
				Content:    []*ai.Content{{Type: ai.KindText, Text: "next-turn"}},
			}), nil
		},
		Provider: "anthropic",
		Tools:    reg,
		Opts:     Options{Session: sess, Cwd: cwd, AgentDir: agentDir, Config: config.Config{Provider: "anthropic", Model: "claude-sonnet-4"}},
	}
	wireQueues(e)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var out bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- e.PrintJSON(ctx, &out, nil, "run batch", nil) }()

	select {
	case <-firstEnter:
	case <-time.After(3 * time.Second):
		t.Fatal("first tool did not start")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !startedA.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("PrintJSON: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("PrintJSON hung after cancel")
	}

	raw, err := os.ReadFile(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"role":"assistant"`)) {
		t.Fatalf("assistant tool call missing from JSONL:\n%s", raw)
	}
	if !bytes.Contains(raw, []byte("result-a")) {
		t.Fatalf("completed result missing from JSONL:\n%s", raw)
	}
	if !bytes.Contains(raw, []byte("call_a")) || !bytes.Contains(raw, []byte("call_b")) {
		t.Fatalf("tool call ids missing from JSONL:\n%s", raw)
	}

	opened, err := session.Open(sess.File())
	if err != nil {
		t.Fatal(err)
	}
	restored := session.RestoreAIMessages(session.ContextEntries(opened))
	var sawAssistant, sawA bool
	for _, m := range restored {
		if m.Assistant != nil && len(m.Assistant.ToolCalls()) == 2 {
			sawAssistant = true
		}
		if m.ToolCallID == "call_a" && m.Content == "result-a" {
			sawA = true
		}
	}
	if !sawAssistant || !sawA {
		t.Fatalf("reopened session lost turn: %+v", restored)
	}

	var next bytes.Buffer
	if err := e.PrintJSON(context.Background(), &next, e.History(), "continue", nil); err != nil {
		t.Fatal(err)
	}
	var sawResult bool
	for _, m := range secondReq {
		if m.ToolCallID == "call_a" && m.Content == "result-a" {
			sawResult = true
		}
	}
	if !sawResult {
		t.Fatalf("next turn lost completed result: %+v", secondReq)
	}
}
