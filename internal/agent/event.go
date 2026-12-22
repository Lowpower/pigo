package agent

import (
	"context"
	"encoding/json"

	"github.com/Lowpower/pigo/internal/ai"
)

// Message roles in the agent transcript.
const (
	RoleUser       = "user"
	RoleAssistant  = "assistant"
	RoleToolResult = "toolResult"
)

// Msg is one entry in the agent transcript (user / assistant / toolResult).
type Msg struct {
	Role string `json:"role"`

	// RoleUser: the prompt text. RoleToolResult: the tool output text.
	Text string `json:"text,omitempty"`

	// RoleAssistant: the streamed assistant message.
	Assistant *ai.AssistantMessage `json:"assistant,omitempty"`

	// RoleToolResult metadata.
	ToolCallID     string              `json:"toolCallId,omitempty"`
	ToolName       string              `json:"toolName,omitempty"`
	IsError        bool                `json:"isError,omitempty"`
	AddedToolNames []string            `json:"addedToolNames,omitempty"`
	Usage          *ai.Usage           `json:"usage,omitempty"`
	NestedCalls    *ai.NestedToolCalls `json:"nestedCalls,omitempty"`
	Structured     json.RawMessage     `json:"structuredContent,omitempty"`
	// Details is UI-only tool data, such as an edit diff. It is not sent to the model.
	Details json.RawMessage `json:"details,omitempty"`
	// DurationMs is the recorded execution time. Nil means the tool did not run.
	// A pointer to 0 means it finished in under a millisecond.
	DurationMs *int `json:"durationMs,omitempty"`

	// Images are user-message attachments.
	Images []ai.ImageContent `json:"images,omitempty"`
}

// EventType enumerates AgentEvent variants.
type EventType string

// AgentEvent variant tags.
const (
	EventAgentStart    EventType = "agent_start"
	EventAgentEnd      EventType = "agent_end"
	EventTurnStart     EventType = "turn_start"
	EventTurnEnd       EventType = "turn_end"
	EventMessageStart  EventType = "message_start"
	EventMessageUpdate EventType = "message_update"
	EventMessageEnd    EventType = "message_end"
	EventToolStart     EventType = "tool_execution_start"
	EventToolUpdate    EventType = "tool_execution_update"
	EventToolEnd       EventType = "tool_execution_end"
)

// Event is a single AgentEvent. Type selects which fields are meaningful.
type Event struct {
	Type EventType

	// message_start / message_update / message_end / turn_end: the assistant message.
	Assistant *ai.AssistantMessage
	// message_update: the underlying provider event.
	AIEvent *ai.Event

	// tool_execution_start / tool_execution_update / tool_execution_end.
	ToolCallID       string
	ParentToolCallID string
	ToolName         string
	Args             map[string]any
	Result           string
	IsError          bool
	// Details is UI-only data recorded with a tool result.
	Details json.RawMessage
	// DurationMs is the recorded execution time for tool_execution_end.
	// Nil omits the field. A pointer to 0 is a finished call under one millisecond.
	DurationMs *int

	// turn_end: the tool results produced this turn.
	ToolResults []Msg
	// agent_end: the full transcript.
	Messages []Msg
	// agent_end: whether the session will auto-retry the last assistant error.
	WillRetry bool

	// message_start / message_end for user and toolResult (assistant still uses Assistant).
	Msg *Msg
}

// Stream is a channel-backed stream of AgentEvents.
type Stream struct {
	ch chan Event
}

func newStream(buffer int) *Stream { return &Stream{ch: make(chan Event, buffer)} }

func (s *Stream) push(ctx context.Context, ev Event) bool {
	select {
	case s.ch <- ev:
		return true
	default:
	}
	select {
	case s.ch <- ev:
		return true
	case <-ctx.Done():
		// The consumer may still be draining after cancel. Deliver if the
		// buffer has space; drop only when the send would block.
		select {
		case s.ch <- ev:
			return true
		default:
			return false
		}
	}
}

func (s *Stream) end() { close(s.ch) }

// Finished returns a stream that emits AgentEnd and closes.
func Finished(msgs []Msg) *Stream {
	s := newStream(1)
	go func() {
		defer s.end()
		s.ch <- Event{Type: EventAgentEnd, Messages: msgs}
	}()
	return s
}

// Events returns the receive channel to range over.
func (s *Stream) Events() <-chan Event { return s.ch }

// Collect drains the stream and returns all events.
func (s *Stream) Collect() []Event {
	var out []Event
	for ev := range s.ch {
		out = append(out, ev)
	}
	return out
}
