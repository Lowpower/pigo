package tui

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/bugreport"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/slash"
)

func TestBugHintOnceAndSkipsRetryable(t *testing.T) {
	m := New(config.Config{})
	bad := &ai.AssistantMessage{StopReason: ai.StopError, ErrorMessage: "invalid json from provider"}
	m.applyAgentEvent(agent.Event{Type: agent.EventMessageEnd, Assistant: bad})
	m.applyAgentEvent(agent.Event{Type: agent.EventMessageEnd, Assistant: bad})
	m.applyAgentEvent(agent.Event{Type: agent.EventMessageEnd, Assistant: &ai.AssistantMessage{StopReason: ai.StopError, ErrorMessage: "429 rate limit"}})
	n := 0
	for _, e := range m.transcript {
		if strings.Contains(e.rendered, "/bug writes a report") {
			n++
		}
		if strings.Contains(e.rendered, "429") {
			t.Fatal("retryable error was surfaced as a bug hint")
		}
	}
	if n != 1 {
		t.Fatalf("hints %d", n)
	}
}

func TestSlashBugWritesZipAfterConsent(t *testing.T) {
	dir := t.TempDir()
	sess := session.New(dir, dir)
	_, _ = sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	_, _ = sess.AppendMessage("assistant", map[string]any{
		"role": "assistant", "content": "yo", "stopReason": "error", "errorMessage": "boom",
	})
	if _, ok := bugreport.RecordCrash(dir, bugreport.CrashInput{Kind: bugreport.KindFatal, Err: "boom-crash", Cwd: dir}); !ok {
		t.Fatal("record")
	}
	m := New(config.Config{})
	m.engine = &runtime.Engine{Opts: runtime.Options{Cwd: dir, AgentDir: dir, Session: sess}}

	got := openBug(m, "editor froze --transcript after save")
	if got.overlay != overlayBug || strings.Contains(transcriptText(got), "usage: /bug") {
		t.Fatalf("overlay=%v\n%s", got.overlay, got.View())
	}
	view := got.View()
	if !strings.Contains(view, "What went wrong? (optional)") || !strings.Contains(view, "is not uploaded") {
		t.Fatalf("disclaimer missing:\n%s", view)
	}
	if !strings.Contains(view, "editor froze --transcript after save") {
		t.Fatalf("prefill missing:\n%s", view)
	}
	if archives := bugArchives(t, dir); len(archives) != 0 {
		t.Fatalf("zip written before confirm: %v", archives)
	}

	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(got.View(), "Include the session transcript?") || !strings.Contains(got.View(), "Yes, include the transcript") {
		t.Fatalf("transcript step:\n%s", got.View())
	}
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	if strings.Contains(got.View(), "Attach a summary") {
		t.Fatalf("summary step should be skipped:\n%s", got.View())
	}
	if !strings.Contains(got.View(), "Export as Zip") || !strings.Contains(got.View(), "current directory") {
		t.Fatalf("confirm step:\n%s", got.View())
	}
	if !strings.Contains(got.View(), "editor froze --transcript after save") || !strings.Contains(got.View(), "Transcript: included") {
		t.Fatalf("confirm summary:\n%s", got.View())
	}

	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	if got.overlay != overlayNone {
		t.Fatalf("overlay still open:\n%s", got.View())
	}
	text := transcriptText(got)
	if strings.Contains(text, "writing bug report summary") {
		t.Fatalf("summary was generated:\n%s", text)
	}
	if !strings.Contains(text, "pigo-bug-report-") || !strings.Contains(text, "https://github.com/Lowpower/pigo/issues/new?") {
		t.Fatalf("%s", text)
	}
	if !strings.Contains(text, "\x1b]8;;https://github.com/Lowpower/pigo/issues/new?") {
		t.Fatal("issue URL was not an OSC 8 hyperlink")
	}
	for _, line := range strings.Split(stripANSI(text), "\n") {
		if strings.Contains(line, "issues/new") && strings.Contains(line, dir) {
			t.Fatalf("issue URL includes the local directory: %s", line)
		}
	}
	got.width = 40
	shown := stripANSI(got.View())
	i := strings.Index(shown, "https://github.com/Lowpower/pigo/issues/new?")
	if i < 0 {
		t.Fatalf("view missing issue URL:\n%s", shown)
	}
	line, _, _ := strings.Cut(shown[i:], "\n")
	if !strings.Contains(line, "title=") || !strings.Contains(line, "body=") {
		t.Fatalf("view split the issue URL: %q", line)
	}
	data := bugEntry(t, sess)
	if data == nil {
		t.Fatal("missing pigo.bug-report entry")
	}
	if data["delivery"] != "zip" || data["hint"] != "editor froze --transcript after save" || data["sessionIncluded"] != true || data["summaryIncluded"] != false {
		t.Fatalf("entry = %#v", data)
	}
	path, _ := data["path"].(string)
	if path == "" || !strings.HasPrefix(path, dir) {
		t.Fatalf("path = %q", path)
	}
	names := zipEntryNames(t, path)
	if !containsName(names, "session.jsonl") || containsName(names, "summary.md") {
		t.Fatalf("zip entries = %v", names)
	}
	if _, err := os.Stat(bugreport.CrashPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("crash log remains: %v", err)
	}
}

