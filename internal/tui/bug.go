package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/bugreport"
	"github.com/Lowpower/pigo/internal/runtime"
)

type bugSummaryMsg struct {
	args    bugreport.Args
	summary string
	err     error
}

type bugStep int

const (
	bugStepHint bugStep = iota
	bugStepTranscript
	bugStepSummary
	bugStepConfirm
)

type bugFlow struct {
	step           bugStep
	hint           string
	includeSession bool
	includeSummary bool
	pick           listPicker
}

const (
	bugDisclaimer = "This report is written as a zip in the current directory and is not uploaded. It includes your pigo version, operating system, the current model and provider configuration (without API keys), loaded extensions, settings, and provider error diagnostics from this session."
	bugTranscript = "The transcript contains your messages, model output, tool calls and their results, including file contents and command output read during this session."
	bugChoiceHint = "enter confirm    esc cancel"
)

func (m Model) startBugReport(rest string) (tea.Model, tea.Cmd) {
	if m.engine == nil {
		m.appendMeta("bug report requires a runtime engine")
		return m, nil
	}
	args, err := bugreport.ParseArgs(rest)
	if err != nil {
		m.appendMeta(err.Error())
		return m, nil
	}
	m.bug = bugFlow{step: bugStepHint, hint: args.Hint}
	m.overlay = overlayBug
	return m, nil
}

func (m Model) handleBugKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.bug.step == bugStepHint {
		return m.handleBugHintKey(msg)
	}
	switch m.bug.pick.handleKey(msg, m.keys) {
	case "confirm":
		it, ok := m.bug.pick.current()
		if !ok {
			return m.cancelBug()
		}
		return m.advanceBug(it.ID)
	case "cancel":
		return m.cancelBug()
	default:
		return m, nil
	}
}

func (m Model) handleBugHintKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.keyIs(msg, "tui.select.cancel") {
		return m.cancelBug()
	}
	if m.keyIs(msg, "tui.input.submit") {
		m.bug.hint = strings.TrimSpace(m.bug.hint)
		m = m.showBugTranscript()
		return m, nil
	}
	if msg.Type == tea.KeyBackspace || msg.Type == tea.KeyCtrlH {
		r := []rune(m.bug.hint)
		if len(r) > 0 {
			m.bug.hint = string(r[:len(r)-1])
		}
		return m, nil
	}
	if msg.Type == tea.KeyRunes && !msg.Alt {
		m.bug.hint += string(msg.Runes)
		return m, nil
	}
	return m, nil
}

func (m Model) advanceBug(id string) (tea.Model, tea.Cmd) {
	switch m.bug.step {
	case bugStepTranscript:
		if id != "yes" {
			m.bug.includeSession = false
			m = m.showBugSummary()
			return m, nil
		}
		if m.engine == nil || m.engine.Opts.Session == nil {
			m = m.clearBug()
			m.appendMeta("no session to include in the bug report")
			return m, nil
		}
		m.bug.includeSession = true
		m = m.showBugConfirm()
		return m, nil
	case bugStepSummary:
		m.bug.includeSummary = id == "yes"
		m = m.showBugConfirm()
		return m, nil
	case bugStepConfirm:
		if id == "export" {
			return m.confirmBugExport()
		}
		return m.cancelBug()
	default:
		return m.cancelBug()
	}
}

func (m Model) showBugTranscript() Model {
	return m.showBugChoice(bugStepTranscript, "Include the session transcript?\n"+bugTranscript, []pickerItem{
		{ID: "yes", Label: "Yes, include the transcript"},
		{ID: "no", Label: "No"},
	})
}

func (m Model) showBugSummary() Model {
	title := fmt.Sprintf("Attach a summary written by %s instead?\nThe transcript is sent to %s with your credentials and tokens. Only the generated summary is attached; the transcript stays on your machine.", m.bugModelName(), m.bugProviderName())
	return m.showBugChoice(bugStepSummary, title, []pickerItem{
		{ID: "yes", Label: "Yes, generate a summary"},
		{ID: "no", Label: "No"},
	})
}

func (m Model) showBugConfirm() Model {
	description := m.bug.hint
	if description == "" {
		description = "none"
	}
	transcript := "not included"
	if m.bug.includeSession {
		transcript = "included"
	}
	summary := "none"
	if m.bug.includeSummary {
		summary = "written by " + m.bugModelName()
	}
	title := fmt.Sprintf("Bug report\nDescription: %s\nTranscript: %s\nSummary: %s\n\nExport writes a zip archive to the current directory.", description, transcript, summary)
	return m.showBugChoice(bugStepConfirm, title, []pickerItem{
		{ID: "export", Label: "Export as Zip"},
		{ID: "cancel", Label: "Cancel"},
	})
}

func (m Model) showBugChoice(step bugStep, title string, items []pickerItem) Model {
	m.bug.step = step
	m.bug.pick = listPicker{
		title:      title,
		hint:       bugChoiceHint,
		skipFilter: true,
		active:     true,
	}
	m.bug.pick.setItems(items)
	return m
}

func (m Model) confirmBugExport() (tea.Model, tea.Cmd) {
	args := bugreport.Args{
		Hint:       m.bug.hint,
		Transcript: m.bug.includeSession,
		Summary:    m.bug.includeSummary,
	}
	m = m.clearBug()
	if args.Summary {
		return m.beginBugSummary(args)
	}
	return m.finishBugReport(args, "")
}

func (m Model) beginBugSummary(args bugreport.Args) (tea.Model, tea.Cmd) {
	msgs := append([]ai.Message(nil), m.history...)
	eng := m.engine
	hint := args.Hint
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	m.running = true
	m.appendMeta("writing bug report summary…")
	return m, func() tea.Msg {
		summary, err := eng.SummarizeBugReport(ctx, msgs, hint)
		return bugSummaryMsg{args: args, summary: summary, err: err}
	}
}

