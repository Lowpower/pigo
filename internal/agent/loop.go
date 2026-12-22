package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/telemetry"
	"github.com/Lowpower/pigo/internal/tools"
)

type turnOutcome int

const (
	turnContinue turnOutcome = iota
	turnComplete
	turnAbort
)

var errToolFailed = errors.New("tool error")

// Tool execution modes.
const (
	Sequential = "sequential"
	Parallel   = "parallel"
)

// ToolCall is a tool invocation requested by the model.
type ToolCall struct {
	ID   string
	Name string
	Args map[string]any
	// ArgumentsError is set when the finished argument text was not a JSON
	// object. The tool is not executed.
	ArgumentsError string
}

// ToolExecutor runs a tool call and returns its textual result. isError reports
// whether the tool failed (the result then describes the failure). Tools
// themselves live in internal/tools; the loop is tool-agnostic.
type ToolExecutor interface {
	Execute(ctx context.Context, call ToolCall) (result string, isError bool)
}

// ResultMeta is extra tool-result data the executor recorded for one call.
type ResultMeta struct {
	Usage      *ai.Usage
	Nested     *ai.NestedToolCalls
	Structured json.RawMessage
	// Details is UI-only tool data. It is stored on the tool result and omitted
	// from the provider transcript.
	Details json.RawMessage
	// DurationMs is the recorded execution time. Nil means the tool did not run.
	DurationMs *int
}

// ToolFunc adapts a function to ToolExecutor.
type ToolFunc func(ctx context.Context, call ToolCall) (string, bool)

// Execute implements ToolExecutor.
func (f ToolFunc) Execute(ctx context.Context, call ToolCall) (string, bool) {
	return f(ctx, call)
}

// Config controls the loop.
type Config struct {
	Model           string
	ToolExecution   string // Sequential | Parallel (default Parallel)
	Thinking        string // thinking level; forwarded to the provider
	ThinkingDisplay string // summarized|omitted; empty uses summarized
	// Steering is polled after every turn. Returned user messages are injected
	// before the next LLM call.
	Steering func() []ai.Message
	// FollowUp is polled when the model produced no tool calls.
	FollowUp func() []ai.Message
	// NewUserMessages are emitted as message_start/end after the first turn_start.
	// Historical context messages are not re-emitted.
	NewUserMessages []ai.Message
	SessionID       string
	Provider        string
	CacheRetention  string
	// PrepareNextTurn may rewrite the transcript after tool results, before
	// the next provider call (threshold compaction).
	PrepareNextTurn func(ctx context.Context, msgs []ai.Message) []ai.Message
	// RefreshMessages rebuilds the transcript from session state before each
	// provider call so append-only context edits apply inside a run.
	RefreshMessages func(msgs []ai.Message) []ai.Message
	// OnTurnBoundary runs after the assistant message and tool results are in
	// the transcript. continueTurn requests one more provider call when the
	// turn would otherwise stop. Error and aborted turns ignore it.
	OnTurnBoundary func(ctx context.Context, ev Event, transcript []ai.Message) (continueTurn bool)
	// OnLifecycle is invoked after lifecycle events are pushed, including
	// message_start/update/end and tool_execution_update.
	OnLifecycle func(Event)
	// OnMessageEnd may replace a finalized assistant message before it is
	// pushed as message_end and appended to the transcript.
	OnMessageEnd func(*ai.AssistantMessage) *ai.AssistantMessage
	// ToolAddedNames, if set, is consulted after each tool execution so
	// deferred-loading providers can stamp addedToolNames on the result.
	ToolAddedNames func(call ToolCall) []string
	// ToolResultMeta, if set, supplies usage, nested calls, structured content,
	// and UI details for the tool result message.
	ToolResultMeta func(call ToolCall) ResultMeta
	// PrepareTurn runs before each provider call.
	PrepareTurn func()
	// TurnSystem may append turn-only text to the system prompt.
	TurnSystem func(base string) string
	// NextTools, if set, replaces Context.Tools before each provider call so
	// newly activated tools are visible on the following turn.
	NextTools func() []ai.Tool
}

