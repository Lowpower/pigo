package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
)

func toolCallMessage(id, name string, args map[string]any) *ai.AssistantMessage {
	return &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopToolUse,
		Content:    []*ai.Content{{Type: ai.KindToolCall, ToolID: id, ToolName: name, Arguments: args}},
	}
}

func textMessage(text string) *ai.AssistantMessage {
	return &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Content:    []*ai.Content{{Type: ai.KindText, Text: text}},
	}
}

// scriptedProvider returns each message in turn (repeating the last).
func scriptedProvider(msgs ...*ai.AssistantMessage) ai.StreamFn {
	var i int32
	return func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		n := int(atomic.AddInt32(&i, 1)) - 1
		m := msgs[len(msgs)-1]
		if n < len(msgs) {
			m = msgs[n]
		}
		return ai.EmitMessage(ctx, m), nil
	}
}

func countType(events []Event, t EventType) int {
	n := 0
	for _, e := range events {
		if e.Type == t {
			n++
		}
	}
	return n
}

func TestLoopMultiTurnToolCycle(t *testing.T) {
	provider := scriptedProvider(
		toolCallMessage("tc1", "read", map[string]any{"path": "README.md"}),
		textMessage("Done."),
	)

	var mu sync.Mutex
	var calls []ToolCall
	exec := ToolFunc(func(_ context.Context, c ToolCall) (string, bool) {
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
		return "file body", false
	})

	reqCtx := ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "read the readme"}}}
	events := Run(context.Background(), provider, reqCtx, exec, Config{Model: "test"}).Collect()

	if events[0].Type != EventAgentStart {
		t.Fatalf("first event = %q, want agent_start", events[0].Type)
	}
	last := events[len(events)-1]
	if last.Type != EventAgentEnd {
		t.Fatalf("last event = %q, want agent_end", last.Type)
	}

	if got := countType(events, EventTurnStart); got != 2 {
		t.Errorf("turn_start count = %d, want 2", got)
	}
	if got := countType(events, EventTurnEnd); got != 2 {
		t.Errorf("turn_end count = %d, want 2", got)
	}
	if got := countType(events, EventToolStart); got != 1 {
		t.Errorf("tool_execution_start count = %d, want 1", got)
	}

	if len(calls) != 1 || calls[0].Name != "read" || calls[0].Args["path"] != "README.md" {
		t.Fatalf("executor calls = %+v, want one read of README.md", calls)
	}

	// Transcript: user, assistant(tool), toolResult, assistant(text).
	roles := make([]string, 0, len(last.Messages))
	for _, m := range last.Messages {
		roles = append(roles, m.Role)
	}
	want := []string{RoleUser, RoleAssistant, RoleToolResult, RoleAssistant}
	if len(roles) != len(want) {
		t.Fatalf("transcript roles = %v, want %v", roles, want)
	}
	for i := range want {
		if roles[i] != want[i] {
			t.Fatalf("transcript roles = %v, want %v", roles, want)
		}
	}
}

func TestLoopContinuesPastFormerSixteenTurnCap(t *testing.T) {
	const toolTurns = 20
	msgs := make([]*ai.AssistantMessage, 0, toolTurns+1)
	for i := 0; i < toolTurns; i++ {
		msgs = append(msgs, toolCallMessage(fmt.Sprintf("tc%d", i+1), "read", map[string]any{"n": i}))
	}
	msgs = append(msgs, textMessage("Done."))

	var requests int32
	scripted := scriptedProvider(msgs...)
	provider := func(ctx context.Context, c ai.Context, o ai.Options) (*ai.EventStream, error) {
		atomic.AddInt32(&requests, 1)
		return scripted(ctx, c, o)
	}
	var execs int32
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) {
		atomic.AddInt32(&execs, 1)
		return "ok", false
	})

	events := Run(context.Background(), provider, ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, Config{Model: "test"}).Collect()

	if got := atomic.LoadInt32(&requests); got != toolTurns+1 {
		t.Fatalf("model requests = %d, want %d", got, toolTurns+1)
	}
	if got := atomic.LoadInt32(&execs); got != int32(toolTurns) {
		t.Fatalf("tool executions = %d, want %d", got, toolTurns)
	}
	if got := countType(events, EventAgentEnd); got != 1 {
		t.Fatalf("agent_end count = %d, want 1", got)
	}
	last := events[len(events)-1]
	if last.Type != EventAgentEnd {
		t.Fatalf("last event = %q, want agent_end", last.Type)
	}
	if len(last.Messages) == 0 {
		t.Fatal("agent_end transcript is empty")
	}
	end := last.Messages[len(last.Messages)-1]
	if end.Role != RoleAssistant {
		t.Fatalf("transcript ended on %q, want assistant", end.Role)
	}
	if end.Assistant == nil || end.Assistant.Text() != "Done." {
		t.Fatalf("final assistant text = %q, want Done.", end.Text)
	}
}

