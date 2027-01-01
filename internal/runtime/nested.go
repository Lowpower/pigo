package runtime

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/tools"
)

// Limits match pi v1.3.0 nested-call records.
const (
	maxNestedCalls         = 256
	maxNestedArgBytes      = 8 * 1024
	maxNestedArgBytesTotal = 32 * 1024
	maxNestedErrorChars    = 500
)

type nestedScope struct {
	rec  *nestedRecorder
	next int
	ctx  context.Context
}

type nestedSnapshot struct {
	calls *ai.NestedToolCalls
	usage *ai.Usage
}

type nestedRecorder struct {
	mu       sync.Mutex
	calls    []ai.NestedToolCall
	started  map[string]time.Time
	complete bool
	argBytes int
	usage    *ai.Usage
}

func newNestedRecorder() *nestedRecorder {
	return &nestedRecorder{complete: true, started: map[string]time.Time{}}
}

func (r *nestedRecorder) tryStart(id, name string, args map[string]any) bool {
	raw, err := json.Marshal(args)
	if err != nil || args == nil {
		raw = []byte("{}")
	}
	n := len(raw)
	rec := ai.NestedToolCall{ID: id, Name: name, Status: "unfinished"}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.calls) >= maxNestedCalls {
		r.complete = false
		return false
	}
	if n > maxNestedArgBytes || r.argBytes+n > maxNestedArgBytesTotal {
		rec.ArgumentsBytes = n
		r.complete = false
	} else {
		var parsed map[string]any
		if json.Unmarshal(raw, &parsed) == nil {
			rec.Arguments = parsed
		}
		r.argBytes += n
	}
	r.calls = append(r.calls, rec)
	r.started[id] = time.Now()
	return true
}

func (r *nestedRecorder) finish(id string, isErr bool, errText string) (int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range r.calls {
		if r.calls[i].ID != id || r.calls[i].Status != "unfinished" {
			continue
		}
		if isErr {
			r.calls[i].Status = "error"
			if errText != "" {
				r.calls[i].Error = trimRunes(errText, maxNestedErrorChars)
			}
		} else {
			r.calls[i].Status = "ok"
		}
		if started, ok := r.started[id]; ok {
			ms := int(time.Since(started) / time.Millisecond)
			r.calls[i].DurationMs = ms
			delete(r.started, id)
			return ms, true
		}
		return 0, false
	}
	return 0, false
}

func (r *nestedRecorder) addUsage(u ai.Usage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.usage == nil {
		r.usage = &u
		return
	}
	sum := ai.AddUsage(*r.usage, u)
	r.usage = &sum
}

func (r *nestedRecorder) snapshot() nestedSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	var usage *ai.Usage
	if r.usage != nil {
		u := *r.usage
		usage = &u
	}
	if len(r.calls) == 0 && r.complete {
		return nestedSnapshot{usage: usage}
	}
	calls := append([]ai.NestedToolCall(nil), r.calls...)
	complete := r.complete
	for _, call := range calls {
		if call.Status == "unfinished" {
			complete = false
			break
		}
	}
	return nestedSnapshot{
		calls: &ai.NestedToolCalls{Calls: calls, Complete: complete},
		usage: usage,
	}
}

func trimRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	i := 0
	for count := 0; i < len(s) && count < n; count++ {
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
	}
	return s[:i]
}

func (e *Engine) openNested(ctx context.Context, id string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.nested == nil {
		e.nested = map[string]*nestedScope{}
	}
	e.nested[id] = &nestedScope{rec: newNestedRecorder(), ctx: ctx}
}

func (e *Engine) finishNested(id string) nestedSnapshot {
	e.mu.Lock()
	scope := e.nested[id]
	delete(e.nested, id)
	e.mu.Unlock()
	if scope == nil || scope.rec == nil {
		return nestedSnapshot{}
	}
	return scope.rec.snapshot()
}

func (e *Engine) bindToolEmit(ctx context.Context) {
	fn := agent.ToolEmitter(ctx)
	if fn == nil {
		return
	}
	e.mu.Lock()
	e.toolEmit = fn
	e.mu.Unlock()
}

func (e *Engine) emitToolEvent(ev agent.Event) {
	e.mu.Lock()
	fn := e.toolEmit
	e.mu.Unlock()
	if fn != nil {
		fn(ev)
	}
}

// nestedOutcome is one nested call after tool_call and tool_result hooks.
type nestedOutcome struct {
	content    string
	isError    bool
	toolCallID string
	structured json.RawMessage
	usage      *ai.Usage
	// rewritten is true when tool_result replaced the tool's text.
	rewritten bool
}

func (o nestedOutcome) asMap() map[string]any {
	res := map[string]any{"content": o.content, "isError": o.isError}
	if o.toolCallID != "" {
		res["toolCallId"] = o.toolCallID
	}
	if len(o.structured) > 0 {
		var v any
		if json.Unmarshal(o.structured, &v) == nil {
			res["structuredContent"] = v
		}
	}
	if o.usage != nil {
		res["usage"] = o.usage
	}
	return res
}

