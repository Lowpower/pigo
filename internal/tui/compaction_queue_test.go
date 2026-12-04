package tui

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/runtime"
)

func TestTUIExtPingCommand(_ *testing.T) {
	if os.Getenv("PIGO_TUI_EXT_MODE") != "ping-cmd" {
		return
	}
	err := ext.Serve(ext.Handler{
		Name: "ping-ext",
		Commands: []ext.CommandDef{{
			Name:        "ping",
			Description: "ping",
			Fn:          func(string) {},
		}},
	})
	if err != nil {
		os.Exit(1)
	}
}

func startHeldCompaction(t *testing.T, eng *runtime.Engine) func() {
	t.Helper()
	if eng == nil {
		eng = &runtime.Engine{}
	}
	if eng.Opts.Config.KeepRecentTokens == 0 {
		eng.Opts.Config.KeepRecentTokens = 1
	}
	if eng.Opts.Config.Model == "" {
		eng.Opts.Config.Model = "test"
	}
	off := false
	eng.Opts.Config.Retry.Enabled = &off
	entered := make(chan struct{})
	hold := make(chan struct{})
	var once sync.Once
	eng.Stream = func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		once.Do(func() { close(entered) })
		<-hold
		msg := &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopStop,
			Content:    []*ai.Content{{Type: ai.KindText, Text: "## Goal\nKept."}},
		}
		return ai.EmitMessage(ctx, msg), nil
	}
	done := make(chan struct{})
	go func() {
		_, _, _ = eng.CompactNow(context.Background(), []ai.Message{
			{Role: ai.RoleUser, Content: "old-turn-one"},
			{Role: ai.RoleAssistant, Content: "old-turn-two"},
			{Role: ai.RoleUser, Content: "keep"},
		}, "")
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("compaction did not start")
	}
	return func() {
		t.Helper()
		select {
		case <-hold:
		default:
			close(hold)
		}
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("compaction did not finish")
		}
	}
}

func transcriptRaw(m Model) string {
	var b strings.Builder
	for _, ent := range m.transcript {
		b.WriteString(ent.raw)
		b.WriteByte('\n')
	}
	return b.String()
}

func TestEnterAndAltEnterQueueDuringCompaction(t *testing.T) {
	eng := &runtime.Engine{}
	release := startHeldCompaction(t, eng)
	defer release()

	m := New(testCfg())
	m.engine = eng
	m = submit(m, "fix the tests")
	m.editor.SetValue("also the docs")
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter, Alt: true})

	raw := transcriptRaw(m)
	if strings.Contains(raw, "Cannot submit a prompt while compaction is in progress.") {
		t.Fatalf("prompt rejected:\n%s", raw)
	}
	if strings.Count(raw, "Queued message for after compaction") != 2 {
		t.Fatalf("queue notice:\n%s", raw)
	}
	pending := eng.CompactionPending()
	if len(pending) != 2 || pending[0].Text != "fix the tests" || pending[0].Follow || pending[1].Text != "also the docs" || !pending[1].Follow {
		t.Fatalf("pending=%+v", pending)
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor=%q", m.editor.Value())
	}
	if len(m.editor.prompts) == 0 || m.editor.prompts[0] != "also the docs" {
		t.Fatalf("history=%v", m.editor.prompts)
	}
	view := m.View()
	if !strings.Contains(view, "steering: fix the tests") || !strings.Contains(view, "follow-up: also the docs") {
		t.Fatalf("pending list missing:\n%s", view)
	}

	m = send(m, tea.KeyMsg{Type: tea.KeyUp, Alt: true})
	if m.editor.Value() != "fix the tests\n\nalso the docs" {
		t.Fatalf("restored=%q", m.editor.Value())
	}
	if len(eng.CompactionPending()) != 0 {
		t.Fatal("Alt+Up left the compaction queue in place")
	}
}