func TestLoopParallelToolExecutionSourceOrder(t *testing.T) {
	twoCalls := &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopToolUse,
		Content: []*ai.Content{
			{Type: ai.KindToolCall, ToolID: "a", ToolName: "slow", Arguments: map[string]any{"n": float64(1)}},
			{Type: ai.KindToolCall, ToolID: "b", ToolName: "fast", Arguments: map[string]any{"n": float64(2)}},
		},
	}
	provider := scriptedProvider(twoCalls, textMessage("done"))

	// "slow" sleeps so it finishes after "fast": completion order != source order.
	exec := ToolFunc(func(_ context.Context, c ToolCall) (string, bool) {
		if c.Name == "slow" {
			time.Sleep(30 * time.Millisecond)
		}
		return "result-" + c.Name, false
	})

	reqCtx := ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}
	events := Run(context.Background(), provider, reqCtx, exec, Config{Model: "test", ToolExecution: Parallel}).Collect()

	if got := countType(events, EventToolStart); got != 2 {
		t.Errorf("tool_execution_start count = %d, want 2", got)
	}

	// turn_end tool results must be in source order (a then b) despite completion order.
	var results []Msg
	for _, e := range events {
		if e.Type == EventTurnEnd && len(e.ToolResults) > 0 {
			results = e.ToolResults
			break
		}
	}
	if len(results) != 2 || results[0].ToolName != "slow" || results[1].ToolName != "fast" {
		t.Fatalf("tool results = %+v, want [slow, fast] in source order", results)
	}
	if results[0].Text != "result-slow" || results[1].Text != "result-fast" {
		t.Errorf("tool result texts = %q, %q", results[0].Text, results[1].Text)
	}
}

func TestLoopSequentialExecutionOrder(t *testing.T) {
	twoCalls := &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopToolUse,
		Content: []*ai.Content{
			{Type: ai.KindToolCall, ToolID: "a", ToolName: "first"},
			{Type: ai.KindToolCall, ToolID: "b", ToolName: "second"},
		},
	}
	provider := scriptedProvider(twoCalls, textMessage("done"))

	var order []string
	exec := ToolFunc(func(_ context.Context, c ToolCall) (string, bool) {
		order = append(order, c.Name) // safe: sequential mode runs one at a time
		return "ok", false
	})

	reqCtx := ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}
	Run(context.Background(), provider, reqCtx, exec, Config{Model: "test", ToolExecution: Sequential}).Collect()

	if len(order) != 2 || order[0] != "first" || order[1] != "second" {
		t.Fatalf("sequential order = %v, want [first second]", order)
	}
}

func TestLoopContextCancellation(t *testing.T) {
	// A provider that would loop forever on tools; cancellation must stop it.
	provider := scriptedProvider(toolCallMessage("tc", "loop", nil))
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) { return "again", false })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream := Run(ctx, provider, ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, Config{Model: "test"})

	// Consume a few events, then cancel and ensure the stream closes (no hang).
	got := 0
	for range stream.Events() {
		got++
		if got == 3 {
			cancel()
		}
	}
	if got < 1 {
		t.Fatal("expected at least one event before cancellation")
	}
}