// Run drives the agent loop and returns a stream of AgentEvents. The loop runs
// turns until the model stops requesting tools. reqCtx.Messages seed the
// transcript; exec runs tool calls (may be nil if no tools are offered).
func Run(ctx context.Context, sf ai.StreamFn, reqCtx ai.Context, exec ToolExecutor, cfg Config) *Stream {
	if cfg.ToolExecution == "" {
		cfg.ToolExecution = Parallel
	}
	s := newStream(64)
	go func() {
		defer s.end()
		runLoop(ctx, sf, reqCtx, exec, cfg, s)
	}()
	return s
}

func runLoop(ctx context.Context, sf ai.StreamFn, reqCtx ai.Context, exec ToolExecutor, cfg Config, s *Stream) {
	ctx, runSpan := telemetry.Start(ctx, "pigo.run")
	defer runSpan.End()

	emit := func(ev Event) bool {
		ok := s.push(ctx, ev)
		if ok && cfg.OnLifecycle != nil {
			switch ev.Type {
			case EventAgentStart, EventAgentEnd, EventTurnStart, EventTurnEnd,
				EventToolStart, EventToolEnd, EventMessageStart, EventMessageUpdate,
				EventMessageEnd, EventToolUpdate:
				cfg.OnLifecycle(ev)
			}
		}
		return ok
	}

	// Seed the transcript from the request's messages, preserving assistant
	// tool-call blocks and toolResult pairing.
	transcript := make([]Msg, 0, len(reqCtx.Messages)+4)
	for _, m := range reqCtx.Messages {
		transcript = append(transcript, msgFromAI(m))
	}
	pending := drainQueue(cfg.Steering)

	if !emit(Event{Type: EventAgentStart}) {
		return
	}

	firstTurn := true
	for turn := 0; ; turn++ {
		turnCtx, turnSpan := telemetry.Start(ctx, "pigo.turn")
		turnSpan.SetAttribute("pigo.turn.index", turn)
		outcome := turnContinue
		func() {
			defer turnSpan.End()
			if !emit(Event{Type: EventTurnStart}) {
				outcome = turnAbort
				return
			}
			if firstTurn {
				for _, m := range cfg.NewUserMessages {
					msg := msgFromAI(m)
					if !emit(Event{Type: EventMessageStart, Msg: &msg}) {
						outcome = turnAbort
						return
					}
					if !emit(Event{Type: EventMessageEnd, Msg: &msg}) {
						outcome = turnAbort
						return
					}
				}
				firstTurn = false
			}
			if len(pending) > 0 {
				for _, m := range pending {
					msg := msgFromAI(m)
					if !emit(Event{Type: EventMessageStart, Msg: &msg}) {
						outcome = turnAbort
						return
					}
					if !emit(Event{Type: EventMessageEnd, Msg: &msg}) {
						outcome = turnAbort
						return
					}
					transcript = append(transcript, msg)
				}
			}
			if cfg.RefreshMessages != nil {
				transcript = transcriptFromAI(cfg.RefreshMessages(toAIMessages(transcript)))
			}

			aiCtx := ai.Context{System: reqCtx.System, Messages: toAIMessages(transcript), Tools: reqCtx.Tools}
			if cfg.PrepareTurn != nil {
				cfg.PrepareTurn()
			}
			if cfg.TurnSystem != nil {
				aiCtx.System = cfg.TurnSystem(aiCtx.System)
			}
			if cfg.NextTools != nil {
				aiCtx.Tools = cfg.NextTools()
			}
			message, ok := streamAssistant(turnCtx, sf, aiCtx, cfg, emit)
			if !ok {
				outcome = turnAbort
				return
			}
			transcript = append(transcript, Msg{Role: RoleAssistant, Assistant: message})

			if message.StopReason == ai.StopError || message.StopReason == ai.StopAborted {
				if !emit(Event{Type: EventTurnEnd, Assistant: message}) {
					outcome = turnAbort
					return
				}
				if cfg.OnTurnBoundary != nil {
					_ = cfg.OnTurnBoundary(turnCtx, Event{Type: EventTurnEnd, Assistant: message}, toAIMessages(transcript))
				}
				emit(Event{Type: EventAgentEnd, Messages: transcript})
				outcome = turnAbort
				return
			}

			toolCalls := toToolCalls(message)
			var toolResults []Msg
			toolsFinished := true
			// A length stop still materialises tool results as errors so the
			// next turn can continue; truncated calls are not executed.
			if len(toolCalls) > 0 {
				if message.StopReason == ai.StopLength {
					toolResults, ok = failToolCalls(toolCalls, emit)
					if !ok {
						outcome = turnAbort
						return
					}
				} else {
					toolResults, toolsFinished = executeToolCalls(turnCtx, toolCalls, exec, cfg, emit)
				}
				transcript = append(transcript, toolResults...)
				for i := range toolResults {
					m := toolResults[i]
					_ = emit(Event{Type: EventMessageStart, Msg: &m})
					_ = emit(Event{Type: EventMessageEnd, Msg: &m})
				}
			}

			_ = emit(Event{Type: EventTurnEnd, Assistant: message, ToolResults: toolResults})
			boundaryContinue := false
			if cfg.OnTurnBoundary != nil {
				boundaryContinue = cfg.OnTurnBoundary(turnCtx, Event{Type: EventTurnEnd, Assistant: message, ToolResults: toolResults}, toAIMessages(transcript))
			}
			if !toolsFinished || turnCtx.Err() != nil {
				emit(Event{Type: EventAgentEnd, Messages: transcript})
				outcome = turnAbort
				return
			}

			pending = drainQueue(cfg.Steering)
			if len(toolResults) == 0 && len(pending) == 0 {
				pending = drainQueue(cfg.FollowUp)
			}
			willContinue := len(toolResults) > 0 || len(pending) > 0 || boundaryContinue
			if !willContinue {
				outcome = turnComplete
			} else if len(toolResults) > 0 && cfg.PrepareNextTurn != nil {
				next := cfg.PrepareNextTurn(turnCtx, toAIMessages(transcript))
				transcript = transcriptFromAI(next)
				// Compaction runs inside PrepareNextTurn, after this turn's
				// steering drain. Poll again only when that drain returned
				// nothing. One-at-a-time mode already holds one message; a
				// second poll would deliver two in the same turn.
				if len(pending) == 0 {
					if extra := drainQueue(cfg.Steering); len(extra) > 0 {
						pending = append(pending, extra...)
					}
				}
			}
		}()
		if outcome == turnAbort {
			return
		}
		if outcome == turnComplete {
			break
		}
	}

	emit(Event{Type: EventAgentEnd, Messages: transcript})
}