func (m Model) cancelBug() (tea.Model, tea.Cmd) {
	m = m.clearBug()
	m.appendMeta("Bug report cancelled")
	return m, nil
}

func (m Model) clearBug() Model {
	m.overlay = overlayNone
	m.bug = bugFlow{}
	return m
}

func (m Model) bugView() string {
	if m.bug.step == bugStepHint {
		var b strings.Builder
		b.WriteString("Report a bug\n")
		b.WriteString(bugDisclaimer)
		b.WriteString("\n\nWhat went wrong? (optional)\n\n> ")
		b.WriteString(m.bug.hint)
		b.WriteString("\n\n")
		b.WriteString(bugChoiceHint)
		return b.String()
	}
	return m.bug.pick.view()
}

func (m Model) bugModelName() string {
	if name := strings.TrimSpace(m.cfg.ResolvedModel()); name != "" {
		return name
	}
	return "the current model"
}

func (m Model) bugProviderName() string {
	if name := strings.TrimSpace(m.cfg.ResolvedProvider()); name != "" {
		return name
	}
	return "your provider"
}

func (m Model) finishBugSummary(msg bugSummaryMsg) (tea.Model, tea.Cmd) {
	m.running = false
	m.cancel = nil
	if errors.Is(msg.err, bugreport.ErrCancelled) || errors.Is(msg.err, context.Canceled) {
		m.appendMeta("Bug report cancelled")
		return m, nil
	}
	if msg.err != nil {
		m.appendMeta("bug report summary: " + msg.err.Error())
		return m, nil
	}
	return m.finishBugReport(msg.args, msg.summary)
}

func (m Model) finishBugReport(args bugreport.Args, summary string) (tea.Model, tea.Cmd) {
	note := func(s string) (tea.Model, tea.Cmd) {
		m.appendMeta(s)
		return m, nil
	}
	dir := m.engine.Opts.Cwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	written, err := bugreport.Write(dir, m.engine.BugInput(args.Hint, args.Transcript, summary))
	if err != nil {
		return note("bug report: " + err.Error())
	}
	if written.CrashCount > 0 {
		bugreport.ClearCrashLog(m.engine.Opts.AgentDir)
	}
	if m.engine.Opts.Session != nil {
		_, _ = m.engine.Opts.Session.AppendCustomEntry(bugreport.CustomType, bugreport.SessionData(written, args.Hint, args.Transcript, summary != ""))
	}
	link := written.URL
	if m.cfg.HyperlinksEnabled(true) {
		link = osc8(written.URL, written.URL)
	}
	m.appendBugReport("bug report: "+written.Path, link)
	return m, nil
}

func (m *Model) noteBugHint(msg *ai.AssistantMessage) {
	if m.bugHintShown || !bugreport.ShouldSuggestBug(msg) {
		return
	}
	m.bugHintShown = true
	if msg.ErrorMessage != "" {
		m.appendError(msg.ErrorMessage)
	}
	m.appendMeta("If this looks like a pigo bug, /bug writes a report you can attach to a GitHub issue.")
}

func (m *Model) noteCrash() {
	if m.engine == nil {
		return
	}
	crash := bugreport.TakeUnnotifiedCrash(m.engine.Opts.AgentDir, time.Now())
	if crash == nil {
		return
	}
	when := crash.Timestamp
	if ts, err := time.Parse(time.RFC3339Nano, crash.Timestamp); err == nil {
		when = ts.Local().Format("2006-01-02 15:04:05")
	}
	text := fmt.Sprintf("pigo crashed on %s (%s). Run /bug to report it; the crash details are attached automatically.", when, crash.Message)
	stack := ""
	if crash.Stack != nil {
		stack = *crash.Stack
	}
	if hint := bugreport.ExtensionHint(stack, m.engine.LoadedExtensions()); hint != "" {
		text += "\n" + hint
	}
	m.appendMeta(text)
}

func recordTUIPanic(eng *runtime.Engine, rec any) {
	recordPanic(eng, rec, string(debug.Stack()))
}

// recordCaughtPanic stores a panic Bubble Tea already recovered. The original
// stack was printed by Bubble Tea and is not available here.
func recordCaughtPanic(eng *runtime.Engine, rec any) {
	recordPanic(eng, rec, "")
}

func recordPanic(eng *runtime.Engine, rec any, stack string) {
	cwd, _ := os.Getwd()
	dir := ""
	sessionFile := ""
	var exts []bugreport.Extension
	if eng != nil {
		if eng.Opts.Cwd != "" {
			cwd = eng.Opts.Cwd
		}
		dir = eng.Opts.AgentDir
		exts = eng.LoadedExtensions()
		if eng.Opts.Session != nil {
			sessionFile = eng.Opts.Session.File()
		}
	}
	bugreport.RecordCrash(dir, bugreport.CrashInput{
		Kind:        bugreport.KindFatal,
		Err:         rec,
		Stack:       stack,
		SessionFile: sessionFile,
		Cwd:         cwd,
	})
	if stack != "" {
		fmt.Fprintf(os.Stderr, "pigo panicked: %v\n\n%s\n", rec, stack)
	} else {
		fmt.Fprintf(os.Stderr, "pigo panicked: %v\n", rec)
	}
	if hint := bugreport.ExtensionHint(stack, exts); hint != "" {
		fmt.Fprintln(os.Stderr, hint)
	}
	fmt.Fprintln(os.Stderr, "To report this crash: start pigo and run /bug. The crash details are attached automatically.")
}