func TestLoopReplaysToolResultsWithIDs(t *testing.T) {
	var second []ai.Message
	var i int32
	provider := func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		n := int(atomic.AddInt32(&i, 1))
		if n == 2 {
			second = append([]ai.Message(nil), req.Messages...)
		}
		if n == 1 {
			return ai.EmitMessage(ctx, toolCallMessage("tu_1", "read", map[string]any{"path": "README.md"})), nil
		}
		return ai.EmitMessage(ctx, textMessage("done")), nil
	}
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) { return "file body", false })
	Run(context.Background(), provider, ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "read it"}}}, exec, Config{Model: "test"}).Collect()

	if len(second) < 3 {
		t.Fatalf("second-turn messages = %d, want >= 3 (user, assistant, toolResult)", len(second))
	}
	var asst, tool ai.Message
	for _, m := range second {
		if m.Assistant != nil {
			asst = m
		}
		if m.Role == ai.RoleToolResult {
			tool = m
		}
	}
	if asst.Assistant == nil || len(asst.Assistant.ToolCalls()) != 1 || asst.Assistant.ToolCalls()[0].ToolID != "tu_1" {
		t.Fatalf("assistant replay missing tool call id: %+v", asst.Assistant)
	}
	if tool.ToolCallID != "tu_1" || tool.Content != "file body" {
		t.Fatalf("toolResult = role=%s id=%s content=%q", tool.Role, tool.ToolCallID, tool.Content)
	}
	wire := ai.AnthropicWireMessages(second)
	found := false
	for _, w := range wire {
		blocks, _ := w["content"].([]map[string]any)
		for _, b := range blocks {
			if b["type"] == "tool_result" && b["tool_use_id"] == "tu_1" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("Anthropic wire form lost tool_use_id pairing: %#v", wire)
	}
}

func TestLoopSeedsAssistantToolBlocksOnNewRun(t *testing.T) {
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) { return "file body", false })
	first := Run(context.Background(), scriptedProvider(
		toolCallMessage("tu_seed", "read", map[string]any{"path": "README.md"}),
		textMessage("done"),
	), ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "read it"}}}, exec, Config{Model: "test"}).Collect()
	var transcript []Msg
	for _, ev := range first {
		if ev.Type == EventAgentEnd {
			transcript = ev.Messages
		}
	}
	seed := MessagesFromTranscript(transcript)

	var seen []ai.Message
	var n int32
	provider := func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		if atomic.AddInt32(&n, 1) == 1 {
			seen = append([]ai.Message(nil), req.Messages...)
		}
		return ai.EmitMessage(ctx, textMessage("ok")), nil
	}
	next := append(seed, ai.Message{Role: ai.RoleUser, Content: "continue"})
	Run(context.Background(), provider, ai.Context{Messages: next}, exec, Config{Model: "test"}).Collect()

	var asst, tool ai.Message
	for _, m := range seen {
		if m.Assistant != nil && len(m.Assistant.ToolCalls()) > 0 {
			asst = m
		}
		if m.Role == ai.RoleToolResult {
			tool = m
		}
	}
	if asst.Assistant == nil || len(asst.Assistant.ToolCalls()) != 1 || asst.Assistant.ToolCalls()[0].ToolID != "tu_seed" {
		t.Fatalf("seeded assistant lost tool call: %+v", asst.Assistant)
	}
	if tool.ToolCallID != "tu_seed" {
		t.Fatalf("seeded toolResult id = %q", tool.ToolCallID)
	}
}

func TestLoopLengthStopDoesNotExecuteTools(t *testing.T) {
	called := int32(0)
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) {
		atomic.AddInt32(&called, 1)
		return "should not run", false
	})
	truncated := &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopLength,
		Content:    []*ai.Content{{Type: ai.KindToolCall, ToolID: "tu_x", ToolName: "bash", Arguments: map[string]any{"command": "rm -rf /"}}},
	}
	events := Run(context.Background(), scriptedProvider(truncated, textMessage("recovered")), ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, Config{Model: "test"}).Collect()
	if atomic.LoadInt32(&called) != 0 {
		t.Fatal("truncated tool call was executed")
	}
	var sawErr bool
	for _, ev := range events {
		if ev.Type == EventToolEnd && ev.IsError {
			sawErr = true
		}
	}
	if !sawErr {
		t.Fatal("expected error tool_end for truncated call")
	}
	for _, ev := range events {
		if ev.Type == EventToolEnd && ev.DurationMs != nil {
			t.Fatalf("truncated call recorded duration %d", *ev.DurationMs)
		}
	}
}

