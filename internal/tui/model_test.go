package tui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/keys"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/skills"
	"github.com/Lowpower/pigo/internal/trust"
)

func testCfg() config.Config {
	z := 0
	return config.Config{Provider: "anthropic", Model: "claude-sonnet-4", Theme: "default", TUIMode: "regular", OutputPad: &z}
}

// submit types text into the editor and presses Enter.
func submit(m Model, text string) Model {
	m.editor.SetValue(text)
	return send(m, tea.KeyMsg{Type: tea.KeyEnter})
}

func send(m tea.Model, msg tea.Msg) Model {
	next, _ := m.Update(msg)
	return next.(Model)
}

func TestFooterPercentUsesContextTokens(t *testing.T) {
	m := New(testCfg())
	m.engine = &runtime.Engine{
		System: strings.Repeat("s", 4000),
		Opts:   runtime.Options{ContextWindow: 1000},
	}
	m.usage.Input = 50000
	m.usage.CacheRead = 50000
	m.history = []ai.Message{{
		Role: ai.RoleAssistant,
		Assistant: &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopStop,
			Usage:      ai.Usage{TotalTokens: 100},
			Content:    []*ai.Content{{Type: ai.KindText, Text: "hi"}},
		},
	}}
	got := m.footerText()
	if !strings.Contains(got, "10.0%/1.0k (auto)") {
		t.Fatalf("footer = %q", got)
	}
	if !strings.Contains(got, "↑50k") {
		t.Fatalf("billed input missing: %q", got)
	}
}

func TestCtrlC(t *testing.T) {
	m := New(testCfg())
	m.editor.SetValue("hello")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	got := next.(Model)
	if got.quitting || cmd != nil {
		t.Fatal("first Ctrl+C must not quit")
	}
	if got.editor.Value() != "" {
		t.Fatalf("editor = %q, want empty", got.editor.Value())
	}

	m = New(testCfg())
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlC})
	next, cmd = m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !next.(Model).quitting {
		t.Fatal("second Ctrl+C within 500ms should quit")
	}
	if cmd == nil {
		t.Fatal("expected a quit command")
	}
}

func TestSlashQuitExits(t *testing.T) {
	m := New(testCfg())
	m.editor.SetValue("/quit")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !next.(Model).quitting {
		t.Error("expected quitting after /quit")
	}
}

func TestStreamingThenGlamourFinalize(t *testing.T) {
	m := New(testCfg())

	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageStart, Assistant: &ai.AssistantMessage{}}})
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageUpdate, AIEvent: &ai.Event{Type: ai.EventTextDelta, Delta: "Hello "}}})
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageUpdate, AIEvent: &ai.Event{Type: ai.EventTextDelta, Delta: "world"}}})

	if !m.streamingActive || m.streaming != "Hello world" {
		t.Fatalf("streaming = %q (active=%v), want %q", m.streaming, m.streamingActive, "Hello world")
	}
	if !strings.Contains(m.View(), "Hello world") {
		t.Error("streaming text not shown in view")
	}

	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageEnd, Assistant: &ai.AssistantMessage{
		Content: []*ai.Content{{Type: ai.KindText, Text: "Hello world"}},
	}}})

	if m.streamingActive || m.streaming != "" {
		t.Error("streaming should be cleared after message_end")
	}
	if len(m.transcript) == 0 || m.transcript[len(m.transcript)-1].role != "assistant" {
		t.Fatalf("expected an assistant transcript entry, got %+v", m.transcript)
	}
	if !strings.Contains(stripANSI(m.View()), "Hello world") {
		t.Error("finalized assistant text not shown in view")
	}
	// history carries the assistant turn for the next request
	if len(m.history) == 0 || m.history[len(m.history)-1].Role != ai.RoleAssistant {
		t.Error("assistant message not appended to history")
	}
}