func TestCompactionExtensionCommandIsNotQueued(t *testing.T) {
	t.Setenv("PIGO_TUI_EXT_MODE", "ping-cmd")
	off := false
	eng, err := runtime.New(context.Background(), runtime.Options{
		Cwd:           t.TempDir(),
		AgentDir:      t.TempDir(),
		Offline:       true,
		NoSkills:      true,
		NoExtensions:  true,
		CLIExtensions: []string{os.Args[0] + " -test.run=^TestTUIExtPingCommand$"},
		Config: config.Config{
			Provider:         "anthropic",
			Model:            "claude-sonnet-4",
			KeepRecentTokens: 1,
			Retry:            config.RetrySettings{Enabled: &off},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })
	release := startHeldCompaction(t, eng)
	defer release()

	m := New(testCfg())
	m.engine = eng
	m = submit(m, "/ping now")
	if strings.Contains(transcriptRaw(m), "Queued message") {
		t.Fatal("extension command was queued")
	}
	if len(eng.CompactionPending()) != 0 {
		t.Fatalf("pending=%+v", eng.CompactionPending())
	}
	if m.editor.Value() != "" {
		t.Fatalf("editor=%q", m.editor.Value())
	}
}

func TestCompactionQueueFlushesInSubmitOrder(t *testing.T) {
	eng := &runtime.Engine{}
	release := startHeldCompaction(t, eng)
	m := New(testCfg())
	m.engine = eng
	m = submit(m, "fix the tests")
	m.editor.SetValue("also the docs")
	m = send(m, tea.KeyMsg{Type: tea.KeyEnter, Alt: true})
	m = submit(m, "/help")
	release()

	next, cmd := m.Update(compactDoneMsg{
		history: []ai.Message{{Role: ai.RoleUser, Content: "kept"}},
		summary: "kept",
	})
	m = next.(Model)
	if cmd == nil || !m.running {
		t.Fatal("first queued prompt should start a turn")
	}
	if len(m.history) == 0 || m.history[len(m.history)-1].Content != "fix the tests" {
		t.Fatalf("history=%+v", m.history)
	}
	steer, follow := eng.TakeQueues()
	if len(steer) != 1 || steer[0] != "/help" || len(follow) != 1 || follow[0] != "also the docs" {
		t.Fatalf("steer=%v follow=%v", steer, follow)
	}
}

func TestCompactionCancelStillSendsQueue(t *testing.T) {
	eng := &runtime.Engine{}
	release := startHeldCompaction(t, eng)
	m := New(testCfg())
	m.engine = eng
	m = submit(m, "!echo queued")
	if m.bashRunning {
		t.Fatal("bang ran during compaction")
	}
	release()
	if len(eng.CompactionPending()) != 1 {
		t.Fatal("queue dropped when compaction finished")
	}
	next, _ := m.Update(compactDoneMsg{err: context.Canceled})
	m = next.(Model)
	if !m.bashRunning || m.bashCommand != "echo queued" {
		t.Fatalf("bashRunning=%v command=%q", m.bashRunning, m.bashCommand)
	}
	if m.bashCancel != nil {
		m.bashCancel()
	}
}

func TestSettleSendsCompactionQueueLeftAfterAgentEnd(t *testing.T) {
	eng := &runtime.Engine{}
	eng.BeginUserRun()
	release := startHeldCompaction(t, eng)
	m := New(testCfg())
	m.engine = eng
	m.running = true
	m = submit(m, "after the turn")
	release()
	if len(eng.CompactionPending()) != 1 {
		t.Fatal("post-agent compaction dropped the queue")
	}
	next, cmd := m.handleAfterAgentEnd(afterAgentEndMsg{})
	m = next.(Model)
	if cmd == nil || !m.running {
		t.Fatal("settling should send the queued prompt")
	}
	if len(m.history) == 0 || m.history[len(m.history)-1].Content != "after the turn" {
		t.Fatalf("history=%+v", m.history)
	}
}

func TestCompactionSendFailureRestoresQueue(t *testing.T) {
	eng := &runtime.Engine{}
	release := startHeldCompaction(t, eng)
	m := New(testCfg())
	m.engine = eng
	m = submit(m, "first")
	m = submit(m, "second")
	release()
	m.border.kind = statusBranch
	m = send(m, compactDoneMsg{})
	raw := transcriptRaw(m)
	if !strings.Contains(raw, "branch summary") {
		t.Fatalf("missing send error:\n%s", raw)
	}
	pending := eng.CompactionPending()
	if len(pending) != 2 || pending[0].Text != "first" || pending[1].Text != "second" {
		t.Fatalf("pending=%+v", pending)
	}
}