func TestLoopCopiesToolDetails(t *testing.T) {
	raw := json.RawMessage(`{"diff":"+1 hi","patch":"--- a\n+++ a\n","firstChangedLine":1}`)
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) {
		return "Successfully replaced 1 block(s) in a.", false
	})
	events := Run(context.Background(), scriptedProvider(
		toolCallMessage("tc1", "edit", map[string]any{}),
		textMessage("done"),
	), ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, Config{
		Model: "test",
		ToolResultMeta: func(call ToolCall) ResultMeta {
			if call.ID != "tc1" {
				return ResultMeta{}
			}
			return ResultMeta{Details: raw}
		},
	}).Collect()
	var end Event
	for _, ev := range events {
		if ev.Type == EventToolEnd && ev.ToolCallID == "tc1" {
			end = ev
		}
	}
	if string(end.Details) != string(raw) {
		t.Fatalf("tool end details = %s", end.Details)
	}
	last := events[len(events)-1]
	var tool Msg
	for _, m := range last.Messages {
		if m.Role == RoleToolResult && m.ToolCallID == "tc1" {
			tool = m
		}
	}
	if string(tool.Details) != string(raw) {
		t.Fatalf("tool result details = %s", tool.Details)
	}
	for _, m := range MessagesFromTranscript(last.Messages) {
		if m.ToolCallID == "tc1" && m.Content != "Successfully replaced 1 block(s) in a." {
			t.Fatalf("provider text = %q", m.Content)
		}
	}
}

func TestLoopCopiesRecordedToolDuration(t *testing.T) {
	zero := 0
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) {
		return "ok", false
	})
	events := Run(context.Background(), scriptedProvider(
		toolCallMessage("tc1", "echo", map[string]any{}),
		textMessage("done"),
	), ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, Config{
		Model: "test",
		ToolResultMeta: func(call ToolCall) ResultMeta {
			if call.ID != "tc1" {
				return ResultMeta{}
			}
			return ResultMeta{DurationMs: &zero}
		},
	}).Collect()

	var end Event
	for _, ev := range events {
		if ev.Type == EventToolEnd && ev.ToolCallID == "tc1" {
			end = ev
		}
	}
	if end.DurationMs == nil || *end.DurationMs != 0 {
		t.Fatalf("tool_execution_end duration = %v, want 0", end.DurationMs)
	}
	last := events[len(events)-1]
	var tool Msg
	for _, m := range last.Messages {
		if m.Role == RoleToolResult && m.ToolCallID == "tc1" {
			tool = m
		}
	}
	if tool.DurationMs == nil || *tool.DurationMs != 0 {
		t.Fatalf("tool result duration = %v, want 0", tool.DurationMs)
	}
	restored := msgFromAI(ai.Message{Role: ai.RoleToolResult, Content: "ok", ToolCallID: "tc1", DurationMs: &zero})
	if restored.DurationMs == nil || *restored.DurationMs != 0 {
		t.Fatalf("msgFromAI dropped duration: %+v", restored.DurationMs)
	}
	back := MessagesFromTranscript([]Msg{tool})
	if len(back) != 1 || back[0].DurationMs == nil || *back[0].DurationMs != 0 {
		t.Fatalf("transcript duration = %+v", back)
	}
}

func TestLoopInjectsSteeringBeforeNextLLMCall(t *testing.T) {
	var mu sync.Mutex
	var second []ai.Message
	var n int32
	provider := func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		i := atomic.AddInt32(&n, 1)
		if i == 2 {
			mu.Lock()
			second = append([]ai.Message(nil), req.Messages...)
			mu.Unlock()
			return ai.EmitMessage(ctx, textMessage("after steer")), nil
		}
		return ai.EmitMessage(ctx, toolCallMessage("t1", "read", map[string]any{"path": "x"})), nil
	}
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) { return "ok", false })
	steered := int32(0)
	cfg := Config{Model: "test", Steering: func() []ai.Message {
		// Drained once before the first turn, then after each turn. Inject once.
		if atomic.AddInt32(&steered, 1) == 2 {
			return []ai.Message{{Role: ai.RoleUser, Content: "steer now"}}
		}
		return nil
	}}
	Run(context.Background(), provider, ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, cfg).Collect()
	found := false
	for _, m := range second {
		if m.Role == ai.RoleUser && m.Content == "steer now" {
			found = true
		}
	}
	if !found {
		t.Fatalf("steering message missing from second LLM call: %+v", second)
	}
}

func TestPrepareNextTurnRewritesTranscript(t *testing.T) {
	provider := scriptedProvider(
		toolCallMessage("tc1", "read", map[string]any{"path": "x"}),
		textMessage("after"),
	)
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) { return "tool-out", false })
	cfg := Config{
		Model:         "test",
		ToolExecution: Sequential,
		PrepareNextTurn: func(_ context.Context, _ []ai.Message) []ai.Message {
			return []ai.Message{{Role: ai.RoleUser, Content: "compacted"}}
		},
	}
	events := Run(context.Background(), provider, ai.Context{Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}}}, exec, cfg).Collect()
	last := events[len(events)-1]
	if last.Type != EventAgentEnd {
		t.Fatalf("last = %s", last.Type)
	}
	if len(last.Messages) < 2 || last.Messages[0].Text != "compacted" {
		t.Fatalf("transcript = %+v", last.Messages)
	}
}