func TestSlashBugCancel(t *testing.T) {
	steps := [][]tea.KeyMsg{
		{tea.KeyMsg{Type: tea.KeyEsc}},
		{tea.KeyMsg{Type: tea.KeyEnter}, tea.KeyMsg{Type: tea.KeyEsc}},
		{tea.KeyMsg{Type: tea.KeyEnter}, tea.KeyMsg{Type: tea.KeyDown}, tea.KeyMsg{Type: tea.KeyEnter}, tea.KeyMsg{Type: tea.KeyEsc}},
		{
			tea.KeyMsg{Type: tea.KeyEnter},
			tea.KeyMsg{Type: tea.KeyDown},
			tea.KeyMsg{Type: tea.KeyEnter},
			tea.KeyMsg{Type: tea.KeyDown},
			tea.KeyMsg{Type: tea.KeyEnter},
			tea.KeyMsg{Type: tea.KeyEsc},
		},
		{
			tea.KeyMsg{Type: tea.KeyEnter},
			tea.KeyMsg{Type: tea.KeyEnter},
			tea.KeyMsg{Type: tea.KeyDown},
			tea.KeyMsg{Type: tea.KeyEnter},
		},
	}
	for i, keys := range steps {
		dir := t.TempDir()
		sess := session.New(dir, dir)
		m := New(config.Config{})
		m.engine = &runtime.Engine{Opts: runtime.Options{Cwd: dir, AgentDir: dir, Session: sess}}
		got := openBug(m, "editor froze")
		for _, key := range keys {
			got = send(got, key)
		}
		if got.overlay != overlayNone {
			t.Fatalf("step %d overlay still open:\n%s", i, got.View())
		}
		if !strings.Contains(transcriptText(got), "Bug report cancelled") {
			t.Fatalf("step %d transcript:\n%s", i, transcriptText(got))
		}
		if archives := bugArchives(t, dir); len(archives) != 0 {
			t.Fatalf("step %d wrote %v", i, archives)
		}
		if bugEntry(t, sess) != nil {
			t.Fatalf("step %d wrote a session entry", i)
		}
	}
}

