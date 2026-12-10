package tui

import (
	"os"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/runtime"
)

func TestStartupPromptSendsFirstAndQueuesRest(t *testing.T) {
	m := New(testCfg())
	m.startup = []StartupPrompt{{Text: "one"}, {Text: "two"}, {Text: "three"}}
	m = send(m, startupPromptMsg{})
	if !m.running {
		t.Fatal("first prompt did not start")
	}
	if len(m.history) != 1 || m.history[0].Content != "one" {
		t.Fatalf("history=%v", m.history)
	}
	if len(m.queued) != 2 || m.queued[0].text != "two" || m.queued[1].text != "three" {
		t.Fatalf("queued=%+v", m.queued)
	}
	if len(m.startup) != 0 {
		t.Fatalf("startup still pending: %+v", m.startup)
	}
}

func TestStartupPromptImageOnlyStartsTurn(t *testing.T) {
	m := New(testCfg())
	img := ai.ImageContent{Type: "image", Data: "!!", MimeType: "image/png"}
	m.startup = []StartupPrompt{{Images: []ai.ImageContent{img}}}
	m = send(m, startupPromptMsg{})
	if !m.running || len(m.history) != 1 || len(m.history[0].Images) != 1 {
		t.Fatalf("running=%v history=%+v", m.running, m.history)
	}
}

func TestStartupCmdRespectsHold(t *testing.T) {
	m := New(testCfg())
	m.startup = []StartupPrompt{{Text: "hi"}}
	cmd := m.startupCmd()
	if cmd == nil {
		t.Fatal("startup command missing")
	}
	if _, ok := cmd().(startupPromptMsg); !ok {
		t.Fatal("startup command did not send")
	}
	m.holdStartup = true
	if m.startupCmd() != nil {
		t.Fatal("held startup should wait for the resume picker")
	}
}

func TestResumeCancelDropsStartupPrompt(t *testing.T) {
	m, _ := resumeFixture(t)
	m = submit(m, "/resume")
	m.startup = []StartupPrompt{{Text: "from-cli"}}
	m.holdStartup = true
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.sessionPickerActive() {
		t.Fatal("esc should close the picker")
	}
	if len(m.startup) != 0 || m.running || len(m.queued) != 0 {
		t.Fatalf("startup=%v running=%v queued=%v", m.startup, m.running, m.queued)
	}
}

func TestEmptyResumePickDropsStartupPrompt(t *testing.T) {
	m := New(testCfg())
	m.sessions.active = true
	m.startup = []StartupPrompt{{Text: "from-cli"}}
	m.holdStartup = true
	next, _ := m.applyPickedSession()
	m = next.(Model)
	if len(m.startup) != 0 || m.holdStartup || m.running {
		t.Fatalf("startup=%v hold=%v running=%v", m.startup, m.holdStartup, m.running)
	}
}

func TestMissingCwdCancelDropsStartupPrompt(t *testing.T) {
	m := New(testCfg())
	m.overlay = overlayMissingCwd
	m.startup = []StartupPrompt{{Text: "from-cli"}}
	m = send(m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != overlayNone || len(m.startup) != 0 {
		t.Fatalf("overlay=%v startup=%v", m.overlay, m.startup)
	}
}

func TestFinishAdoptSendsStartupPrompt(t *testing.T) {
	m, _ := resumeFixture(t)
	other := newFlushedSession(t, m.engine.Opts.Cwd, m.engine.Opts.AgentDir, "pick-me")
	m.startup = []StartupPrompt{{Text: "from-cli"}, {Text: "next"}}
	m.holdStartup = true
	next, _ := m.finishAdopt(other, "")
	m = next.(Model)
	if !m.running {
		t.Fatal("adopt did not send the startup prompt")
	}
	if len(m.queued) != 1 || m.queued[0].text != "next" {
		t.Fatalf("queued=%+v", m.queued)
	}
	if got := m.history[len(m.history)-1].Content; got != "from-cli" {
		t.Fatalf("last history=%q", got)
	}
	if len(m.startup) != 0 || m.holdStartup {
		t.Fatalf("startup=%v hold=%v", m.startup, m.holdStartup)
	}
}

func TestFinishAdoptErrorDropsStartupPrompt(t *testing.T) {
	agent := t.TempDir()
	alive := t.TempDir()
	gone := t.TempDir()
	current := newFlushedSession(t, alive, agent, "stay")
	opened := newFlushedSession(t, gone, agent, "missing-home")
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: agent, Cwd: alive, Session: current}}
	m.startup = []StartupPrompt{{Text: "from-cli"}}
	next, _ := m.finishAdopt(opened, "")
	m = next.(Model)
	if len(m.startup) != 0 || m.running {
		t.Fatalf("startup=%v running=%v", m.startup, m.running)
	}
	if m.engine.Opts.Session == nil || m.engine.Opts.Session.ID() != current.ID() {
		t.Fatal("failed adopt changed the session")
	}
}