// streamAssistant consumes one provider turn, forwarding message_start/update/end
// events and returning the final assistant message. ok is false if the context
// was cancelled while emitting.
func streamAssistant(ctx context.Context, sf ai.StreamFn, aiCtx ai.Context, cfg Config, emit func(Event) bool) (*ai.AssistantMessage, bool) {
	ctx, span := telemetry.Start(ctx, "pigo.llm_request")
	defer span.End()
	if cfg.Model != "" {
		span.SetAttribute("gen_ai.request.model", cfg.Model)
	}
	stream, err := sf(ctx, aiCtx, ai.Options{
		Model:           cfg.Model,
		Thinking:        cfg.Thinking,
		ThinkingDisplay: cfg.ThinkingDisplay,
		SessionID:       cfg.SessionID,
		Provider:        cfg.Provider,
		CacheRetention:  cfg.CacheRetention,
	})
	if err != nil {
		span.RecordError(err)
		msg := &ai.AssistantMessage{Role: ai.RoleAssistant, StopReason: ai.StopError, ErrorMessage: err.Error()}
		var routeErr *ai.VirtualRouteError
		if errors.As(err, &routeErr) {
			msg.API = ai.VirtualModelAPI
			msg.Provider = routeErr.Provider
			msg.Model = routeErr.Model
		}
		return emitAssistantEnd(cfg, emit, msg)
	}

	started := false
	var final *ai.AssistantMessage
	for ev := range stream.Events() {
		if !started && ev.Partial != nil {
			if !emit(Event{Type: EventMessageStart, Assistant: ev.Partial}) {
				return nil, false
			}
			started = true
		}
		evCopy := ev
		msg := ev.Partial
		if msg == nil {
			msg = ev.Message
		}
		if !emit(Event{Type: EventMessageUpdate, Assistant: msg, AIEvent: &evCopy}) {
			return nil, false
		}
		if ev.Type == ai.EventDone || ev.Type == ai.EventError {
			final = ev.Message
		}
	}
	if final == nil {
		final = &ai.AssistantMessage{Role: ai.RoleAssistant, StopReason: ai.StopError, ErrorMessage: "provider stream ended without a terminal event"}
	}
	if final.StopReason == ai.StopError {
		span.RecordError(errors.New("provider error"))
	}
	return emitAssistantEnd(cfg, emit, final)
}

