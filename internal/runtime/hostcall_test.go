package runtime

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestGetContextUsageUsesLastUsage(t *testing.T) {
	dir := t.TempDir()
	sess := session.New(dir, dir)
	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{Input: 800, Output: 50, TotalTokens: 850},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "old"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{Input: 9000, Output: 100, TotalTokens: 9100},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "later"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("toolResult", map[string]any{
		"role": "toolResult", "content": strings.Repeat("x", 40),
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		System: strings.Repeat("s", 4000),
		Opts:   Options{Session: sess, ContextWindow: 10000},
	}
	usage := e.HandleHostCall(nil, "getContextUsage", nil)
	// Last assistant usage is 9100; the earlier 850 is not added again. The
	// tool result is 40 chars (ceil(40/4) = 10 tokens). The system prompt is
	// already inside that usage.
	if usage["tokens"] != 9110 {
		t.Fatalf("usage=%v", usage)
	}

	empty := (&Engine{System: "abcdefgh", Opts: Options{ContextWindow: 1000}}).HandleHostCall(nil, "getContextUsage", nil)
	if empty["tokens"] != 2 {
		t.Fatalf("no usage=%v", empty)
	}
}

func TestHostCallExecAndUsage(t *testing.T) {
	e := &Engine{Opts: Options{Cwd: t.TempDir(), ContextWindow: 1000}}
	got := e.HandleHostCall(nil, "exec", map[string]any{"command": "echo", "args": []any{"hello-host"}})
	out, _ := got["stdout"].(string)
	if !strings.Contains(out, "hello-host") {
		t.Fatalf("exec stdout=%v", got)
	}
	if code, _ := got["code"].(int); code != 0 {
		t.Fatalf("exec code=%v", got["code"])
	}
	usage := e.HandleHostCall(nil, "getContextUsage", nil)
	if usage["contextWindow"] != 1000 {
		t.Fatalf("usage=%v", usage)
	}
	idle := e.HandleHostCall(nil, "isIdle", nil)
	if idle["idle"] != true {
		t.Fatalf("idle=%v", idle)
	}
}

func TestSendMessageSteerNotWhileIdleWithoutKick(t *testing.T) {
	dir := t.TempDir()
	sess := session.NewAt(dir, dir, dir)
	e := &Engine{Opts: Options{Session: sess, Cwd: dir}}
	e.setBusy(true)
	got := e.HandleHostCall(nil, "sendMessage", map[string]any{
		"customType": "note", "content": "steer-me", "triggerTurn": false, "deliverAs": "steer",
	})
	if got["ok"] != true {
		t.Fatalf("sendMessage=%v", got)
	}
	steer := e.drainSteer()
	if len(steer) != 1 || steer[0].Content != "steer-me" {
		t.Fatalf("steer=%v", steer)
	}
	e.setBusy(false)
	e.HandleHostCall(nil, "sendMessage", map[string]any{
		"customType": "note", "content": "idle-only", "triggerTurn": false, "deliverAs": "steer",
	})
	if extra := e.drainSteer(); len(extra) != 0 {
		t.Fatalf("idle triggerTurn:false must not steer: %v", extra)
	}
}

func TestAppendEntryAndLabel(t *testing.T) {
	dir := t.TempDir()
	sess := session.NewAt(dir, dir, dir)
	e := &Engine{Opts: Options{Session: sess}}
	got := e.HandleHostCall(nil, "appendEntry", map[string]any{"customType": "card", "data": map[string]any{"n": 1}})
	id, _ := got["id"].(string)
	if id == "" {
		t.Fatalf("appendEntry=%v", got)
	}
	lab := e.HandleHostCall(nil, "setLabel", map[string]any{"entryId": id, "label": "mark"})
	if lab["id"] == nil {
		t.Fatalf("setLabel=%v", lab)
	}
}

func TestAppendEntryEmitsEntryAppended(t *testing.T) {
	dir := t.TempDir()
	sess := session.NewAt(dir, dir, dir)
	e := &Engine{Opts: Options{Session: sess}}
	var got []map[string]any
	e.SetOnSessionEvent(func(v any) {
		if m, ok := v.(map[string]any); ok {
			got = append(got, m)
		}
	})
	res := e.HandleHostCall(nil, "appendEntry", map[string]any{"customType": "card", "data": map[string]any{"n": 1}})
	id, _ := res["id"].(string)
	if id == "" {
		t.Fatalf("appendEntry=%v", res)
	}
	if len(got) != 1 || got[0]["type"] != "entry_appended" {
		t.Fatalf("events=%v", got)
	}
	entry, _ := got[0]["entry"].(*session.Entry)
	if entry == nil || entry.ID != id {
		t.Fatalf("entry=%#v", got[0]["entry"])
	}
}

func TestSessionEventsBufferUntilListener(t *testing.T) {
	e := &Engine{}
	e.emitSession(map[string]any{"type": "entry_appended", "id": "early"})
	var got []any
	e.SetOnSessionEvent(func(v any) { got = append(got, v) })
	if len(got) != 1 {
		t.Fatalf("flushed=%v", got)
	}
	row, _ := got[0].(map[string]any)
	if row["id"] != "early" {
		t.Fatalf("event=%v", row)
	}
}

func TestSetActiveToolsViaHostCall(t *testing.T) {
	e := &Engine{Tools: tools.NewRegistry(
		fnTool{name: "read", desc: "r", schema: objectSchema()},
		fnTool{name: "bash", desc: "b", schema: objectSchema()},
	)}
	got := e.HandleHostCall(nil, "setActiveTools", map[string]any{"names": []any{"read"}})
	active, _ := got["active"].([]string)
	if strings.Join(active, ",") != "read" {
		t.Fatalf("active=%v", got)
	}
}

func TestHostCallHelperProcess(_ *testing.T) {
	if os.Getenv("PIGO_HOSTCALL_EXT") != "1" {
		return
	}
	_ = ext.Serve(ext.Handler{
		Name: "hostcall-ext",
		Tools: []ext.ToolDef{{
			Name: "ping-host", Description: "call host", Schema: map[string]any{"type": "object"},
			Fn: func(_ context.Context, _ map[string]any) (string, bool) {
				usage, err := ext.HostCall("getContextUsage", nil)
				if err != nil {
					return err.Error(), true
				}
				_ = ext.Notify("from-ext", "info")
				return fmt.Sprint(usage["contextWindow"]), false
			},
		}},
	})
	os.Exit(0)
}

func TestHostCallFromExtension(t *testing.T) {
	h, err := ext.Spawn(context.Background(), "hostcall-ext",
		[]string{os.Args[0], "-test.run=^TestHostCallHelperProcess$"},
		ext.Options{Env: []string{"PIGO_HOSTCALL_EXT=1"}})
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	defer func() { _ = h.Close() }()
	e := &Engine{Hosts: []*ext.Host{h}, Opts: Options{ContextWindow: 12345}}
	e.bindExtensionHooks()
	var notified string
	h.SetNotify(func(_, text string) { notified = text })
	out, isErr := h.CallTool(context.Background(), "ping-host", map[string]any{})
	if isErr || out != "12345" {
		t.Fatalf("ping-host=%q err=%v", out, isErr)
	}
	if notified != "from-ext" {
		t.Fatalf("notify=%q", notified)
	}
}

func TestHostCallEventsOnSubscribesBus(t *testing.T) {
	e := &Engine{}
	h := &ext.Host{}
	e.HandleHostCall(h, "events.on", map[string]any{"event": "ping"})
	if !h.WantsBus("ping") {
		t.Fatal("expected bus subscription")
	}
}

func TestWantShutdown(t *testing.T) {
	e := &Engine{}
	e.HandleHostCall(nil, "shutdown", nil)
	if !e.WantShutdown() {
		t.Fatal("expected shutdown request")
	}
}

func TestRunPromptIncludesNextTurn(t *testing.T) {
	e := &Engine{}
	e.HandleHostCall(nil, "sendMessage", map[string]any{
		"content": "queued-next", "deliverAs": "nextTurn",
	})
	var seen []ai.Message
	e.Stream = func(ctx context.Context, req ai.Context, opt ai.Options) (*ai.EventStream, error) {
		seen = append([]ai.Message(nil), req.Messages...)
		return textReply("ok")(ctx, req, opt)
	}
	st := e.RunPrompt(context.Background(), nil, "user-now", nil)
	st.Collect()
	if len(seen) < 2 || seen[0].Content != "queued-next" || seen[1].Content != "user-now" {
		t.Fatalf("messages=%v", seen)
	}
	if extra := e.TakeNextTurn(); len(extra) != 0 {
		t.Fatalf("queue should drain: %v", extra)
	}
}

func TestModelProviderSnapshot(t *testing.T) {
	e := &Engine{Provider: "anthropic", Opts: Options{AgentDir: t.TempDir()}}
	got := e.HandleHostCall(nil, "model.getProviderDisplayName", map[string]any{"provider": "anthropic"})
	if fmt.Sprint(got["name"]) == "" {
		t.Fatalf("display name=%v", got)
	}
	st := e.HandleHostCall(nil, "model.getProviderAuthStatus", map[string]any{"provider": "anthropic"})
	if st["ok"] != false {
		t.Fatalf("unauthenticated anthropic should be ok=false: %v", st)
	}
	mode := e.HandleHostCall(nil, "mode", nil)
	if mode["mode"] != "print" {
		t.Fatalf("mode=%v", mode)
	}
}

func TestHostCallHidesAPIKeys(t *testing.T) {
	dir := t.TempDir()
	if err := auth.SetAPIKey(dir, "anthropic", "sk-secret-host"); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Provider: "anthropic", Opts: Options{AgentDir: dir}}
	for _, name := range []string{"model.getApiKeyForProvider", "model.getApiKeyAndHeaders", "model.getProviderAuth"} {
		got := e.HandleHostCall(nil, name, map[string]any{"provider": "anthropic"})
		if fmt.Sprint(got["error"]) == "" {
			t.Fatalf("%s should error: %v", name, got)
		}
		raw := fmt.Sprint(got)
		if strings.Contains(raw, "sk-secret-host") {
			t.Fatalf("%s leaked key: %v", name, got)
		}
	}
}
