package agent

import (
	"encoding/json"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
)

func TestToJSONMessageUpdateStripsPartialAndCumulativeMessage(t *testing.T) {
	msg := &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{Input: 3, Output: 5, TotalTokens: 8},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "hi"}},
	}
	aiEv := &ai.Event{
		Type:         ai.EventTextDelta,
		ContentIndex: 0,
		Delta:        "hi",
		Partial:      msg,
	}
	got, err := ToJSON(Event{Type: EventMessageUpdate, Assistant: msg, AIEvent: aiEv})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	if payload["type"] != "message_update" {
		t.Fatalf("type = %v", payload["type"])
	}
	if _, ok := payload["message"]; ok {
		t.Fatalf("message_update must not include cumulative message: %s", raw)
	}
	if _, ok := payload["text"]; ok {
		t.Fatalf("message_update must not include shortcut text: %s", raw)
	}
	usage, _ := payload["usage"].(map[string]any)
	if usage["input"] != float64(3) || usage["output"] != float64(5) {
		t.Fatalf("usage = %v", payload["usage"])
	}
	ame, _ := payload["assistantMessageEvent"].(map[string]any)
	if ame["type"] != "text_delta" || ame["delta"] != "hi" || ame["contentIndex"] != float64(0) {
		t.Fatalf("assistantMessageEvent = %v", ame)
	}
	if _, ok := ame["partial"]; ok {
		t.Fatalf("partial must be stripped: %s", raw)
	}
}

func TestToJSONToolCallStartIncludesIDAndName(t *testing.T) {
	msg := &ai.AssistantMessage{
		Role: ai.RoleAssistant,
		Content: []*ai.Content{{
			Type:      ai.KindToolCall,
			ToolID:    "call_1",
			ToolName:  "bash",
			Arguments: map[string]any{"command": "ls"},
		}},
	}
	aiEv := &ai.Event{Type: ai.EventToolCallStart, ContentIndex: 0, Partial: msg}
	got, err := ToJSON(Event{Type: EventMessageUpdate, Assistant: msg, AIEvent: aiEv})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	ame, _ := payload["assistantMessageEvent"].(map[string]any)
	if ame["type"] != "toolcall_start" || ame["id"] != "call_1" || ame["toolName"] != "bash" {
		t.Fatalf("toolcall_start = %v", ame)
	}
	if _, ok := ame["partial"]; ok {
		t.Fatalf("partial leaked: %s", raw)
	}
}

func TestToJSONNestedToolEventIncludesParent(t *testing.T) {
	got, err := ToJSON(Event{
		Type:             EventToolStart,
		ToolCallID:       "call-1/1",
		ParentToolCallID: "call-1",
		ToolName:         "child",
		Args:             map[string]any{"k": "v"},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		t.Fatal(string(raw))
	}
	if payload["parentToolCallId"] != "call-1" || payload["toolCallId"] != "call-1/1" {
		t.Fatalf("payload=%v", payload)
	}
}

func TestToJSONToolEndKeepsZeroDuration(t *testing.T) {
	zero := 0
	got, err := ToJSON(Event{
		Type: EventToolEnd, ToolCallID: "c1", ToolName: "bash", Result: "ok", DurationMs: &zero,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		t.Fatal(string(raw))
	}
	if payload["durationMs"] != float64(0) {
		t.Fatalf("durationMs = %v, want 0", payload["durationMs"])
	}

	got, err = ToJSON(Event{Type: EventToolEnd, ToolCallID: "c1", ToolName: "bash", Result: "skipped", IsError: true})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(got)
	payload = map[string]any{}
	if json.Unmarshal(raw, &payload) != nil {
		t.Fatal(string(raw))
	}
	if _, ok := payload["durationMs"]; ok {
		t.Fatalf("unrun tool included durationMs: %s", raw)
	}
}

func TestMsgJSONIncludesEditDetails(t *testing.T) {
	raw := json.RawMessage(`{"diff":"+1 hi","patch":"--- a\n","firstChangedLine":1}`)
	got := msgJSON(Msg{Role: RoleToolResult, ToolCallID: "c1", ToolName: "edit", Text: "ok", Details: raw})
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if json.Unmarshal(encoded, &payload) != nil {
		t.Fatal(string(encoded))
	}
	details, _ := payload["details"].(map[string]any)
	if details["diff"] != "+1 hi" || details["firstChangedLine"] != float64(1) {
		t.Fatalf("details = %#v", payload["details"])
	}
	end, err := ToJSON(Event{Type: EventToolEnd, ToolCallID: "c1", ToolName: "edit", Result: "ok", Details: raw})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ = json.Marshal(end)
	payload = map[string]any{}
	if json.Unmarshal(encoded, &payload) != nil {
		t.Fatal(string(encoded))
	}
	details, _ = payload["details"].(map[string]any)
	if details["patch"] != "--- a\n" {
		t.Fatalf("tool end details = %#v", payload["details"])
	}
}

func TestMsgJSONKeepsZeroDuration(t *testing.T) {
	zero := 0
	raw, err := json.Marshal(msgJSON(Msg{
		Role: RoleToolResult, ToolCallID: "c1", ToolName: "bash", Text: "ok", DurationMs: &zero,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if json.Unmarshal(raw, &payload) != nil {
		t.Fatal(string(raw))
	}
	if payload["durationMs"] != float64(0) {
		t.Fatalf("durationMs = %v, raw %s", payload["durationMs"], raw)
	}
}

func TestToJSONAgentEndIncludesWillRetry(t *testing.T) {
	got, err := ToJSON(Event{
		Type: EventAgentEnd,
		Messages: []Msg{
			{Role: RoleUser, Text: "hi"},
			{Role: RoleAssistant, Assistant: &ai.AssistantMessage{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopStop,
				Content:    []*ai.Content{{Type: ai.KindText, Text: "yo"}},
			}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got)
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	if payload["type"] != "agent_end" {
		t.Fatalf("type = %v", payload["type"])
	}
	if payload["willRetry"] != false {
		t.Fatalf("willRetry = %v, want false", payload["willRetry"])
	}
	msgs, _ := payload["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("messages = %v", payload["messages"])
	}
	u, _ := msgs[0].(map[string]any)
	if u["role"] != "user" || u["content"] != "hi" {
		t.Fatalf("user message = %v", u)
	}
}