func TestToolEventsRender(t *testing.T) {
	m := New(testCfg())
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolStart, ToolName: "read", Args: map[string]any{"path": "README.md"}}})
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: "# pigo\nmore", IsError: false}})

	view := m.View()
	if !strings.Contains(view, "read") || !strings.Contains(view, "# pigo") {
		t.Errorf("tool events not rendered; view=\n%s", view)
	}
}

func TestToolUpdateRendersPartialOutput(t *testing.T) {
	m := New(testCfg())
	m = send(m, agentEventMsg{agent.Event{
		Type:       agent.EventToolStart,
		ToolCallID: "tc1",
		ToolName:   "bash",
		Args:       map[string]any{"command": "echo hi"},
	}})
	m = send(m, agentEventMsg{agent.Event{
		Type:       agent.EventToolUpdate,
		ToolCallID: "tc1",
		ToolName:   "bash",
		Result:     "hi-partial",
	}})
	view := m.View()
	if !strings.Contains(view, "bash") || !strings.Contains(view, "hi-partial") {
		t.Fatalf("partial tool output not shown; view=\n%s", view)
	}
}

func TestInterruptSkipsRetry(t *testing.T) {
	delay := 1
	cfg := testCfg()
	cfg.Retry.BaseDelayMs = &delay
	m := New(cfg)
	m.engine = &runtime.Engine{Opts: runtime.Options{Config: cfg}}
	next, cmd := m.startTurn("hi", nil)
	m = next.(Model)
	if cmd == nil || m.cancel == nil || m.runCtx == nil {
		t.Fatal("turn did not start")
	}
	m.cancel()
	if m.runCtx.Err() == nil {
		t.Fatal("cancel did not cancel the turn context")
	}
	end := agent.Event{
		Type: agent.EventAgentEnd,
		Messages: []agent.Msg{{
			Role: agent.RoleAssistant,
			Assistant: &ai.AssistantMessage{
				Role:         ai.RoleAssistant,
				StopReason:   ai.StopError,
				ErrorMessage: "overloaded_error",
			},
		}},
	}
	next, cmd = m.Update(agentEventMsg{ev: end})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("expected AfterAgentEnd cmd")
	}
	msg := cmd()
	next, cmd = m.Update(msg)
	m = next.(Model)
	if m.running {
		t.Fatal("cancelled run continued")
	}
	if cmd != nil {
		t.Fatal("expected idle after cancel")
	}
}

func TestAgentEndStopsRunning(t *testing.T) {
	m := New(testCfg())
	m.running = true
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventAgentEnd}})
	if m.running {
		t.Error("running should be false after agent_end")
	}
}

func TestAgentEndWithEngineRunsAfterAgentEndAsync(t *testing.T) {
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{Config: m.cfg}}
	m.running = true
	next, cmd := m.Update(agentEventMsg{agent.Event{Type: agent.EventAgentEnd}})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("expected AfterAgentEnd cmd")
	}
	if !m.running {
		t.Fatal("should stay running while AfterAgentEnd runs")
	}
	m = send(m, cmd())
	if m.running {
		t.Fatal("running should clear after AfterAgentEnd")
	}
}

func TestSlashCompactRunsAsync(t *testing.T) {
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{Config: m.cfg}}
	m.editor.SetValue("/compact")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_ = next
	if cmd == nil {
		t.Fatal("compact should not block Update")
	}
}

func TestCycleThinkingKey(t *testing.T) {
	m := New(testCfg())
	m.cfg.Thinking = "off"
	m = send(m, tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.cfg.Thinking != "minimal" {
		t.Fatalf("thinking = %s", m.cfg.Thinking)
	}
}

func TestAltEnterQueuesFollowUpWhileRunning(t *testing.T) {
	m := New(testCfg())
	m.running = true
	m.editor.SetValue("later")
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	if len(m.queued) != 1 || m.queued[0].text != "later" {
		t.Fatalf("queued = %v (engine-less follow-up should use m.queued)", m.queued)
	}
}

func TestCtrlDQuitsWhenEmpty(t *testing.T) {
	m := New(testCfg())
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	if !next.(Model).quitting {
		t.Fatal("expected quit")
	}
	if cmd == nil {
		t.Fatal("expected quit cmd")
	}
}

func TestCtrlLOpensModelPicker(t *testing.T) {
	m := New(testCfg())
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlL})
	if !m.modelPickerActive() {
		t.Fatal("ctrl+l should open the model picker")
	}
	view := m.View()
	if !strings.Contains(view, "Select model") {
		t.Fatalf("picker view =\n%s", view)
	}
}