func (e *Engine) hasNested(id string) bool {
	if e == nil || id == "" {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	scope := e.nested[id]
	return scope != nil && scope.rec != nil
}

func (e *Engine) executeNested(ctx context.Context, parent, name string, args map[string]any) map[string]any {
	return e.runNested(ctx, parent, name, args).asMap()
}

func (e *Engine) runNested(ctx context.Context, parent, name string, args map[string]any) nestedOutcome {
	if args == nil {
		args = map[string]any{}
	}
	e.mu.Lock()
	scope := e.nested[parent]
	if scope == nil || scope.rec == nil {
		e.mu.Unlock()
		return nestedOutcome{content: "executeTool requires an active parent tool call", isError: true}
	}
	e.mu.Unlock()
	if reason, skip := uncallableTool(e, name); skip {
		return nestedOutcome{content: reason, isError: true}
	}
	e.mu.Lock()
	scope = e.nested[parent]
	if scope == nil || scope.rec == nil {
		e.mu.Unlock()
		return nestedOutcome{content: "executeTool requires an active parent tool call", isError: true}
	}
	scope.next++
	id := parent + "/" + strconv.Itoa(scope.next)
	rec := scope.rec
	runCtx := scope.ctx
	if e.nested == nil {
		e.nested = map[string]*nestedScope{}
	}
	e.nested[id] = &nestedScope{rec: rec, ctx: runCtx}
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		delete(e.nested, id)
		e.mu.Unlock()
	}()
	if runCtx == nil {
		runCtx = ctx
	}
	if runCtx == nil {
		runCtx = context.Background()
	}
	args, reason, blocked := e.applyToolCallHook(runCtx, id, name, parent, args)
	if blocked {
		if !rec.tryStart(id, name, args) {
			return nestedOutcome{content: "nested tool call limit exceeded", isError: true, toolCallID: id}
		}
		rec.finish(id, true, reason)
		return nestedOutcome{content: reason, isError: true, toolCallID: id}
	}
	if !rec.tryStart(id, name, args) {
		return nestedOutcome{content: "nested tool call limit exceeded", isError: true, toolCallID: id}
	}
	e.emitToolEvent(agent.Event{
		Type: agent.EventToolStart, ToolCallID: id, ToolName: name, Args: args, ParentToolCallID: parent,
	})
	e.DispatchEvent(runCtx, "tool_execution_start", map[string]any{
		"toolCallId": id, "toolName": name, "input": args, "parentToolCallId": parent,
	})
	out, isErr, structured, usage, details := e.runNestedTool(runCtx, id, name, args)
	if usage != nil {
		rec.addUsage(*usage)
	}
	errText := ""
	if isErr {
		errText = out
	}
	ms, timed := rec.finish(id, isErr, errText)
	endEv := agent.Event{
		Type: agent.EventToolEnd, ToolCallID: id, ToolName: name, Result: out, IsError: isErr, ParentToolCallID: parent,
		Details: details,
	}
	var duration *int
	if timed {
		duration = &ms
		endEv.DurationMs = duration
	}
	e.emitToolEvent(endEv)
	end := map[string]any{
		"toolCallId": id, "toolName": name, "content": out, "isError": isErr, "parentToolCallId": parent,
	}
	putDuration(end, duration)
	putDetails(end, details)
	e.DispatchEvent(runCtx, "tool_execution_end", end)
	out, isErr, rewritten := e.applyToolResultHook(runCtx, id, name, parent, args, out, isErr, details)
	return nestedOutcome{
		content: out, isError: isErr, toolCallID: id, structured: structured, usage: usage, rewritten: rewritten,
	}
}

// runLoose runs a script tool call that has no nested-call scope.
// It still applies tool hooks and waits for MCP, and it records nothing.
func (e *Engine) runLoose(ctx context.Context, name string, args map[string]any) nestedOutcome {
	if args == nil {
		args = map[string]any{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if reason, skip := uncallableTool(e, name); skip {
		return nestedOutcome{content: reason, isError: true}
	}
	id := ext.ToolCallID(ctx)
	args, reason, blocked := e.applyToolCallHook(ctx, id, name, "", args)
	if blocked {
		return nestedOutcome{content: reason, isError: true}
	}
	out, isErr, structured, usage, details := e.runNestedTool(ctx, id, name, args)
	out, isErr, rewritten := e.applyToolResultHook(ctx, id, name, "", args, out, isErr, details)
	return nestedOutcome{content: out, isError: isErr, structured: structured, usage: usage, rewritten: rewritten}
}

func scriptToolText(name string, out nestedOutcome) (string, bool) {
	if !out.rewritten && len(out.structured) > 0 && (name == "bash" || name == "powershell" || mcp.IsResourceTool(name)) {
		return string(out.structured), out.isError
	}
	return out.content, out.isError
}

func uncallableTool(e *Engine, name string) (string, bool) {
	if info, ok := e.toolInfo(name); ok && !ext.Callable(info.Exposure) {
		return "tool is not callable", true
	}
	return "", false
}

func (e *Engine) runNestedTool(ctx context.Context, id, name string, args map[string]any) (string, bool, json.RawMessage, *ai.Usage, json.RawMessage) {
	resolved, waitErr := e.awaitPendingCall(ctx, name)
	if waitErr != "" {
		return waitErr, true, nil, nil, nil
	}
	if resolved != "" {
		name = resolved
	}
	if reason, skip := uncallableTool(e, name); skip {
		return reason, true, nil, nil, nil
	}
	e.waitMCPForCall(ctx, name, args)
	if e.Tools == nil || !e.Tools.Has(name) {
		return "unknown tool: " + name, true, nil, nil, nil
	}
	box := &ext.ToolResult{}
	sink := &tools.StructuredSink{}
	details := &tools.DetailSink{}
	callCtx := tools.WithDetailSink(tools.WithStructuredSink(ext.WithOutcome(ext.WithToolCallID(ctx, id), box), sink), details)
	out, isErr := e.Tools.Execute(callCtx, name, args)
	if len(box.Structured) == 0 && len(sink.Raw) > 0 {
		box.Structured = sink.Raw
	}
	return out, isErr, box.Structured, box.Usage, details.Raw
}
