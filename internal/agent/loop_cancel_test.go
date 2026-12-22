package agent

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
)

func twoNamedCalls() *ai.AssistantMessage {
	return &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopToolUse,
		Content: []*ai.Content{
			{Type: ai.KindToolCall, ToolID: "call_a", ToolName: "first", Arguments: map[string]any{}},
			{Type: ai.KindToolCall, ToolID: "call_b", ToolName: "second", Arguments: map[string]any{}},
		},
	}
}

func TestLoopCancelAfterFirstKeepsResultAndSkipsSequentialSibling(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var startedB atomic.Bool
	exec := ToolFunc(func(ctx context.Context, c ToolCall) (string, bool) {
		if c.ID == "call_b" {
			startedB.Store(true)
			select {
			case <-ctx.Done():
				return "second-saw-cancel", true
			case <-time.After(2 * time.Second):
				return "result-b", false
			}
		}
		return "result-a", false
	})

	stream := Run(ctx, scriptedProvider(twoNamedCalls(), textMessage("should-not-run")), ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}},
	}, exec, Config{
		Model:         "test",
		ToolExecution: Sequential,
		OnLifecycle: func(ev Event) {
			if ev.Type == EventToolEnd && ev.ToolCallID == "call_a" {
				cancel()
			}
		},
	})

	events := stream.Collect()
	if startedB.Load() {
		t.Fatal("sequential sibling started after cancel")
	}

	var end Event
	for _, ev := range events {
		if ev.Type == EventAgentEnd {
			end = ev
		}
	}
	if end.Type != EventAgentEnd {
		t.Fatal("missing agent_end after batch cancel")
	}

	got := map[string]Msg{}
	for _, m := range end.Messages {
		if m.Role == RoleToolResult {
			got[m.ToolCallID] = m
		}
	}
	if got["call_a"].Text != "result-a" || got["call_a"].IsError {
		t.Fatalf("completed result = %+v", got["call_a"])
	}
	if got["call_b"].Text != "Operation aborted" || !got["call_b"].IsError {
		t.Fatalf("skipped result = %+v", got["call_b"])
	}
	if got["call_b"].DurationMs != nil {
		t.Fatalf("skipped call recorded duration %v", got["call_b"].DurationMs)
	}
}

func TestLoopCancelAfterFirstKeepsParallelCompletedResult(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	exec := ToolFunc(func(ctx context.Context, c ToolCall) (string, bool) {
		if c.ID == "call_b" {
			select {
			case <-ctx.Done():
				return "second-saw-cancel", true
			case <-time.After(2 * time.Second):
				return "result-b", false
			}
		}
		return "result-a", false
	})

	stream := Run(ctx, scriptedProvider(twoNamedCalls(), textMessage("should-not-run")), ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}},
	}, exec, Config{
		Model:         "test",
		ToolExecution: Parallel,
		OnLifecycle: func(ev Event) {
			if ev.Type == EventToolEnd && ev.ToolCallID == "call_a" {
				cancel()
			}
		},
	})

	events := stream.Collect()
	var end Event
	for _, ev := range events {
		if ev.Type == EventAgentEnd {
			end = ev
		}
	}
	if end.Type != EventAgentEnd {
		t.Fatal("missing agent_end after parallel batch cancel")
	}

	got := map[string]Msg{}
	for _, m := range end.Messages {
		if m.Role == RoleToolResult {
			got[m.ToolCallID] = m
		}
	}
	if got["call_a"].Text != "result-a" || got["call_a"].IsError {
		t.Fatalf("completed result = %+v", got["call_a"])
	}
	if got["call_b"].ToolCallID != "call_b" || got["call_b"].Text == "" {
		t.Fatalf("parallel sibling missing result: %+v", got["call_b"])
	}
}

func TestLoopCancelDuringFirstSequentialDoesNotStartSibling(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	entered := make(chan struct{})
	var startedB atomic.Bool
	exec := ToolFunc(func(ctx context.Context, c ToolCall) (string, bool) {
		if c.ID == "call_b" {
			startedB.Store(true)
			return "result-b", false
		}
		close(entered)
		select {
		case <-ctx.Done():
			return "result-a", false
		case <-time.After(2 * time.Second):
			return "result-a", false
		}
	})

	stream := Run(ctx, scriptedProvider(twoNamedCalls(), textMessage("should-not-run")), ai.Context{
		Messages: []ai.Message{{Role: ai.RoleUser, Content: "go"}},
	}, exec, Config{Model: "test", ToolExecution: Sequential})

	done := make(chan []Event, 1)
	go func() { done <- stream.Collect() }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first tool did not start")
	}
	cancel()

	var events []Event
	select {
	case events = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream hung after cancel")
	}
	if startedB.Load() {
		t.Fatal("sequential sibling started after cancel during first tool")
	}

	var end Event
	for _, ev := range events {
		if ev.Type == EventAgentEnd {
			end = ev
		}
	}
	if end.Type != EventAgentEnd {
		t.Fatal("missing agent_end")
	}
	got := map[string]string{}
	for _, m := range end.Messages {
		if m.Role == RoleToolResult {
			got[m.ToolCallID] = m.Text
		}
	}
	if got["call_a"] != "result-a" {
		t.Fatalf("completed result lost: %v", got)
	}
	if got["call_b"] != "Operation aborted" {
		t.Fatalf("skipped result = %q", got["call_b"])
	}
}

func TestStreamPushDeliversAfterCancelWhenConsumerReads(t *testing.T) {
	s := newStream(1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan Event, 1)
	go func() {
		done <- <-s.Events()
	}()
	if !s.push(ctx, Event{Type: EventAgentEnd}) {
		t.Fatal("push dropped agent_end after cancel while consumer was reading")
	}
	select {
	case ev := <-done:
		if ev.Type != EventAgentEnd {
			t.Fatalf("got %s", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("consumer did not receive event")
	}
}