func TestSlashModelOpensPicker(t *testing.T) {
	m := New(testCfg())
	m = submit(m, "/model")
	if !m.modelPickerActive() {
		t.Fatal("/model with no args should open the picker")
	}
}

func TestSlashModelExactMatchDoesNotOpenPicker(t *testing.T) {
	m := New(testCfg())
	m = submit(m, "/model anthropic/claude-haiku-4-5")
	if m.modelPickerActive() {
		t.Fatal("exact spec should apply without a picker")
	}
	if m.cfg.ResolvedModel() != "claude-haiku-4-5" {
		t.Fatalf("model = %s", m.cfg.ResolvedModel())
	}
	if m.cfg.DefaultModel == "claude-haiku-4-5" {
		t.Fatal("session-only /model should not rewrite the saved default")
	}
}

func TestModelPickerEnterSelectsSessionOnly(t *testing.T) {
	m := New(config.Config{
		Provider: "anthropic", Model: "claude-sonnet-4",
		DefaultProvider: "anthropic", DefaultModel: "claude-sonnet-4",
		Theme: "default",
	})
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlL})
	found := false
	for i, it := range m.models.filtered {
		if it.ID == "anthropic/claude-haiku-4-5" {
			m.models.selected = i
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing anthropic/claude-haiku-4-5")
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.modelPickerActive() {
		t.Fatal("enter should close the picker")
	}
	if m.cfg.ResolvedModel() != "claude-haiku-4-5" {
		t.Fatalf("session model = %s", m.cfg.ResolvedModel())
	}
	if m.cfg.DefaultModel != "claude-sonnet-4" {
		t.Fatalf("default = %s, want unchanged", m.cfg.DefaultModel)
	}
}

func TestModelPickerTabTogglesScope(t *testing.T) {
	m := New(testCfg())
	m.engine = &runtime.Engine{Scoped: []models.Spec{
		{Model: models.Model{Provider: "anthropic", ID: "claude-sonnet-4"}},
		{Model: models.Model{Provider: "openai", ID: "gpt-4o"}},
	}}
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlL})
	if m.models.scope != scopeScoped {
		t.Fatalf("scope = %s, want scoped when --models is set", m.models.scope)
	}
	if len(m.models.filtered) != 2 {
		t.Fatalf("scoped rows = %d", len(m.models.filtered))
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyTab})
	if m.models.scope != scopeAll {
		t.Fatalf("tab should switch to all, got %s", m.models.scope)
	}
}

func TestModelPickerCtrlSPersistsDefault(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{
		Provider: "anthropic", Model: "claude-sonnet-4",
		DefaultProvider: "anthropic", DefaultModel: "claude-sonnet-4",
		Theme: "default",
	}
	m := New(cfg)
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: dir, Config: cfg}}
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlL})
	found := false
	for i, it := range m.models.filtered {
		if it.ID == "anthropic/claude-haiku-4-5" {
			m.models.selected = i
			found = true
			break
		}
	}
	if !found {
		t.Fatal("missing anthropic/claude-haiku-4-5")
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlS})
	if m.modelPickerActive() {
		t.Fatal("ctrl+s should close the picker")
	}
	if m.cfg.DefaultModel != "claude-haiku-4-5" {
		t.Fatalf("default = %s", m.cfg.DefaultModel)
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.DefaultModel != "claude-haiku-4-5" {
		t.Fatalf("saved default = %s", loaded.DefaultModel)
	}
}