func emitAssistantEnd(cfg Config, emit func(Event) bool, msg *ai.AssistantMessage) (*ai.AssistantMessage, bool) {
	if cfg.OnMessageEnd != nil {
		if next := cfg.OnMessageEnd(msg); next != nil {
			msg = next
		}
	}
	if !emit(Event{Type: EventMessageEnd, Assistant: msg}) {
		return nil, false
	}
	return msg, true
}

const operationAborted = "Operation aborted"

// executeToolCalls runs the tool calls sequentially or in parallel. Tool-result
// messages are returned in the model's source order regardless of completion
// order. finished is false if the context was cancelled. Completed results stay
// in the returned slice; calls that never started get an aborted error result
// and are not executed.
func executeToolCalls(ctx context.Context, calls []ToolCall, exec ToolExecutor, cfg Config, emit func(Event) bool) ([]Msg, bool) {
	results := make([]Msg, len(calls))

	skip := func(i int) {
		c := calls[i]
		_ = emit(Event{Type: EventToolStart, ToolCallID: c.ID, ToolName: c.Name, Args: c.Args})
		results[i] = Msg{Role: RoleToolResult, ToolCallID: c.ID, ToolName: c.Name, Text: operationAborted, IsError: true}
		_ = emit(Event{Type: EventToolEnd, ToolCallID: c.ID, ToolName: c.Name, Result: operationAborted, IsError: true})
	}

	run := func(i int) bool {
		c := calls[i]
		if ctx.Err() != nil {
			skip(i)
			return false
		}
		if !emit(Event{Type: EventToolStart, ToolCallID: c.ID, ToolName: c.Name, Args: c.Args}) {
			results[i] = Msg{Role: RoleToolResult, ToolCallID: c.ID, ToolName: c.Name, Text: operationAborted, IsError: true}
			return false
		}
		if ctx.Err() != nil {
			results[i] = Msg{Role: RoleToolResult, ToolCallID: c.ID, ToolName: c.Name, Text: operationAborted, IsError: true}
			_ = emit(Event{Type: EventToolEnd, ToolCallID: c.ID, ToolName: c.Name, Result: operationAborted, IsError: true})
			return false
		}
		var (
			out     string
			isError bool
		)
		toolCtx, span := telemetry.Start(ctx, "pigo.tool")
		span.SetAttribute("gen_ai.tool.name", c.Name)
		defer span.End()
		if c.ArgumentsError != "" {
			out, isError = fmt.Sprintf("Invalid arguments for tool %q: %s", c.Name, c.ArgumentsError), true
		} else if exec != nil {
			execCtx := tools.WithOutputUpdate(toolCtx, func(partial string) {
				_ = emit(Event{
					Type:       EventToolUpdate,
					ToolCallID: c.ID,
					ToolName:   c.Name,
					Args:       c.Args,
					Result:     partial,
				})
			})
			execCtx = WithToolEmitter(execCtx, emit)
			out, isError = exec.Execute(execCtx, c)
		} else {
			out, isError = fmt.Sprintf("no executor for tool %q", c.Name), true
		}
		if isError {
			span.RecordError(errToolFailed)
		}
		results[i] = Msg{Role: RoleToolResult, ToolCallID: c.ID, ToolName: c.Name, Text: out, IsError: isError, AddedToolNames: toolAddedNames(cfg, c)}
		var duration *int
		if cfg.ToolResultMeta != nil {
			meta := cfg.ToolResultMeta(c)
			results[i].Usage = meta.Usage
			results[i].NestedCalls = meta.Nested
			results[i].Structured = meta.Structured
			results[i].Details = append(json.RawMessage(nil), meta.Details...)
			results[i].DurationMs = meta.DurationMs
			duration = meta.DurationMs
		}
		return emit(Event{Type: EventToolEnd, ToolCallID: c.ID, ToolName: c.Name, Result: out, IsError: isError, Details: results[i].Details, DurationMs: duration})
	}

	finished := true
	if cfg.ToolExecution == Parallel && len(calls) > 1 {
		var wg sync.WaitGroup
		okFlags := make([]bool, len(calls))
		for i := range calls {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				okFlags[i] = run(i)
			}(i)
		}
		wg.Wait()
		for _, ok := range okFlags {
			if !ok {
				finished = false
			}
		}
		return results, finished && ctx.Err() == nil
	}

	for i := range calls {
		if ctx.Err() != nil {
			skip(i)
			finished = false
			continue
		}
		if !run(i) {
			finished = false
		}
	}
	return results, finished && ctx.Err() == nil
}