func TestSlashBugSummaryThenSkip(t *testing.T) {
	dir := t.TempDir()
	sess := session.New(dir, dir)
	_, _ = sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{Cwd: dir, AgentDir: dir, Session: sess, Config: testCfg()}}
	got := openBug(m, "")
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	got = send(got, tea.KeyMsg{Type: tea.KeyDown})
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	view := got.View()
	if !strings.Contains(view, "Attach a summary written by claude-sonnet-4") || !strings.Contains(view, "anthropic") || !strings.Contains(view, "credentials") {
		t.Fatalf("summary step:\n%s", view)
	}
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(got.View(), "written by claude-sonnet-4") {
		t.Fatalf("confirm step:\n%s", got.View())
	}
	next, cmd := got.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got = next.(Model)
	if cmd == nil || got.overlay != overlayNone || !strings.Contains(transcriptText(got), "writing bug report summary") {
		t.Fatalf("cmd=%v overlay=%v\n%s", cmd != nil, got.overlay, transcriptText(got))
	}
	if archives := bugArchives(t, dir); len(archives) != 0 || bugEntry(t, sess) != nil {
		t.Fatal("zip written before the summary finished")
	}

	dir = t.TempDir()
	sess = session.New(dir, dir)
	_, _ = sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	m = New(config.Config{})
	m.engine = &runtime.Engine{Opts: runtime.Options{Cwd: dir, AgentDir: dir, Session: sess}}
	got = openBug(m, "plain")
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	got = send(got, tea.KeyMsg{Type: tea.KeyDown})
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	got = send(got, tea.KeyMsg{Type: tea.KeyDown})
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	if strings.Contains(got.View(), "writing bug report summary") || strings.Contains(got.View(), "written by") {
		t.Fatalf("summary was requested:\n%s", got.View())
	}
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	data := bugEntry(t, sess)
	if data == nil || data["sessionIncluded"] != false || data["summaryIncluded"] != false || data["delivery"] != "zip" {
		t.Fatalf("entry = %#v\n%s", data, transcriptText(got))
	}
	path, _ := data["path"].(string)
	names := zipEntryNames(t, path)
	if containsName(names, "session.jsonl") || containsName(names, "summary.md") {
		t.Fatalf("zip entries = %v", names)
	}
}

func TestSlashBugNoSession(t *testing.T) {
	dir := t.TempDir()
	m := New(config.Config{})
	m.engine = &runtime.Engine{Opts: runtime.Options{Cwd: dir, AgentDir: dir}}
	got := openBug(m, "x")
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	got = send(got, tea.KeyMsg{Type: tea.KeyEnter})
	if got.overlay != overlayNone || !strings.Contains(transcriptText(got), "no session to include in the bug report") {
		t.Fatalf("overlay=%v\n%s", got.overlay, transcriptText(got))
	}
	if archives := bugArchives(t, dir); len(archives) != 0 {
		t.Fatalf("wrote %v", archives)
	}
}

func openBug(m Model, rest string) Model {
	next, _ := m.handleSlash(slash.Command{Name: "bug", Rest: rest})
	return next.(Model)
}

func bugArchives(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "pigo-bug-report-*.zip"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func bugEntry(t *testing.T, sess *session.Manager) map[string]any {
	t.Helper()
	for _, e := range sess.GetBranch("") {
		if e.CustomType != bugreport.CustomType {
			continue
		}
		var data map[string]any
		if err := json.Unmarshal(e.Data, &data); err != nil {
			t.Fatal(err)
		}
		return data
	}
	return nil
}

func zipEntryNames(t *testing.T, path string) []string {
	t.Helper()
	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	names := make([]string, 0, len(r.File))
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	return names
}

func containsName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

func TestStartupCrashNotedOnce(t *testing.T) {
	dir := t.TempDir()
	if _, ok := bugreport.RecordCrash(dir, bugreport.CrashInput{Kind: bugreport.KindFatal, Err: "boom-crash", Cwd: dir}); !ok {
		t.Fatal("record")
	}
	m := New(config.Config{})
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: dir, Cwd: dir}}
	m.noteCrash()
	m.noteCrash()
	n := 0
	for _, e := range m.transcript {
		if strings.Contains(e.rendered, "boom-crash") && strings.Contains(e.rendered, "/bug") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("notices %d\n%s", n, transcriptText(m))
	}
}