func TestModelPickerEscapeCancels(t *testing.T) {
	m := New(testCfg())
	orig := m.cfg.ResolvedModel()
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlL})
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.modelPickerActive() {
		t.Fatal("esc should close the picker")
	}
	if m.cfg.ResolvedModel() != orig {
		t.Fatalf("cancel changed model to %s", m.cfg.ResolvedModel())
	}
}

func TestHotkeysReflectsOverride(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	if err := os.WriteFile(dir+"/keybindings.json", []byte(`{"app.model.select":"ctrl+k"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(testCfg())
	m.keys = keys.NewManager(dir)
	m = submit(m, "/hotkeys")
	if len(m.transcript) == 0 || !strings.Contains(m.transcript[len(m.transcript)-1].rendered, "ctrl+k") {
		t.Fatalf("hotkeys = %+v", m.transcript)
	}
}

func treeModel(t *testing.T) Model {
	t.Helper()
	sess := session.New(t.TempDir(), t.TempDir())
	_, _ = sess.AppendMessage("user", map[string]any{"role": "user", "content": "hello tree"})
	_, _ = sess.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "ok"})
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{Session: sess, AgentDir: t.TempDir(), Cwd: t.TempDir()}}
	return m
}

func TestSlashTreeOpensOverlay(t *testing.T) {
	m := treeModel(t)
	m = submit(m, "/tree")
	if m.overlay != overlayTree {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if !strings.Contains(m.View(), "Session Tree") {
		t.Fatalf("view =\n%s", m.View())
	}
	if !strings.Contains(m.View(), "hello tree") {
		t.Fatalf("missing node:\n%s", m.View())
	}
}

func TestTreeCtrlDDoesNotQuit(t *testing.T) {
	m := treeModel(t)
	m = submit(m, "/tree")
	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	got := next.(Model)
	if got.quitting {
		t.Fatal("ctrl+d in tree must not quit")
	}
	if got.overlay != overlayTree {
		t.Fatalf("overlay = %d", got.overlay)
	}
}

func TestTreeEnterNavigatesUserIntoEditor(t *testing.T) {
	m := treeModel(t)
	m.cfg.BranchSummary.SkipPrompt = boolPtr(true)
	m = submit(m, "/tree")
	// cursor on leaf (assistant). Move up to user.
	m = send(m, tea.KeyMsg{Type: tea.KeyUp})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != overlayNone {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if !strings.Contains(m.editor.Value(), "hello tree") {
		t.Fatalf("editor = %q", m.editor.Value())
	}
}

func TestDoubleEscapeOpensTree(t *testing.T) {
	m := treeModel(t)
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != overlayTree {
		t.Fatalf("overlay = %d", m.overlay)
	}
}

func TestTreeConfirmAbortsThenNavigates(t *testing.T) {
	m := treeModel(t)
	m.cfg.BranchSummary.SkipPrompt = boolPtr(true)
	m.running = true
	cancelled := false
	m.cancel = func() { cancelled = true }
	ch := make(chan agent.Event)
	close(ch)
	m.agentEvents = ch
	m.queued = []queuedPrompt{{text: "later"}}
	m = submit(m, "/tree")
	m = send(m, tea.KeyMsg{Type: tea.KeyUp})
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if !cancelled {
		t.Fatal("expected abort")
	}
	if m.pendingNav == nil {
		t.Fatal("expected pending nav")
	}
	if m.overlay != overlayNone {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if !strings.Contains(m.editor.Value(), "later") {
		t.Fatalf("queued not restored: %q", m.editor.Value())
	}
	leafBefore := m.engine.Opts.Session.LeafID()
	m = send(m, agentClosedMsg{})
	if m.pendingNav != nil {
		t.Fatal("pending nav should be cleared")
	}
	if m.engine.Opts.Session.LeafID() == leafBefore {
		t.Fatal("leaf should move after abort completes")
	}
	if strings.TrimSpace(m.editor.Value()) == "" {
		t.Fatal("restored queue should not be overwritten")
	}
}

func TestTreeSummarizeStartsAsync(t *testing.T) {
	m := treeModel(t)
	m.width = 80
	entries := m.engine.Opts.Session.Entries()
	if len(entries) < 2 {
		t.Fatal("need a non-leaf target")
	}
	next, cmd := m.applyTreeNav(entries[0].ID, true, "", false)
	m = next.(Model)
	if cmd == nil {
		t.Fatal("summarize navigation should not block Update")
	}
	if m.overlay != overlayNone {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if m.border.kind != statusBranch {
		t.Fatalf("border kind = %d", m.border.kind)
	}
	if !strings.Contains(m.framedEditor(), "Summarizing branch") {
		t.Fatalf("missing branch spinner:\n%s", m.framedEditor())
	}
}

func TestCtrlXCopiesTreeSelection(t *testing.T) {
	pinHeadlessClipboard(t)
	m := treeModel(t)
	m = submit(m, "/tree")
	m = send(m, tea.KeyMsg{Type: tea.KeyUp})
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.clipOSC == "" || !strings.Contains(m.clipOSC, "\x1b]52;c;") {
		t.Fatalf("clipOSC = %q", m.clipOSC)
	}
	if m.tree.status != "Copied selected message to clipboard" {
		t.Fatalf("status = %q", m.tree.status)
	}
	if !strings.Contains(m.View(), "\x1b]52;c;") {
		t.Fatal("view should emit OSC 52")
	}
}

func TestDoubleEscapeForkOpensPicker(t *testing.T) {
	m := treeModel(t)
	m.cfg.DoubleEscapeAction = "fork"
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != overlayFork {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if !strings.Contains(m.View(), "Fork from message") {
		t.Fatalf("view =\n%s", m.View())
	}
}

func TestSlashForkOpensPickerAndConfirms(t *testing.T) {
	m := treeModel(t)
	m = submit(m, "/fork")
	if m.overlay != overlayFork {
		t.Fatalf("overlay = %d", m.overlay)
	}
	oldID := m.engine.Opts.Session.ID()
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != overlayNone {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if m.engine.Opts.Session.ID() == oldID {
		t.Fatal("expected new forked session")
	}
	if !strings.Contains(m.editor.Value(), "hello tree") {
		t.Fatalf("editor = %q", m.editor.Value())
	}
}

func TestSlashThemeLoadsFromAgentDir(t *testing.T) {
	agent := t.TempDir()
	if err := os.Mkdir(filepath.Join(agent, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(agent, "themes", "disk.json")
	body := `{"name":"disk","colors":{"accent":"#abcdef","error":"#ff0000","userMessageText":"#111111"}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	m := New(testCfg())
	m.engine = &runtime.Engine{
		Opts:       runtime.Options{AgentDir: agent, Cwd: t.TempDir()},
		ThemeFiles: []string{path},
	}
	m = submit(m, "/theme disk")
	if m.theme.Name != "disk" {
		t.Fatalf("theme=%s", m.theme.Name)
	}
	if m.theme.Accent != "#abcdef" {
		t.Fatalf("accent=%s", m.theme.Accent)
	}
}

func TestThemeOptsUsesResolvedThemeFiles(t *testing.T) {
	m := New(testCfg())
	m.engine = &runtime.Engine{
		Opts:       runtime.Options{ThemePaths: []string{"/cli.json"}},
		ThemeFiles: []string{"/enabled.json"},
	}
	opt := m.themeOpts("dark")
	if !opt.NoDiscovery {
		t.Fatal("theme catalog should not rescan agentDir")
	}
	if len(opt.Extra) != 2 || opt.Extra[0] != "/cli.json" || opt.Extra[1] != "/enabled.json" {
		t.Fatalf("Extra=%v", opt.Extra)
	}
	m.engine.Opts.NoThemes = true
	opt = m.themeOpts("dark")
	if len(opt.Extra) != 1 || opt.Extra[0] != "/cli.json" {
		t.Fatalf("--no-themes Extra=%v", opt.Extra)
	}
}

func TestSlashImageGenerates(t *testing.T) {
	var gotAuth, gotPrompt string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("authorization")
		body, _ := io.ReadAll(r.Body)
		gotPrompt = string(body)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"images":[{"image_url":"data:image/png;base64,AAA"}]}}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("OPENROUTER_API_KEY", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), []byte(`{"openrouter":{"type":"api_key","key":"stored-key"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	models.SetUserOverlay("openrouter", []models.Model{{Type: "image", ID: models.DefaultImageModelID, BaseURL: srv.URL + "/v1"}})
	t.Cleanup(func() { models.SetUserOverlay("openrouter", nil) })

	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: dir}}
	m = submit(m, "/image")
	if len(m.transcript) == 0 || !strings.Contains(m.transcript[len(m.transcript)-1].rendered, "usage: /image") {
		t.Fatalf("usage = %+v", m.transcript)
	}

	m.editor.SetValue("/image a cube")
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if cmd == nil {
		t.Fatal("expected generate cmd")
	}
	m = send(m, cmd())
	if len(m.history) != 2 || m.history[1].Images[0].Data != "AAA" {
		t.Fatalf("history=%+v", m.history)
	}
	if gotAuth != "Bearer stored-key" || !strings.Contains(gotPrompt, "a cube") {
		t.Fatalf("auth=%q body=%q", gotAuth, gotPrompt)
	}
}

func TestSlashChangelogAndShare(t *testing.T) {
	m := New(testCfg())
	m = submit(m, "/changelog")
	if len(m.transcript) == 0 || !strings.Contains(m.transcript[len(m.transcript)-1].rendered, "0.0.1") {
		t.Fatalf("changelog = %+v", m.transcript)
	}

	m = submit(m, "/share")
	if len(m.transcript) == 0 || !strings.Contains(m.transcript[len(m.transcript)-1].rendered, "no session") {
		t.Fatalf("share without session = %+v", m.transcript)
	}
}

func TestStartupChangelogFirstInstallSilent(t *testing.T) {
	t.Setenv("PIGO_OFFLINE", "1")
	dir := t.TempDir()
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: dir}}
	m.applyStartupChangelog()
	if len(m.transcript) != 0 {
		t.Fatalf("first install should be silent, got %+v", m.transcript)
	}
	loaded, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.LastChangelogVersion == "" {
		t.Fatal("expected lastChangelogVersion recorded")
	}
}

func TestSlashTrustWritesStore(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: agent, Cwd: cwd}}
	m.engine.NoteSavedTrust(runtime.ProjectTrustInfo{Trusted: true, Source: "session"})
	m = submit(m, "/trust")
	if m.overlay != overlayTrust {
		t.Fatalf("overlay = %d", m.overlay)
	}
	if !strings.Contains(m.View(), "this session only") {
		t.Fatalf("status missing session source:\n%s", m.View())
	}
	if !strings.Contains(m.View(), "Trust parent folder") {
		t.Fatalf("parent choice missing:\n%s", m.View())
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	st := trust.Open(agent)
	v, ok := st.Get(cwd)
	if !ok || !v {
		t.Fatalf("trust store = %v %v", v, ok)
	}
	if len(m.transcript) == 0 || !strings.Contains(m.transcript[len(m.transcript)-1].rendered, "restart") {
		t.Fatalf("hint = %+v", m.transcript)
	}
	m = submit(m, "/trust never")
	if m.overlay == overlayTrust {
		t.Fatal("extra arguments should not open the selector")
	}
}

func boolPtr(v bool) *bool { return &v }

func TestSessionSlashShowsStats(t *testing.T) {
	sess := session.New(t.TempDir(), t.TempDir())
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "yo"}); err != nil {
		t.Fatal(err)
	}
	sess.SetName("demo")
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{Session: sess, ContextWindow: 200}}
	m = submit(m, "/session")
	if len(m.transcript) == 0 {
		t.Fatal("no transcript")
	}
	got := m.transcript[len(m.transcript)-1].rendered
	for _, want := range []string{"Session Info", "Name: demo", "User: 1", "Assistant: 1"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}

func TestSkillCommandsDisabled(t *testing.T) {
	cfg := testCfg()
	off := false
	cfg.EnableSkillCommands = &off
	m := New(cfg)
	m.engine = &runtime.Engine{
		Opts:   runtime.Options{Config: cfg},
		Skills: []skills.Skill{{Name: "demo", Body: "skill body"}},
	}
	m = submit(m, "/demo")
	if m.running {
		t.Fatal("disabled skill commands should not start a turn")
	}
	if len(m.transcript) == 0 || !strings.Contains(m.transcript[len(m.transcript)-1].rendered, "not implemented") {
		t.Fatalf("transcript=%+v", m.transcript)
	}
}

func TestCopyDequeueAndThinkingPicker(t *testing.T) {
	pinHeadlessClipboard(t)
	m := New(testCfg())
	m.history = []ai.Message{{Role: ai.RoleAssistant, Content: "copy-me"}}
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.clipOSC == "" || !strings.Contains(m.clipOSC, "\x1b]52;c;") {
		t.Fatalf("clipOSC=%q", m.clipOSC)
	}
	last := m.transcript[len(m.transcript)-1].rendered
	if strings.Contains(last, "\x1b]52") || !strings.Contains(last, "copied last assistant message") {
		t.Fatalf("transcript = %q", last)
	}

	m.queued = []queuedPrompt{{text: "queued-text"}}
	m = send(m, tea.KeyMsg{Type: tea.KeyUp, Alt: true})
	if !strings.Contains(m.editor.Value(), "queued-text") {
		t.Fatalf("editor=%q", m.editor.Value())
	}

	m = submit(m, "/thinking")
	if !m.thinkingPickerActive() {
		t.Fatal("expected thinking picker")
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.thinkingPickerActive() {
		t.Fatal("picker should close on enter")
	}
	if m.cfg.Thinking == "" {
		t.Fatal("thinking should be set")
	}
}

func TestThinkingDropNoticeDedup(t *testing.T) {
	on := true
	cfg := testCfg()
	cfg.ShowCacheMissNotices = &on
	m := New(cfg)
	sess := session.New(t.TempDir(), t.TempDir())
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("assistant", droppedAssistant(2)); err != nil {
		t.Fatal(err)
	}
	m.engine = &runtime.Engine{Opts: runtime.Options{Session: sess}}

	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageEnd, Assistant: droppedAssistant(2)}})
	if notices := thinkingDropLines(m); len(notices) != 0 {
		t.Fatalf("same batch notified: %#v", notices)
	}
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageEnd, Assistant: droppedAssistant(3)}})
	notices := thinkingDropLines(m)
	if len(notices) != 1 || !strings.Contains(notices[0], "Anthropic dropped 3 thinking blocks") {
		t.Fatalf("growth notices = %#v", notices)
	}
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventMessageEnd, Assistant: droppedAssistant(3)}})
	if notices = thinkingDropLines(m); len(notices) != 1 {
		t.Fatalf("repeat notices = %#v", notices)
	}
}

func droppedAssistant(n int) *ai.AssistantMessage {
	transformations := make([]ai.InputTransformation, n)
	for i := range transformations {
		transformations[i] = ai.InputTransformation{Type: "thinking_dropped", Path: "messages.0.content.0", Reason: "prefix_binding_mismatch"}
	}
	return &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Content:    []*ai.Content{{Type: ai.KindText, Text: "ok"}},
		Diagnostics: []ai.AssistantDiagnostic{{
			Type:    "anthropic_input_transformations",
			Details: &ai.DiagnosticDetails{Transformations: transformations},
		}},
	}
}

func thinkingDropLines(m Model) []string {
	var out []string
	for _, e := range m.transcript {
		if strings.Contains(e.rendered, "Anthropic dropped") {
			out = append(out, e.rendered)
		}
	}
	return out
}

func TestAltScreenWheelScroll(t *testing.T) {
	m := New(testCfg())
	m.altScreen = true
	m.height = 10
	m.wheelNow = func() int64 { return 0 }
	m = send(m, tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if m.scrollOff != 1 {
		t.Fatalf("wheel up off=%d", m.scrollOff)
	}
	m = send(m, tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress, Alt: true})
	if m.scrollOff != 1+5 {
		t.Fatalf("alt wheel off=%d", m.scrollOff)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlEnd})
	if m.scrollOff != 0 {
		t.Fatalf("ctrl+end should jump to latest, off=%d", m.scrollOff)
	}
}

func TestHomeEndMoveEditorCtrlHomeEndScrollTranscript(t *testing.T) {
	m := New(testCfg())
	m.altScreen = true
	m.height = 10
	m.editor.SetValue("hello world")
	m.scrollOff = 3

	m = send(m, tea.KeyMsg{Type: tea.KeyHome})
	if _, col := m.editor.cursorLC(); col != 0 || m.scrollOff != 3 {
		t.Fatalf("home: col=%d scrollOff=%d", col, m.scrollOff)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnd})
	if _, col := m.editor.cursorLC(); col != len("hello world") || m.scrollOff != 3 {
		t.Fatalf("end: col=%d scrollOff=%d", col, m.scrollOff)
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyHome})
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlEnd})
	if _, col := m.editor.cursorLC(); col != 0 || m.scrollOff != 0 {
		t.Fatalf("ctrl+end: col=%d scrollOff=%d", col, m.scrollOff)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlHome})
	if _, col := m.editor.cursorLC(); col != 0 || m.scrollOff <= 3 {
		t.Fatalf("ctrl+home: col=%d scrollOff=%d", col, m.scrollOff)
	}
}

func TestCtrlHomeEndDoNothingOutsideFullscreen(t *testing.T) {
	m := New(testCfg())
	m.editor.SetValue("hello world")
	m = send(m, tea.KeyMsg{Type: tea.KeyHome})
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlEnd})
	if _, col := m.editor.cursorLC(); col != 0 {
		t.Fatalf("ctrl+end moved cursor, col=%d", col)
	}
	m = send(m, tea.KeyMsg{Type: tea.KeyEnd})
	m = send(m, tea.KeyMsg{Type: tea.KeyCtrlHome})
	if _, col := m.editor.cursorLC(); col != len("hello world") {
		t.Fatalf("ctrl+home moved cursor, col=%d", col)
	}
}

func TestAltScreenWheelUsesConfiguredLines(t *testing.T) {
	cfg := testCfg()
	cfg.FullscreenWheelScrollLines = 3
	m := New(cfg)
	m.altScreen = true
	m.height = 10
	m = send(m, tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if m.scrollOff != 3 {
		t.Fatalf("wheel up off=%d", m.scrollOff)
	}
	m = send(m, tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress, Alt: true})
	if m.scrollOff != 0 {
		t.Fatalf("alt wheel down off=%d", m.scrollOff)
	}
}

func TestAltScreenWheelScrollsUnderOverlay(t *testing.T) {
	m := New(testCfg())
	m.altScreen = true
	m.height = 10
	m = submit(m, "/settings")
	if !m.overlayVisible() {
		t.Fatal("settings should cover the editor")
	}
	m = send(m, tea.MouseMsg{Button: tea.MouseButtonWheelUp, Action: tea.MouseActionPress})
	if m.scrollOff != 1 {
		t.Fatalf("overlay wheel off=%d", m.scrollOff)
	}
}