func failToolCalls(calls []ToolCall, emit func(Event) bool) ([]Msg, bool) {
	results := make([]Msg, len(calls))
	for i, c := range calls {
		if !emit(Event{Type: EventToolStart, ToolCallID: c.ID, ToolName: c.Name, Args: c.Args}) {
			return nil, false
		}
		out := "tool call aborted: assistant message truncated (stop reason length)"
		results[i] = Msg{Role: RoleToolResult, ToolCallID: c.ID, ToolName: c.Name, Text: out, IsError: true}
		if !emit(Event{Type: EventToolEnd, ToolCallID: c.ID, ToolName: c.Name, Result: out, IsError: true}) {
			return nil, false
		}
	}
	return results, true
}

func toolAddedNames(cfg Config, call ToolCall) []string {
	if cfg.ToolAddedNames == nil {
		return nil
	}
	return cfg.ToolAddedNames(call)
}

func drainQueue(fn func() []ai.Message) []ai.Message {
	if fn == nil {
		return nil
	}
	return fn()
}

func msgFromAI(m ai.Message) Msg {
	switch {
	case m.Assistant != nil || m.Role == RoleAssistant:
		text := m.Content
		if m.Assistant != nil {
			if t := m.Assistant.Text(); t != "" {
				text = t
			}
		}
		return Msg{Role: RoleAssistant, Text: text, Assistant: m.Assistant}
	case m.Role == RoleToolResult || m.Role == ai.RoleToolResult || m.ToolCallID != "":
		return Msg{
			Role: RoleToolResult, Text: m.Content, ToolCallID: m.ToolCallID, ToolName: m.ToolName,
			IsError: m.IsError, AddedToolNames: append([]string(nil), m.AddedToolNames...),
			Usage: m.Usage, NestedCalls: m.NestedCalls, Structured: append(json.RawMessage(nil), m.StructuredContent...),
			DurationMs: m.DurationMs,
		}
	default:
		return Msg{Role: RoleUser, Text: m.Content, Images: m.Images}
	}
}
func toToolCalls(m *ai.AssistantMessage) []ToolCall {
	var calls []ToolCall
	for _, c := range m.ToolCalls() {
		calls = append(calls, ToolCall{ID: c.ToolID, Name: c.ToolName, Args: c.Arguments, ArgumentsError: c.ArgumentsError()})
	}
	return calls
}

func toAIMessages(transcript []Msg) []ai.Message {
	return MessagesFromTranscript(transcript)
}

// MessagesFromTranscript converts the agent transcript into provider-facing
// ai.Messages, preserving assistant tool-call blocks and toolResult pairing.
func MessagesFromTranscript(transcript []Msg) []ai.Message {
	out := make([]ai.Message, 0, len(transcript))
	for _, m := range transcript {
		switch m.Role {
		case RoleAssistant:
			text := ""
			if m.Assistant != nil {
				text = m.Assistant.Text()
			}
			out = append(out, ai.Message{
				Role:      ai.RoleAssistant,
				Content:   text,
				Assistant: m.Assistant,
			})
		case RoleToolResult:
			out = append(out, ai.Message{
				Role:              ai.RoleToolResult,
				Content:           m.Text,
				ToolCallID:        m.ToolCallID,
				ToolName:          m.ToolName,
				IsError:           m.IsError,
				AddedToolNames:    append([]string(nil), m.AddedToolNames...),
				Usage:             m.Usage,
				NestedCalls:       m.NestedCalls,
				StructuredContent: append(json.RawMessage(nil), m.Structured...),
				DurationMs:        m.DurationMs,
			})
		default:
			out = append(out, ai.Message{Role: ai.RoleUser, Content: m.Text, Images: m.Images})
		}
	}
	return out
}

func transcriptFromAI(msgs []ai.Message) []Msg {
	out := make([]Msg, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, msgFromAI(m))
	}
	return out
}