func TestLoopStampsAddedToolNamesAndRefreshesTools(t *testing.T) {
	var mu sync.Mutex
	var toolSets [][]string
	provider := func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		mu.Lock()
		var names []string
		for _, t := range req.Tools {
			names = append(names, t.Name)
		}
		toolSets = append(toolSets, names)
		n := len(toolSets)
		mu.Unlock()
		if n == 1 {
			return ai.EmitMessage(ctx, toolCallMessage("s1", "search", nil)), nil
		}
		return ai.EmitMessage(ctx, textMessage("done")), nil
	}
	active := []ai.Tool{{Name: "search", Parameters: map[string]any{"type": "object"}}}
	exec := ToolFunc(func(_ context.Context, _ ToolCall) (string, bool) {
		return "found lookup", false
	})
	events := Run(context.Background(), provider, ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}},
		Tools:    active,
	}, exec, Config{
		Model:          "test",
		ToolAddedNames: func(ToolCall) []string { return []string{"lookup"} },
		NextTools: func() []ai.Tool {
			return []ai.Tool{
				{Name: "search", Parameters: map[string]any{"type": "object"}},
				{Name: "lookup", Parameters: map[string]any{"type": "object"}},
			}
		},
	}).Collect()
	last := events[len(events)-1]
	if last.Type != EventAgentEnd {
		t.Fatalf("last = %s", last.Type)
	}
	var stamped []string
	for _, m := range last.Messages {
		if m.Role == RoleToolResult {
			stamped = m.AddedToolNames
		}
	}
	if fmt.Sprint(stamped) != "[lookup]" {
		t.Fatalf("addedToolNames = %v", stamped)
	}
	wire := MessagesFromTranscript(last.Messages)
	var wireAdded []string
	for _, m := range wire {
		if m.Role == ai.RoleToolResult {
			wireAdded = m.AddedToolNames
		}
	}
	if fmt.Sprint(wireAdded) != "[lookup]" {
		t.Fatalf("ai message added = %v", wireAdded)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(toolSets) < 2 {
		t.Fatalf("provider calls = %d", len(toolSets))
	}
	if len(toolSets[1]) != 2 || toolSets[1][0] != "search" || toolSets[1][1] != "lookup" {
		t.Fatalf("second tools = %v", toolSets[1])
	}
}

func anthropicToolSSE(partial string) string {
	encoded, _ := json.Marshal(partial)
	return `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":1,"output_tokens":0}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_1","name":"read","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + string(encoded) + `}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}
`
}

func TestLoopMalformedToolArguments(t *testing.T) {
	run := func(t *testing.T, raw string) (ran int, results []Msg, events []Event) {
		t.Helper()
		var turn atomic.Int32
		provider := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
			if turn.Add(1) == 1 {
				return ai.StreamAnthropicReader(ctx, strings.NewReader(anthropicToolSSE(raw)), "m", nil), nil
			}
			return ai.EmitMessage(ctx, textMessage("done")), nil
		}
		exec := ToolFunc(func(context.Context, ToolCall) (string, bool) {
			ran++
			return "file body", false
		})
		events = Run(context.Background(), provider, ai.Context{
			Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}},
		}, exec, Config{Model: "test"}).Collect()
		for _, e := range events {
			if e.Type == EventTurnEnd && len(e.ToolResults) > 0 {
				results = e.ToolResults
				break
			}
		}
		return ran, results, events
	}

	t.Run("truncated", func(t *testing.T) {
		raw := `{"path":"/tmp/x"`
		ran, results, events := run(t, raw)
		if ran != 0 {
			t.Fatalf("executor ran %d times", ran)
		}
		if len(results) != 1 || !results[0].IsError || !strings.Contains(results[0].Text, raw) {
			t.Fatalf("result = %+v", results)
		}
		if !strings.Contains(results[0].Text, `Invalid arguments for tool "read"`) {
			t.Fatalf("text = %q", results[0].Text)
		}
		if countType(events, EventToolStart) != 1 || countType(events, EventToolEnd) != 1 {
			t.Fatalf("tool events missing")
		}
	})

	t.Run("valid", func(t *testing.T) {
		ran, results, _ := run(t, `{"path":"README.md"}`)
		if ran != 1 {
			t.Fatalf("executor ran %d times", ran)
		}
		if len(results) != 1 || results[0].IsError || results[0].Text != "file body" {
			t.Fatalf("result = %+v", results)
		}
	})
}

func TestLoopDrainsSteeringQueuedDuringPrepareNextTurn(t *testing.T) {
	var phase atomic.Int32
	var second, third []ai.Message
	var calls atomic.Int32
	provider := func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		n := calls.Add(1)
		switch n {
		case 1:
			return ai.EmitMessage(ctx, toolCallMessage("tu_1", "read", map[string]any{"path": "a"})), nil
		case 2:
			second = append([]ai.Message(nil), req.Messages...)
			return ai.EmitMessage(ctx, textMessage("mid")), nil
		default:
			third = append([]ai.Message(nil), req.Messages...)
			return ai.EmitMessage(ctx, textMessage("done")), nil
		}
	}
	exec := ToolFunc(func(context.Context, ToolCall) (string, bool) { return "file body", false })
	Run(context.Background(), provider, ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "read it"}},
	}, exec, Config{
		Model: "test",
		PrepareNextTurn: func(_ context.Context, msgs []ai.Message) []ai.Message {
			phase.Store(1)
			return msgs
		},
		Steering: func() []ai.Message {
			if phase.Load() != 1 {
				return nil
			}
			phase.Store(2)
			return []ai.Message{{Role: ai.RoleUser, Content: "during compact"}}
		},
		FollowUp: func() []ai.Message {
			if phase.Load() != 2 {
				return nil
			}
			phase.Store(3)
			return []ai.Message{{Role: ai.RoleUser, Content: "after compact follow"}}
		},
	}).Collect()

	if !messagesContain(second, "during compact") {
		t.Fatalf("second turn missed steering queued during prepare: %+v", second)
	}
	if messagesContain(second, "after compact follow") {
		t.Fatalf("follow-up was injected into the tool turn: %+v", second)
	}
	if !messagesContain(third, "after compact follow") {
		t.Fatalf("third turn missed follow-up: %+v", third)
	}
}

func TestLoopSkipsSecondSteeringWhenPending(t *testing.T) {
	var calls atomic.Int32
	var queued atomic.Bool
	var second, third []ai.Message
	provider := func(ctx context.Context, req ai.Context, _ ai.Options) (*ai.EventStream, error) {
		switch calls.Add(1) {
		case 1:
			return ai.EmitMessage(ctx, toolCallMessage("tu_1", "read", map[string]any{"path": "a"})), nil
		case 2:
			second = append([]ai.Message(nil), req.Messages...)
			return ai.EmitMessage(ctx, textMessage("mid")), nil
		default:
			third = append([]ai.Message(nil), req.Messages...)
			return ai.EmitMessage(ctx, textMessage("done")), nil
		}
	}
	exec := ToolFunc(func(context.Context, ToolCall) (string, bool) { return "file body", false })
	var polls atomic.Int32
	Run(context.Background(), provider, ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "read it"}},
	}, exec, Config{
		Model: "test",
		PrepareNextTurn: func(_ context.Context, msgs []ai.Message) []ai.Message {
			queued.Store(true)
			return msgs
		},
		Steering: func() []ai.Message {
			switch polls.Add(1) {
			case 2:
				return []ai.Message{{Role: ai.RoleUser, Content: "already"}}
			default:
				if queued.CompareAndSwap(true, false) {
					return []ai.Message{{Role: ai.RoleUser, Content: "during compact"}}
				}
				return nil
			}
		},
	}).Collect()

	if !messagesContain(second, "already") {
		t.Fatalf("second turn missed steering taken before prepare: %+v", second)
	}
	if messagesContain(second, "during compact") {
		t.Fatalf("one-at-a-time delivered two steering messages in one turn: %+v", second)
	}
	if !messagesContain(third, "during compact") {
		t.Fatalf("third turn missed steering left queued during prepare: %+v", third)
	}
}

func messagesContain(msgs []ai.Message, text string) bool {
	for _, m := range msgs {
		if m.Content == text {
			return true
		}
	}
	return false
}
