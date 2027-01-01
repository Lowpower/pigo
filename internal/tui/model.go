package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textarea"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/changelog"
	"github.com/Lowpower/pigo/internal/compaction"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/keys"
	"github.com/Lowpower/pigo/internal/llama"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/prompt"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/skills"
	"github.com/Lowpower/pigo/internal/slash"
	"github.com/Lowpower/pigo/internal/theme"
	"github.com/Lowpower/pigo/internal/tools"
	"github.com/Lowpower/pigo/internal/trust"
)

const maxEditorWidth = 100

// entry is one rendered line/block in the transcript.
type entry struct {
	role       string
	kind       entryKind
	raw        string
	suffix     string
	images     []ai.ImageContent
	bang       *bangEntry
	rendered   string
	thinking   string // raw thinking block (Ctrl+T)
	toolOut    string // raw tool result (Ctrl+O)
	toolCallID string
	toolName   string
	toolArgs   map[string]any
	toolCustom bool // extension renderer owns the call line
	startedAt  time.Time
	shellLive  bool // bash/powershell/codemode call still running; Elapsed is drawn from startedAt
	partial    bool
	isError    bool

	// foldID is set for branch summary, compaction summary, and skill invocation.
	// Fold open/closed lives in Model.blockOpen and is not written to the session.
	foldID    string
	foldKind  string
	foldTitle string
	foldBody  string
}

// agentEventMsg / agentClosedMsg carry agent-loop events into the bubbletea loop.
type agentEventMsg struct{ ev agent.Event }
type agentClosedMsg struct{}
type shareDoneMsg struct{ text string }
type llamaDoneMsg struct{ text string }
type imageGenMsg struct {
	prompt string
	images []ai.ImageContent
	err    error
}
type compactDoneMsg struct {
	history []ai.Message
	summary string
	err     error
}
type afterAgentEndMsg struct {
	hist  []ai.Message
	again bool
}
type promptReadyMsg struct {
	stream *agent.Stream
}
type treeNavDoneMsg struct {
	target string
	res    session.NavigateResult
	err    error
}

type queuedPrompt struct {
	text   string
	images []ai.ImageContent
}

// StartupPrompt is one CLI message sent after the TUI is on screen.
// Images are attached to the first prompt only.
type StartupPrompt struct {
	Text   string
	Images []ai.ImageContent
}

type startupPromptMsg struct{}

// Model is the interactive TUI: it drives the agent loop (internal/agent)
// with real tools (internal/tools) and a provider (internal/ai), streaming the
// assistant response to screen live (plain text during the turn), then rendering
// it as markdown via glamour once the turn ends.
type Model struct {
	cfg                config.Config
	engine             *runtime.Engine
	theme              theme.Theme
	themeErrors        []string
	termColors         theme.SystemInput
	termColorsOK       bool
	schemeNotify       bool
	appearanceWait     int
	appearanceReported string
	termOSC            string
	editor             promptEditor

	transcript  []entry
	history     []ai.Message // raw user/assistant messages carried across turns
	queued      []queuedPrompt
	startup     []StartupPrompt
	holdStartup bool

	streaming         string // in-progress assistant text (plain)
	streamingThinking string
	streamingActive   bool
	running           bool
	provider          string
	hideThinking      bool
	toolsExpanded     bool
	retryPrefix       int
	usage             ai.Usage
	gitCwd            string
	gitBranch         string

	agentEvents <-chan agent.Event
	cancel      context.CancelFunc
	runCtx      context.Context // context of the in-flight user run; nil when idle

	width, height int
	quitting      bool

	glam *glamour.TermRenderer

	titleStyle  lipgloss.Style
	metaStyle   lipgloss.Style
	userStyle   lipgloss.Style
	toolStyle   lipgloss.Style
	errStyle    lipgloss.Style
	streamStyle lipgloss.Style
	footerStyle lipgloss.Style

	keys        *keys.Manager
	models      modelPicker
	scoped      scopedModelsPicker
	scopedGen   int
	sessions    sessionPicker
	complete    completer
	completeDir string
	bashCancel  context.CancelFunc
	bashRunning bool
	bashEvents  chan tea.Msg
	bashLive    string
	bashCommand string
	bashExclude bool

	// now is the clock for the shell elapsed line. Tests replace it.
	now           func() time.Time
	shellTicking  bool
	shellTimerGen int

	lastClear time.Time
	login     loginState

	overlay       overlayKind
	tree          treeOverlay
	fork          forkOverlay
	trustPick     listPicker
	bug           bugFlow
	missingCwd    missingCwdPrompt
	settings      settingsPicker
	llama         llamaOverlay
	mcp           mcpScreen
	lastEscape    time.Time
	summaryCancel context.CancelFunc
	pendingNav    *pendingNav
	border        borderStatus
	anthropicWarn bool
	clipOSC       string
	prog          *programStatus // OSC 7501; shared by model copies
	statusSeq     string         // one program-status report for the next view
	copyFlash     string
	copyFlashTree bool
	copyFlashGen  int
	imgProto      string
	kittyPNGs     map[string]kittyConversion
	termLinks     bool // Herdr: Markdown links use OSC 8 when hyperlinks are on
	cellWidthPx   int
	cellHeightPx  int
	altScreen     bool
	lastWidth     int
	lastHeight    int
	scrollOff     int
	searchActive  bool
	searchQuery   string
	searchN       int
	searchHits    []int
	thinkingPick  listPicker
	sel           textSel
	wheelAccel    *wheelScrollAccelerator
	wheelKey      string
	wheelNow      func() int64 // injected clock for wheel acceleration; nil uses time.Now
	blockOpen     map[string]bool

	extHub            *extUIHub
	extStatus         map[string]string
	extWidgets        []extWidget
	extTitle          string
	extUI             extUIState
	extFooterSet      bool
	extFooter         []string
	extHeader         []string
	workingMessage    string
	workingVisible    *bool
	workingFrames     []string
	workingInterval   int
	thinkingLabel     string
	extCustomDock     *extCustomState   // non-overlay custom UI; a new open replaces it
	extCustomOverlays []*extCustomState // overlay stack, bottom to top; close matches id
	termHosts         []*ext.Host
	bugHintShown      bool
	prevDropAssistant *ai.AssistantMessage
}

// New builds the interactive model from the resolved config.
func New(cfg config.Config) Model {
	caps := detectCapabilities(os.Getenv)
	m := Model{
		cfg:          cfg,
		editor:       newPromptEditor(),
		keys:         keys.NewManager(config.DefaultConfigDir()),
		imgProto:     cfg.ImageProtocol(caps.images),
		kittyPNGs:    map[string]kittyConversion{},
		termLinks:    caps.hyperlinks,
		cellWidthPx:  kittyCellWidthPx,
		cellHeightPx: kittyCellHeightPx,
		altScreen:    useAltScreen(cfg),
		hideThinking: cfg.HideThinking(),
		complete:     completer{maxVisible: cfg.AutocompleteVisible()},
		prog:         newProgramStatus(),
	}
	applyTrueColor(cfg)
	m.applyTheme(theme.Load(cfg.Theme, "", ""))
	m.refreshGit()
	return m
}

// applyTrueColor sets the process color profile from terminal.trueColor.
// on is 24-bit, off is 256-color, and auto follows termenv detection
// without dropping below 256-color.
func applyTrueColor(cfg config.Config) {
	lipgloss.SetColorProfile(colorProfile(cfg.TrueColorMode(), termenv.EnvColorProfile()))
}

func colorProfile(mode string, detected termenv.Profile) termenv.Profile {
	switch mode {
	case "on":
		return termenv.TrueColor
	case "off":
		return termenv.ANSI256
	default:
		if detected == termenv.TrueColor {
			return termenv.TrueColor
		}
		return termenv.ANSI256
	}
}

func styleFG(s lipgloss.Style, color string) lipgloss.Style {
	if strings.TrimSpace(color) == "" {
		return s
	}
	return s.Foreground(lipgloss.Color(color))
}

func (m *Model) loadTheme(name string) {
	res := theme.LoadWithResult(m.themeOpts(name))
	m.themeErrors = res.Errors
	m.applyTheme(res.Theme)
}

func (m *Model) applyTheme(th theme.Theme) {
	m.theme = th
	m.titleStyle = styleFG(lipgloss.NewStyle().Bold(true), th.Accent)
	m.metaStyle = styleFG(lipgloss.NewStyle().Faint(true), th.Muted)
	m.userStyle = styleFG(lipgloss.NewStyle().Bold(true), th.User)
	m.toolStyle = styleFG(lipgloss.NewStyle(), th.Tool)
	m.errStyle = styleFG(lipgloss.NewStyle(), th.Error)
	m.streamStyle = styleFG(lipgloss.NewStyle(), th.Assistant)
	m.footerStyle = styleFG(lipgloss.NewStyle().Faint(true), th.Muted)
	m.editor.applyTheme(th)
	m.glam = newThemeRenderer(m.markdownWidth(), th)
	m.rerenderTranscript()
}

func (m Model) editorBorderColor() string {
	th := m.theme
	color := func(name, fallback string) string {
		if th.Colors != nil {
			if c := strings.TrimSpace(th.Colors[name]); c != "" {
				return c
			}
		}
		return fallback
	}
	if m.editor.bashMode() {
		return color("bashMode", th.Tool)
	}
	switch strings.ToLower(strings.TrimSpace(m.cfg.Thinking)) {
	case "minimal":
		return color("thinkingMinimal", th.Accent)
	case "low":
		return color("thinkingLow", th.Accent)
	case "medium":
		return color("thinkingMedium", th.Accent)
	case "high":
		return color("thinkingHigh", th.Accent)
	case "xhigh":
		return color("thinkingXhigh", th.Accent)
	case "max":
		return color("thinkingMax", color("thinkingXhigh", th.Accent))
	default:
		return color("thinkingOff", th.Muted)
	}
}

func (m Model) framedEditor() string {
	m.editor.syncHeight(m.height)
	if m.cfg.HardwareCursor() {
		// Blink false paints Cursor.Style. The truecolor style marks that cell
		// so the final view can find it and strip the reverse video.
		m.editor.ta.Cursor.Style = hardwareCursorStyle
		m.editor.ta.Cursor.Blink = false
	}
	inner := m.editor.View()
	if n := m.cfg.EditorPadX(); n > 0 {
		inner = padLines(inner, n)
	}
	w := m.layoutWidth()
	if w < 1 {
		w = 40
	}
	bar := lipgloss.NewStyle().Foreground(lipgloss.Color(m.editorBorderColor())).Render(strings.Repeat("─", w))
	return m.renderEditorTopBorder(w) + "\n" + inner + "\n" + bar
}

func (m Model) compactionQueueView() string {
	if m.engine == nil {
		return ""
	}
	items := m.engine.CompactionPending()
	if len(items) == 0 {
		return ""
	}
	lines := make([]string, 0, len(items))
	for _, item := range items {
		label := "steering"
		if item.Follow {
			label = "follow-up"
		}
		lines = append(lines, label+": "+item.Text)
	}
	return m.metaStyle.Render(strings.Join(lines, "\n"))
}

func (m Model) themeOpts(name string) theme.LoadOptions {
	opt := theme.LoadOptions{Name: name, NoDiscovery: true}
	if m.termColorsOK {
		opt.Terminal = m.termColors
	}
	if m.engine != nil {
		extra := append([]string{}, m.engine.Opts.ThemePaths...)
		if !m.engine.Opts.NoThemes {
			extra = append(extra, m.engine.ThemeFiles...)
		}
		opt.Extra = extra
	}
	return opt
}

func markdownStyleFor(isTTY, dark bool) string {
	if !isTTY {
		return "notty"
	}
	if dark {
		return "dark"
	}
	return "light"
}

func isTermQueryLeak(msg tea.KeyMsg) bool {
	if msg.Paste || len(msg.Runes) == 0 {
		return false
	}
	s := string(msg.Runes)
	if strings.Contains(s, "]11;") || strings.Contains(s, "rgb:0000/") || strings.Contains(s, "]7501;") {
		return true
	}
	if cellSizeLeakRe.MatchString(s) {
		return true
	}
	return strings.Contains(s, "[1;1R")
}

// Init implements tea.Model.
func (m Model) Init() tea.Cmd {
	var cmd tea.Cmd
	if m.cfg.HardwareCursor() {
		cmd = tea.Batch(textarea.Blink, tea.ShowCursor)
	} else {
		cmd = textarea.Blink
	}
	if extra := m.startupCmd(); extra != nil {
		cmd = tea.Batch(cmd, extra)
	}
	return cmd
}

// startupCmd asks Update to send CLI prompts once the program is running.
// Resume keeps them until a session is adopted.
func (m Model) startupCmd() tea.Cmd {
	if m.holdStartup || len(m.startup) == 0 {
		return nil
	}
	return func() tea.Msg { return startupPromptMsg{} }
}

func (m Model) dropStartup() Model {
	m.startup = nil
	m.holdStartup = false
	return m
}

// releaseStartup starts the first CLI prompt and queues the rest.
func (m Model) releaseStartup() (tea.Model, tea.Cmd) {
	if len(m.startup) == 0 {
		m.holdStartup = false
		return m, nil
	}
	first := m.startup[0]
	for _, p := range m.startup[1:] {
		m.queued = append(m.queued, queuedPrompt{text: p.Text, images: p.Images})
	}
	m.startup = nil
	m.holdStartup = false
	return m.startTurn(first.Text, first.Images)
}

// overlayVisible reports whether a fullscreen layer is covering the editor.
func (m Model) overlayVisible() bool {
	if m.sessionPickerActive() || m.settingsActive() || m.llamaActive() || m.mcpActive() || m.scopedModelsActive() ||
		m.modelPickerActive() || m.thinkingPickerActive() || m.loginActive() || m.extUI.active {
		return true
	}
	if m.visibleOverlay() != nil {
		return true
	}
	return m.overlay != overlayNone
}

// hardwareCursorCmd is the cursor command for the current overlay state.
// After quit, the shell owns the cursor and this returns nil.
func hardwareCursorCmd(visible, hardware, quitting bool) tea.Cmd {
	if quitting {
		return nil
	}
	if visible || !hardware {
		return tea.HideCursor
	}
	return tea.ShowCursor
}

func withHardwareCursor(out tea.Model, wasOverlay bool, cmd tea.Cmd) tea.Cmd {
	next, ok := out.(Model)
	if !ok || next.overlayVisible() == wasOverlay {
		return cmd
	}
	c := hardwareCursorCmd(next.overlayVisible(), next.cfg.HardwareCursor(), next.quitting)
	if c == nil {
		return cmd
	}
	return tea.Batch(cmd, c)
}

// Update implements tea.Model.
func (m Model) Update(msg tea.Msg) (out tea.Model, nextCmd tea.Cmd) {
	m.termOSC = ""
	wasOverlay := m.overlayVisible()
	m.statusSeq = ""
	defer func() {
		rec := recover()
		if rec != nil {
			recordTUIPanic(m.engine, rec)
			m.quitting = true
			out = m
			nextCmd = tea.Quit
			return
		}
		if mm, ok := out.(Model); ok {
			mm.publishProgramStatus()
			out = mm
		}
		nextCmd = withHardwareCursor(out, wasOverlay, nextCmd)
	}()
	if next, ok := m.handleExtMsg(msg); ok {
		return next, nil
	}
	switch msg := msg.(type) {
	case extKickMsg:
		if m.running {
			if m.engine != nil {
				m.engine.PushSteerImages(msg.user, msg.images)
			}
			return m, nil
		}
		if m.engine != nil {
			if content, ok := m.engine.PeekCustomTrigger(); ok {
				if strings.TrimSpace(content) == "" {
					return m.startCustomTurn()
				}
				return m.startTurn(content, nil)
			}
		}
		return m.startTurn(msg.user, msg.images)
	case startupPromptMsg:
		return m.releaseStartup()
	case extShutdownMsg:
		m.quitting = true
		return m, tea.Quit
	case tea.WindowSizeMsg:
		cmds := []tea.Cmd{}
		if m.cfg.ClearOnShrink() && m.lastWidth > 0 && (msg.Width < m.lastWidth || msg.Height < m.lastHeight) {
			cmds = append(cmds, tea.ClearScreen)
		}
		m.lastWidth, m.lastHeight = msg.Width, msg.Height
		m.width, m.height = msg.Width, msg.Height
		edW := m.layoutWidth() - 2*m.cfg.EditorPadX()
		if edW < 20 {
			edW = 20
		}
		m.editor.SetWidth(edW)
		m.editor.syncHeight(msg.Height)
		m.glam = newThemeRenderer(m.markdownWidth(), m.theme)
		m.rerenderTranscript()
		return m, tea.Batch(cmds...)

	case tea.ResumeMsg:
		if m.prog != nil {
			m.prog.force = true
			m.prog.report()
		}
		return m, nil

	case externalEditorDoneMsg:
		if msg.ok {
			m.editor.SetValue(msg.content)
		}
		return m, nil

	case bashChunkMsg:
		m.bashLive += msg.text
		return m, waitBashEvent(m.bashEvents)

	case bashDoneMsg:
		return m.handleBashDone(msg)

	case scopedRefreshMsg:
		return m.handleScopedRefresh(msg)

	case copyFlashClearMsg:
		if msg.gen != m.copyFlashGen {
			return m, nil
		}
		if m.copyFlashTree && m.tree.status == m.copyFlash {
			m.tree.status = ""
		}
		m.copyFlash = ""
		m.copyFlashTree = false
		return m, nil

	case mcpTickMsg, mcpAuthURLMsg, mcpLoginDoneMsg:
		next, cmd := m.handleMCPMsg(msg)
		return next, cmd

	case appearanceTimeoutMsg:
		m.expireAppearanceQuery(msg)
		return m, nil

	case tea.KeyMsg:
		if handled, cmd := m.handleTerminalReport(msg); handled {
			return m, cmd
		}
		if isTermQueryLeak(msg) {
			return m, nil
		}
		if consumed, next := m.handleTerminalInput(msg); consumed {
			return next, nil
		}
		if m.sessionPickerActive() {
			return m.handleSessionPickerKey(msg)
		}
		if m.llamaActive() {
			return m.handleLlamaKey(msg)
		}
		if m.mcpActive() {
			return m.handleMCPKey(msg)
		}
		if m.settingsActive() {
			return m.handleSettingsKey(msg)
		}
		if m.scopedModelsActive() {
			return m.handleScopedModelsKey(msg)
		}
		if m.overlay != overlayNone {
			switch m.overlay {
			case overlayFork:
				return m.handleForkKey(msg)
			case overlayTrust:
				return m.handleTrustKey(msg)
			case overlayMissingCwd:
				return m.handleMissingCwdKey(msg)
			case overlayBug:
				return m.handleBugKey(msg)
			default:
				return m.handleTreeKey(msg)
			}
		}
		if m.modelPickerActive() {
			return m.handleModelPickerKey(msg)
		}
		if m.thinkingPickerActive() {
			return m.handleThinkingPickerKey(msg)
		}
		if m.loginActive() {
			return m.handleLoginKey(msg)
		}
		if m.customKeyTarget() != nil {
			return m.handleExtCustomKey(msg)
		}
		if m.extUI.active {
			return m.handleExtUIKey(msg)
		}
		if next, ok := m.tryExtensionShortcut(msg); ok {
			return next, nil
		}
		if m.complete.active {
			if m.keyIs(msg, "tui.select.up") || m.keyIs(msg, "tui.editor.cursorUp") {
				m.complete.move(-1)
				return m, nil
			}
			if m.keyIs(msg, "tui.select.down") || m.keyIs(msg, "tui.editor.cursorDown") {
				m.complete.move(1)
				return m, nil
			}
			if m.keyIs(msg, "tui.input.tab") {
				return m.applyCompletion()
			}
			if m.keyIs(msg, "tui.select.confirm") || m.keyIs(msg, "tui.input.submit") {
				slash := strings.HasPrefix(m.complete.prefix, "/")
				next, cmd := m.applyCompletion()
				m = next.(Model)
				if slash {
					return m.submit()
				}
				return m, cmd
			}
			if m.keyIs(msg, "tui.select.cancel") || m.keyIs(msg, "app.interrupt") {
				m.complete.hide()
				return m, nil
			}
		}
		if m.editor.jump != "" {
			if m.keyIs(msg, "tui.editor.jumpForward") || m.keyIs(msg, "tui.editor.jumpBackward") {
				m.editor.jump = ""
				return m, nil
			}
			if ch, ok := printableJump(msg); ok {
				dir := m.editor.jump
				m.editor.jump = ""
				m.editor.jumpTo(ch, dir)
				return m, nil
			}
			m.editor.jump = ""
		}
		if m.keyIs(msg, "app.clear") {
			return m.handleClear()
		}
		if m.keyIs(msg, "app.exit") && strings.TrimSpace(m.editor.Value()) == "" {
			m.quitting = true
			return m, tea.Quit
		}
		if m.keyIs(msg, "app.interrupt") {
			if m.abortBorderStatus() {
				return m, nil
			}
			if m.running && m.cancel != nil {
				if m.prog != nil {
					m.prog.markAborted()
				}
				m.cancel()
				return m, nil
			}
			if m.bashRunning && m.bashCancel != nil {
				m.bashCancel()
				return m, nil
			}
			return m.handleIdleEscape()
		}
		if m.keyIs(msg, "tui.input.tab") {
			m.refreshComplete(true)
			if m.complete.active && len(m.complete.items) == 1 {
				m.complete.sel = 0
				return m.applyCompletion()
			}
			return m, nil
		}
		if m.keyIs(msg, "tui.input.submit") {
			return m.submit()
		}
		if m.keyIs(msg, "app.message.copy") {
			return m.copySelectionOrAssistant()
		}
		if m.keyIs(msg, "app.message.dequeue") {
			m.restoreQueuedToEditor()
			return m, nil
		}
		if m.keyIs(msg, "app.suspend") {
			if m.prog != nil {
				m.prog.queueClear()
			}
			return m, func() tea.Msg { return tea.Suspend() }
		}
		if m.altScreen {
			if next, ok := m.handleAltScreenKey(msg); ok {
				return next, nil
			}
		}
		if m.keyIs(msg, "app.message.followUp") {
			return m.queueFollowUp()
		}
		if m.keyIs(msg, "app.model.cycleForward") {
			return m.cycleModel(false)
		}
		if m.keyIs(msg, "app.model.cycleBackward") {
			return m.cycleModel(true)
		}
		if m.keyIs(msg, "app.thinking.cycle") {
			return m.cycleThinking()
		}
		if m.keyIs(msg, "app.thinking.toggle") {
			m.hideThinking = !m.hideThinking
			on := m.hideThinking
			m.cfg.HideThinkingBlock = &on
			if m.engine != nil && m.engine.Opts.UserConfig != nil {
				m.engine.Opts.UserConfig.HideThinkingBlock = &on
			}
			if m.engine != nil {
				m.persistSettings()
			}
			state := "visible"
			if m.hideThinking {
				state = "hidden"
			}
			m.appendMeta("thinking blocks: " + state)
			return m, nil
		}
		if m.keyIs(msg, "app.tools.expand") {
			m.toolsExpanded = !m.toolsExpanded
			return m, nil
		}
		if m.keyIs(msg, "app.model.select") {
			return m.openModelPicker("")
		}
		if m.keyIs(msg, "app.session.tree") {
			return m.openTree()
		}
		if m.keyIs(msg, "app.session.fork") {
			return m.openFork()
		}
		if m.keyIs(msg, "app.session.resume") {
			return m.openSessionPicker()
		}
		if m.keyIs(msg, "app.session.new") {
			return m.startNewSession()
		}
		if m.keyIs(msg, "app.editor.external") {
			return m.openExternalEditor()
		}
		if m.keyIs(msg, "app.clipboard.pasteImage") {
			if err := m.editor.pasteClipboard(); err != nil {
				return m.showCopyFailure(err.Error(), false)
			}
			return m, nil
		}
		if m.editor.handle(msg, m.keys) {
			m.refreshComplete(false)
			return m, nil
		}

	case loginDoneMsg, loginEventMsg, loginPromptMsg:
		return m.handleLoginMsg(msg)

	case agentEventMsg:
		cmd := m.applyAgentEvent(msg.ev)
		tick := m.armShellTimer()
		if cmd != nil {
			return m, tea.Batch(cmd, tick)
		}
		return m, tea.Batch(waitForAgentEvent(m.agentEvents), tick)

	case shellTimerMsg:
		if msg.gen != m.shellTimerGen || !m.anyShellLive() {
			return m, nil
		}
		return m, m.shellTimerCmd()

	case agentClosedMsg:
		wasRunning := m.running
		m.running = false
		m.streamingActive = false
		m.streaming = ""
		m.agentEvents = nil
		m.cancel = nil
		if len(m.queued) == 0 && wasRunning && m.prog != nil {
			m.prog.noteSettle()
		}
		if m.pendingNav != nil {
			nav := *m.pendingNav
			m.pendingNav = nil
			return m.applyTreeNav(nav.target, nav.summarize, nav.custom, nav.replace)
		}
		if len(m.queued) > 0 {
			next := m.queued[0]
			m.queued = m.queued[1:]
			return m.startTurn(next.text, next.images)
		}
		if m.engine != nil && m.engine.WantShutdown() {
			m.quitting = true
			return m, tea.Quit
		}
		return m, nil

	case sessionEventMsg:
		m.applySessionEvent(msg)
		return m, m.borderTickCmd()

	case borderTickMsg:
		if msg.gen != m.border.gen || m.border.kind == statusIdle {
			return m, nil
		}
		m.border.frame++
		return m, m.borderTickCmd()

	case compactDoneMsg:
		return m.handleCompactDone(msg)

	case bugSummaryMsg:
		return m.finishBugSummary(msg)

	case afterAgentEndMsg:
		return m.handleAfterAgentEnd(msg)

	case promptReadyMsg:
		if msg.stream == nil {
			m.running = false
			m.cancel = nil
			if m.prog != nil {
				m.prog.noteSettle()
			}
			return m, nil
		}
		m.agentEvents = msg.stream.Events()
		return m, waitForAgentEvent(m.agentEvents)

	case treeNavDoneMsg:
		return m.applyTreeNavResult(msg.target, msg.res, msg.err)

	case shareDoneMsg:
		m.appendMeta(msg.text)
		return m, nil

	case llamaDoneMsg:
		m.appendMeta(msg.text)
		return m, nil

	case imageGenMsg:
		return m.handleImageGen(msg)

	case tea.MouseMsg:
		if m.altScreen {
			return m.handleAltScreenMouse(msg)
		}
		return m, nil

	case llamaCatalogMsg, llamaSearchTickMsg, llamaSearchResultMsg, llamaDetailsMsg, llamaActionDoneMsg:
		return m.handleLlamaMsg(msg)
	}

	var cmd tea.Cmd
	if key, ok := msg.(tea.KeyMsg); ok && m.keys != nil {
		if key.Type == tea.KeyRunes || key.Type == tea.KeySpace ||
			m.keyIs(key, "tui.input.newLine") ||
			m.keyIs(key, "tui.editor.deleteCharBackward") ||
			m.keyIs(key, "tui.editor.deleteCharForward") {
			m.editor.pushUndo()
		}
	}
	m.editor.ta, cmd = m.editor.ta.Update(msg)
	if key, ok := msg.(tea.KeyMsg); ok && m.keys != nil {
		m.editor.afterTextareaKey(key, m.keys)
	}
	m.editor.syncHeight(m.height)
	m.refreshComplete(false)
	return m, cmd
}

func (m Model) queueFollowUp() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.editor.Expanded())
	if text == "" {
		return m, nil
	}
	images := extractImages(text)
	if next, handled := m.queueDuringCompaction(text, images, true); handled {
		return next, nil
	}
	m.editor.Reset()
	if !m.running {
		return m.startTurn(text, images)
	}
	if m.engine != nil {
		m.engine.PushFollowImages(text, images)
	} else {
		m.queued = append(m.queued, queuedPrompt{text: text, images: images})
	}
	m.appendMeta("follow-up: " + text)
	return m, nil
}

func (m Model) cycleModel(backward bool) (tea.Model, tea.Cmd) {
	note := func(s string) (tea.Model, tea.Cmd) {
		m.appendMeta(s)
		return m, nil
	}
	if m.engine == nil {
		return note("no engine to cycle models")
	}
	next, ok := m.engine.CycleModel(backward)
	if !ok {
		return note("only one model available")
	}
	m.cfg = m.engine.Opts.Config
	m.provider = m.engine.Provider
	return note("model = " + next.Provider + "/" + next.ID)
}

func (m Model) cycleThinking() (tea.Model, tea.Cmd) {
	if m.engine != nil {
		level, ok := m.engine.CycleThinkingOK()
		m.cfg = m.engine.Opts.Config
		if !ok {
			m.appendMeta("model does not support thinking")
			return m, nil
		}
		m.appendMeta("thinking = " + level)
		return m, nil
	}
	m.cfg.Thinking = models.NextThinkingLevel(m.cfg.Thinking)
	m.appendMeta("thinking = " + m.cfg.Thinking)
	return m, nil
}

func (m Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.editor.Expanded())
	if text == "" {
		return m, nil
	}
	images := extractImages(text)
	if next, handled := m.queueDuringCompaction(text, images, false); handled {
		return next, nil
	}
	if command, exclude, ok := parseBang(text); ok {
		m.editor.AddHistory(text)
		m.editor.Reset()
		m.complete.hide()
		return m.startBash(command, exclude)
	}
	if cmd, ok := slash.Parse(text); ok {
		if slash.IsBuiltin(cmd.Name) {
			return m.handleSlash(cmd)
		}
		if m.engine != nil && m.engine.DispatchCommand(cmd.Name, cmd.Rest) {
			m.editor.Reset()
			m.complete.hide()
			return m, nil
		}
		return m.handleSlash(cmd)
	}
	if m.running {
		m.editor.Reset()
		// Enter while streaming steers the current loop; leftover lines
		// after the turn are follow-ups (drained on agentClosedMsg).
		if m.engine != nil {
			m.engine.PushSteerImages(text, images)
			m.appendMeta("steering: " + text)
			return m, nil
		}
		m.queued = append(m.queued, queuedPrompt{text: text, images: images})
		m.appendMeta("queued: " + text)
		return m, nil
	}
	return m.startTurn(text, images)
}

// compacting reports a manual or automatic compaction the user can still type into.
func (m Model) compacting() bool {
	if m.border.kind == statusCompact {
		return true
	}
	return m.engine != nil && m.engine.Compacting()
}

// queueDuringCompaction keeps a prompt typed during compaction.
// Extension commands run immediately. Everything else, including builtin
// slash commands and bang lines, is stored and replayed after compaction.
func (m Model) queueDuringCompaction(text string, images []ai.ImageContent, follow bool) (Model, bool) {
	if strings.TrimSpace(text) == "" || !m.compacting() {
		return m, false
	}
	if cmd, ok := slash.Parse(text); ok && m.engine != nil && m.engine.DispatchCommand(cmd.Name, cmd.Rest) {
		m.editor.Reset()
		m.complete.hide()
		return m, true
	}
	if m.engine != nil && m.engine.EnqueueCompaction(text, images, follow) {
		m.editor.AddHistory(text)
		m.editor.Reset()
		m.complete.hide()
		m.appendMeta("Queued message for after compaction")
		return m, true
	}
	m.appendMeta("Cannot submit a prompt while compaction is in progress.")
	return m, true
}

// flushCompactionReady sends prompts left by an idle compaction.
// The first keeps its steer or follow-up mode. The rest join that turn's
// queues. A turn that is already running owns the engine queues instead.
func (m Model) flushCompactionReady() (tea.Model, tea.Cmd) {
	if m.running || m.engine == nil || m.engine.Compacting() {
		return m, nil
	}
	items := m.engine.TakeCompactionReady()
	if len(items) == 0 {
		return m, nil
	}
	if m.border.kind == statusBranch {
		m.engine.RestoreCompactionReady(items)
		m.appendMeta("Cannot submit a prompt while a branch summary is in progress.")
		return m, nil
	}
	first := items[0]
	m.editor.SetValue(first.Text)
	var next tea.Model
	var cmd tea.Cmd
	if first.Follow {
		next, cmd = m.queueFollowUp()
	} else {
		next, cmd = m.submit()
	}
	done := next.(Model)
	if done.editor.Value() == first.Text && !done.running && !done.bashRunning {
		done.engine.RestoreCompactionReady(items)
		return done, cmd
	}
	for _, item := range items[1:] {
		if item.Follow {
			done.engine.PushFollowImages(item.Text, item.Images)
		} else {
			done.engine.PushSteerImages(item.Text, item.Images)
		}
	}
	return done, cmd
}

func (m Model) startNewSession() (tea.Model, tea.Cmd) {
	note := func(s string) (tea.Model, tea.Cmd) {
		m.appendMeta(s)
		return m, nil
	}
	if m.engine != nil && !m.engine.NewSession("") {
		return note("new session cancelled")
	}
	m.history = nil
	m.transcript = nil
	m.sel = textSel{}
	if m.prog != nil {
		m.prog.reset()
	}
	return note("started a new session")
}

func (m Model) handleSlash(cmd slash.Command) (tea.Model, tea.Cmd) {
	m.editor.Reset()
	note := func(s string) (tea.Model, tea.Cmd) {
		m.appendMeta(s)
		return m, nil
	}
	switch cmd.Name {
	case "quit":
		m.quitting = true
		return m, tea.Quit
	case "help":
		if m.engine != nil {
			return note(slash.HelpTextWith(m.engine.SlashCommands()))
		}
		return note(slash.HelpText())
	case "hotkeys":
		if m.keys != nil {
			return note(m.keys.HotkeysText())
		}
		return note(slash.HotkeysText())
	case "clear":
		m.transcript = nil
		m.sel = textSel{}
		return m, nil
	case "session":
		if m.engine != nil && m.engine.Opts.Session != nil {
			stats := session.CollectStats(m.engine.Opts.Session, m.history, m.engine.ContextWindowFor(m.history), m.engine.System, m.engine.PromptTools())
			stats.CacheWarming = m.engine.CacheWarmingStatus()
			return note(session.FormatInfo(stats, m.engine.Opts.Session.Name()))
		}
		return note("no session (started with --no-session)")
	case "model":
		return m.handleModelCommand(cmd.Rest)
	case "provider":
		if cmd.Rest != "" {
			m.cfg.Provider = cmd.Rest
			m.cfg.DefaultProvider = cmd.Rest
			if m.engine != nil {
				m.engine.ApplyModel(cmd.Rest, "", "")
			}
		}
		return note("provider = " + m.cfg.ResolvedProvider())
	case "theme":
		var follow tea.Cmd
		if cmd.Rest != "" {
			m.cfg.Theme = cmd.Rest
			m.loadTheme(cmd.Rest)
			follow = m.syncSchemeNotify(cmd.Rest)
		}
		msg := "theme = " + m.theme.Name
		if len(m.themeErrors) > 0 {
			msg += "\n" + strings.Join(m.themeErrors, "\n")
		}
		noted, _ := note(msg)
		return noted, follow
	case "thinking":
		if cmd.Rest != "" {
			m.cfg.Thinking = cmd.Rest
			if m.engine != nil {
				m.engine.Opts.Config.Thinking = cmd.Rest
			}
			return note("thinking = " + m.cfg.Thinking)
		}
		return m.openThinkingPicker()
	case "tools":
		var names []string
		reg := tools.Default()
		if m.engine != nil {
			reg = m.engine.Tools
		}
		for _, t := range reg.List() {
			names = append(names, t.Name())
		}
		return note("tools: " + strings.Join(names, ", "))
	case "skills":
		if m.engine == nil || len(m.engine.Skills) == 0 {
			return note("no skills discovered")
		}
		var names []string
		for _, s := range m.engine.Skills {
			names = append(names, s.Name)
		}
		return note("skills: " + strings.Join(names, ", "))
	case "new":
		return m.startNewSession()
	case "compact":
		if m.engine == nil {
			return note("compaction requires a runtime engine")
		}
		eng := m.engine
		hist := m.history
		custom := cmd.Rest
		return m, func() tea.Msg {
			out, summary, err := eng.CompactNow(context.Background(), hist, custom)
			return compactDoneMsg{history: out, summary: summary, err: err}
		}
	case "settings":
		return m.openSettings()
	case "scoped-models":
		return m.openScopedModels()
	case "export":
		if m.engine == nil || m.engine.Opts.Session == nil {
			return note("no session to export")
		}
		dest := strings.TrimSpace(cmd.Rest)
		if strings.HasSuffix(strings.ToLower(dest), ".html") {
			opts := session.HTMLOptions{
				OutputPath: dest,
				ThemeName:  m.cfg.Theme,
			}
			if m.engine != nil {
				opts.Cwd = m.engine.Opts.Cwd
				opts.AgentDir = m.engine.Opts.AgentDir
				opts.SystemPrompt = m.engine.System
				if m.engine.Tools != nil {
					opts.Tools = m.engine.Tools.AITools()
				}
			}
			opts = session.WithBuiltinToolRenderer(opts)
			path, err := session.ExportHTMLWith(m.engine.Opts.Session, opts)
			if err != nil {
				return note("export error: " + err.Error())
			}
			return note("exported html: " + path)
		}
		path, err := session.ExportJSONL(m.engine.Opts.Session, dest)
		if err != nil {
			return note("export error: " + err.Error())
		}
		return note("exported jsonl: " + path)
	case "clone":
		if m.engine == nil || m.engine.Opts.Session == nil {
			return note("no session to clone")
		}
		cwd, _ := os.Getwd()
		child, err := m.engine.Opts.Session.Fork(cwd, m.engine.Opts.AgentDir)
		if err != nil {
			return note("clone error: " + err.Error())
		}
		m.engine.AdoptSession(child)
		m.reloadFromSession()
		return note("cloned session " + child.ID() + "\n" + child.File())
	case "fork":
		if m.engine == nil || m.engine.Opts.Session == nil {
			return note("no session to fork")
		}
		cwd, _ := os.Getwd()
		if cmd.Rest == "" {
			return m.openFork()
		}
		child, text, err := m.engine.Opts.Session.ForkFrom(cmd.Rest, cwd, m.engine.Opts.AgentDir, "before")
		if err != nil {
			return note("fork error: " + err.Error())
		}
		m.engine.AdoptSession(child)
		m.reloadFromSession()
		if text != "" {
			m.editor.SetValue(text)
		}
		return note("forked session " + child.ID() + "\n" + child.File())
	case "tree":
		return m.openTree()
	case "resume":
		return m.handleResumeCommand(cmd.Rest)
	case "import":
		if cmd.Rest == "" {
			return note("usage: /import <path.jsonl>")
		}
		sessionDir := ""
		if m.engine != nil {
			sessionDir = m.engine.Opts.SessionDir
		}
		opened, err := session.Import(cmd.Rest, m.sessionCwd(), configDir(m), sessionDir)
		if err != nil {
			return note("import error: " + err.Error())
		}
		if m.engine != nil {
			m.engine.AdoptSession(opened)
			m.reloadFromSession()
		}
		return note("imported " + opened.ID() + "\n" + opened.File())
	case "name":
		if m.engine == nil || m.engine.Opts.Session == nil {
			return note("no session")
		}
		if cmd.Rest != "" {
			m.engine.Opts.Session.SetName(cmd.Rest)
			_ = session.UpdateHeader(m.engine.Opts.Session.File(), func(h *session.Header) { h.Name = cmd.Rest })
		}
		return note("session name = " + m.engine.Opts.Session.Name())
	case "mcp":
		return m.openMCP()
	case "login":
		return m.startLogin(cmd.Rest)
	case "logout":
		return m.startLogout(cmd.Rest)
	case "trust":
		if cmd.Rest != "" {
			return note("usage: /trust")
		}
		return m.openTrust()
	case "reload":
		if m.engine == nil {
			return note("reload requires a runtime engine")
		}
		reloadErr := m.engine.Reload()
		m.cfg = m.engine.Opts.Config
		if m.keys != nil {
			m.keys.Reload()
		}
		m.attachExtensions()
		applyTrueColor(m.cfg)
		m.loadTheme(m.cfg.Theme)
		msg := "reloaded keybindings, skills, settings, and context files"
		if reloadErr != nil {
			msg += "\n" + reloadErr.Error()
		}
		if lines := m.engine.PromptTemplateWarnings(); len(lines) > 0 {
			msg += "\n" + strings.Join(lines, "\n")
		}
		if lines := m.engine.SkillWarnings(); len(lines) > 0 {
			msg += "\n" + strings.Join(lines, "\n")
		}
		if lines := m.engine.ExtensionWarnings(); len(lines) > 0 {
			msg += "\n" + strings.Join(lines, "\n")
		}
		if len(m.themeErrors) > 0 {
			msg += "\n" + strings.Join(m.themeErrors, "\n")
		}
		follow := m.syncSchemeNotify(m.cfg.Theme)
		noted, _ := note(msg)
		return noted, follow
	case "copy":
		text := lastAssistant(m.history)
		if text == "" {
			return note("no assistant text to copy")
		}
		return m.copyWithNotice(text, "copied last assistant message", copyNoticeTranscript)
	case "share":
		if m.engine == nil || m.engine.Opts.Session == nil {
			return note("no session to share")
		}
		opts := session.ShareOptions{
			Session:      m.engine.Opts.Session,
			ThemeName:    m.cfg.Theme,
			Cwd:          m.engine.Opts.Cwd,
			AgentDir:     m.engine.Opts.AgentDir,
			SystemPrompt: m.engine.System,
			Destination:  m.cfg.ShareDestination(),
		}
		if m.engine.Tools != nil {
			opts.Tools = m.engine.Tools.AITools()
		}
		m.appendMeta("Sharing session...")
		return m, func() tea.Msg {
			res, err := session.Share(opts)
			if err != nil {
				return shareDoneMsg{text: err.Error()}
			}
			return shareDoneMsg{text: res.String()}
		}
	case "bug":
		return m.startBugReport(cmd.Rest)
	case "changelog":
		body := changelog.FullMarkdown()
		m.appendMarkdownMeta("What's New\n\n" + body)
		return m, nil
	case "skill":
		if !m.cfg.SkillCommandsEnabled() {
			return note("skill commands are disabled")
		}
		if m.engine == nil {
			return note("no skills loaded")
		}
		name, args, _ := strings.Cut(cmd.Rest, " ")
		body, ok := skills.ExpandCommand(m.engine.Skills, name, args)
		if !ok {
			return note("unknown skill: " + name)
		}
		return m.startTurn(body, nil)
	case "llama":
		return m.handleLlama(cmd.Rest)
	case "image":
		return m.startImageGen(cmd.Rest)
	case "debug":
		if cmd.Rest == "" {
			return m.finishDebugLog()
		}
		fallthrough
	default:
		if m.engine != nil && m.engine.DispatchCommand(cmd.Name, cmd.Rest) {
			return m, nil
		}
		if m.engine != nil {
			if expanded, ok := prompt.ExpandTemplate("/"+cmd.Name+" "+cmd.Rest, m.engine.Templates); ok {
				return m.startTurn(expanded, nil)
			}
			if m.cfg.SkillCommandsEnabled() {
				if body, ok := skills.ExpandCommand(m.engine.Skills, cmd.Name, cmd.Rest); ok {
					return m.startTurn(body, nil)
				}
			}
		}
		return note("/" + cmd.Name + " is not implemented")
	}
}

func (m Model) startImageGen(prompt string) (tea.Model, tea.Cmd) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		m.appendMeta("usage: /image <prompt>")
		return m, nil
	}
	m.appendMeta("generating image…")
	eng := m.engine
	return m, func() tea.Msg {
		if eng == nil {
			return imageGenMsg{prompt: prompt, err: fmt.Errorf("no session engine")}
		}
		res, _, err := eng.GenerateImages(context.Background(), "", "", prompt)
		return imageGenMsg{prompt: prompt, images: res.Images, err: err}
	}
}

func (m Model) handleImageGen(msg imageGenMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.appendMeta("image error: " + msg.err.Error())
		return m, nil
	}
	m.history = append(m.history,
		ai.Message{Role: ai.RoleUser, Content: msg.prompt},
		ai.Message{Role: ai.RoleAssistant, Content: "generated image", Images: msg.images},
	)
	if m.engine != nil && m.engine.Opts.Session != nil {
		_, _ = m.engine.Opts.Session.AppendMessage("user", map[string]any{"role": "user", "content": msg.prompt})
		blocks := []any{map[string]any{"type": "text", "text": "generated image"}}
		for _, img := range msg.images {
			blocks = append(blocks, map[string]any{"type": "image", "data": img.Data, "mimeType": img.MimeType})
		}
		_, _ = m.engine.Opts.Session.AppendMessage("assistant", map[string]any{"role": "assistant", "content": blocks})
	}
	m.appendAssistant("generated image", msg.images)
	return m, nil
}

// turnCtx is the context of the run that just finished or is still in flight.
// Settle and retry decisions use it so a cancel is visible after the turn ends.
func (m Model) turnCtx() context.Context {
	if m.runCtx != nil {
		return m.runCtx
	}
	return context.Background()
}

// bindRunCancel stores ctx and a cancel func that also records a user abort.
func (m Model) bindRunCancel(ctx context.Context, cancel context.CancelFunc) Model {
	m.runCtx = ctx
	m.cancel = cancel
	if m.engine != nil {
		if wrapped := m.engine.SetRunAbort(cancel); wrapped != nil {
			m.cancel = wrapped
		}
	}
	return m
}

// startCustomTurn runs an extension triggerTurn without painting an empty user line.
func (m Model) startCustomTurn() (tea.Model, tea.Cmd) {
	if m.border.kind == statusBranch {
		m.appendMeta("Cannot submit a prompt while a branch summary is in progress.")
		return m, nil
	}
	if m.border.kind == statusCompact || (m.engine != nil && m.engine.Compacting()) {
		m.appendMeta("Cannot submit a prompt while compaction is in progress.")
		return m, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	m = m.bindRunCancel(ctx, cancel)
	m.running = true
	m.streaming = ""
	m.streamingThinking = ""
	m.streamingActive = false
	if m.engine == nil {
		return m, nil
	}
	m.engine.BeginUserRun()
	m.provider = m.engine.Provider
	hist := append([]ai.Message(nil), m.history...)
	eng := m.engine
	return m, func() tea.Msg {
		return promptReadyMsg{stream: eng.RunPrompt(ctx, hist, "", nil)}
	}
}

func (m Model) startTurn(text string, images []ai.ImageContent) (tea.Model, tea.Cmd) {
	if m.border.kind == statusBranch {
		m.appendMeta("Cannot submit a prompt while a branch summary is in progress.")
		return m, nil
	}
	if m.border.kind == statusCompact || (m.engine != nil && m.engine.Compacting()) {
		m.appendMeta("Cannot submit a prompt while compaction is in progress.")
		return m, nil
	}
	m.editor.AddHistory(text)
	m.editor.Reset()
	if fe, ok := foldUserEntry(text); ok {
		m.transcript = append(m.transcript, fe)
	} else {
		m.appendUser(text)
	}
	text, images = m.preparePromptImages(text, images)
	m.history = append(m.history, ai.Message{Role: ai.RoleUser, Content: text, Images: images})

	ctx, cancel := context.WithCancel(context.Background())
	m = m.bindRunCancel(ctx, cancel)
	m.running = true
	if m.prog != nil {
		m.prog.aborted = false
		m.prog.noteRunStart()
	}
	m.streaming = ""
	m.streamingThinking = ""
	m.streamingActive = false
	if m.engine != nil {
		m.engine.BeginUserRun()
		m.provider = m.engine.Provider
		// history already contains the user turn; RunPrompt appends user again, so pass without last
		hist := m.history[:len(m.history)-1]
		eng := m.engine
		return m, func() tea.Msg {
			return promptReadyMsg{stream: eng.RunPrompt(ctx, hist, text, images)}
		}
	}
	sf, provider := ai.DefaultStreamFn()
	m.provider = provider
	reg := tools.Default()
	exec := agent.ToolFunc(func(ctx context.Context, c agent.ToolCall) (string, bool) {
		return reg.Execute(ctx, c.Name, c.Args)
	})
	reqCtx := ai.Context{Messages: append([]ai.Message(nil), m.history...), Tools: reg.AITools()}
	stream := agent.Run(ctx, sf, reqCtx, exec, agent.Config{Model: m.cfg.ResolvedModel()})
	m.agentEvents = stream.Events()
	return m, waitForAgentEvent(m.agentEvents)
}

func waitForAgentEvent(ch <-chan agent.Event) tea.Cmd {
	return func() tea.Msg {
		if ch == nil {
			return agentClosedMsg{}
		}
		ev, ok := <-ch
		if !ok {
			return agentClosedMsg{}
		}
		return agentEventMsg{ev}
	}
}

func (m *Model) applyAgentEvent(ev agent.Event) tea.Cmd {
	switch ev.Type {
	case agent.EventAgentStart:
		if m.prog != nil {
			m.prog.noteRunStart()
		}

	case agent.EventMessageStart:
		m.streaming = ""
		m.streamingThinking = ""
		m.streamingActive = true

	case agent.EventMessageUpdate:
		if ev.AIEvent != nil && ev.AIEvent.Type == ai.EventTextDelta {
			m.streaming += ev.AIEvent.Delta
		}
		if ev.AIEvent != nil && ev.AIEvent.Type == ai.EventThinkingDelta {
			m.streamingThinking += ev.AIEvent.Delta
		}

	case agent.EventMessageEnd:
		m.streamingActive = false
		m.streaming = ""
		m.streamingThinking = ""
		if m.prog != nil {
			m.prog.noteAssistant(ev.Assistant)
		}
		if ev.Assistant != nil {
			addUsage(&m.usage, ev.Assistant.Usage)
			for _, c := range ev.Assistant.Content {
				if c != nil && c.Type == ai.KindThinking && strings.TrimSpace(c.Thinking) != "" {
					m.appendThinking(c.Thinking)
				}
			}
			if text := ev.Assistant.Text(); text != "" {
				m.appendAssistant(text, nil)
				m.history = append(m.history, ai.Message{Role: ai.RoleAssistant, Content: text})
			}
			m.noteBugHint(ev.Assistant)
			m.noteThinkingDrop(ev.Assistant)
		}

	case agent.EventToolStart:
		ent := entry{
			role:       "tool",
			toolCallID: ev.ToolCallID,
			toolName:   ev.ToolName,
			toolArgs:   ev.Args,
		}
		if m.engine != nil {
			if custom := m.engine.RenderTool("call", ev.ToolName, ev.Args, "", nil); custom != "" {
				ent.kind = entryToolCustom
				ent.raw = custom
				ent.toolCustom = true
			}
		}
		if isShellTool(ev.ToolName) {
			ent.startedAt = m.clock()
			ent.shellLive = true
		}
		m.appendEntry(ent)

	case agent.EventToolUpdate:
		for i, e := range m.transcript {
			if e.toolCallID != ev.ToolCallID || ev.ToolCallID == "" {
				continue
			}
			m.transcript[i].toolOut = ev.Result
			m.transcript[i].partial = true
			break
		}

	case agent.EventToolEnd:
		clearedShell := false
		for i, e := range m.transcript {
			if e.toolCallID != ev.ToolCallID || ev.ToolCallID == "" {
				continue
			}
			if e.partial {
				m.transcript[i].toolOut = ""
				m.transcript[i].partial = false
			}
			if e.shellLive {
				m.transcript[i].shellLive = false
				clearedShell = true
			}
		}
		if clearedShell {
			m.disarmShellTimer()
		}
		m.appendEntry(entry{
			role:     "tool",
			kind:     entryToolResult,
			toolName: ev.ToolName,
			toolOut:  ev.Result,
			isError:  ev.IsError,
		})

	case agent.EventAgentEnd:
		if m.engine != nil {
			m.engine.PersistTurn(ev.Messages, m.retryPrefix)
		}
		m.retryPrefix = 0
		if len(ev.Messages) > 0 {
			m.history = agent.MessagesFromTranscript(ev.Messages)
		}
		if m.engine != nil {
			eng := m.engine
			last := ev.Messages
			turnCtx := m.turnCtx()
			m.streamingActive = false
			return func() tea.Msg {
				hist, again := eng.AfterAgentEnd(turnCtx, last)
				return afterAgentEndMsg{hist: hist, again: again}
			}
		}
		m.running = false
		m.streamingActive = false
		if m.prog != nil {
			m.prog.noteSettle()
		}
		if m.cfg.CacheMissNotices() {
			m.appendCacheMissNotice()
		}
	}
	return nil
}

func (m Model) handleAfterAgentEnd(msg afterAgentEndMsg) (tea.Model, tea.Cmd) {
	m.clearBorder(statusRetry)
	m.clearBorder(statusCompact)
	if msg.again && m.engine != nil {
		m.deliverCompactionToQueues()
		m.history = msg.hist
		m.retryPrefix = len(msg.hist)
		ctx, cancel := context.WithCancel(context.Background())
		m = m.bindRunCancel(ctx, cancel)
		stream := m.engine.Continue(ctx, msg.hist)
		m.agentEvents = stream.Events()
		m.running = true
		m.streamingActive = true
		if m.cfg.CacheMissNotices() {
			m.appendCacheMissNotice()
		}
		return m, waitForAgentEvent(m.agentEvents)
	}
	if m.engine != nil && m.engine.BeforeSettle(m.turnCtx()) {
		m.deliverCompactionToQueues()
		m.history = m.engine.History()
		m.retryPrefix = len(m.history)
		ctx, cancel := context.WithCancel(context.Background())
		m = m.bindRunCancel(ctx, cancel)
		stream := m.engine.Continue(ctx, m.history)
		m.agentEvents = stream.Events()
		m.running = true
		m.streamingActive = true
		if m.cfg.CacheMissNotices() {
			m.appendCacheMissNotice()
		}
		return m, waitForAgentEvent(m.agentEvents)
	}
	m.running = false
	m.streamingActive = false
	m.cancel = nil
	m.runCtx = nil
	if m.prog != nil && len(m.queued) == 0 {
		m.prog.noteSettle()
	}
	if m.cfg.CacheMissNotices() {
		m.appendCacheMissNotice()
	}
	if m.pendingNav != nil {
		nav := *m.pendingNav
		m.pendingNav = nil
		return m.applyTreeNav(nav.target, nav.summarize, nav.custom, nav.replace)
	}
	next, cmd := m.flushCompactionReady()
	flushed := next.(Model)
	if cmd != nil || flushed.running || flushed.bashRunning {
		return flushed, cmd
	}
	m = flushed
	if len(m.queued) > 0 {
		next := m.queued[0]
		m.queued = m.queued[1:]
		return m.startTurn(next.text, next.images)
	}
	return m, nil
}

// deliverCompactionToQueues moves prompts released by compaction onto the
// live steer and follow-up queues before a continued turn drains them.
func (m *Model) deliverCompactionToQueues() {
	if m.engine == nil {
		return
	}
	for _, item := range m.engine.TakeCompactionReady() {
		if item.Follow {
			m.engine.PushFollowImages(item.Text, item.Images)
		} else {
			m.engine.PushSteerImages(item.Text, item.Images)
		}
	}
}

func (m Model) handleCompactDone(msg compactDoneMsg) (tea.Model, tea.Cmd) {
	m.clearBorder(statusCompact)
	// History is applied before the queued prompts are sent, so the new turn
	// sees the compacted transcript. compaction_end can arrive before this
	// message; flushing there would start the turn on the pre-compact history.
	var note string
	if msg.err != nil {
		if errors.Is(msg.err, context.Canceled) || errors.Is(msg.err, compaction.ErrSummarizeAborted) {
			note = "Compaction cancelled"
		} else {
			note = "compact error: " + msg.err.Error()
		}
	} else if msg.summary == "" {
		note = "compaction not needed"
	} else {
		m.history = msg.history
		if fe, ok := foldUserEntry(compaction.SummaryPrefix + msg.summary + compaction.SummarySuffix); ok {
			m.transcript = append(m.transcript, fe)
		}
		note = "compacted history"
	}
	if note != "" {
		m.appendMeta(note)
	}
	return m.flushCompactionReady()
}

func (m *Model) noteThinkingDrop(msg *ai.AssistantMessage) {
	if msg == nil || !m.cfg.CacheMissNotices() {
		return
	}
	if msg.StopReason == ai.StopError || msg.StopReason == ai.StopAborted {
		return
	}
	prev := m.prevDropAssistant
	if prev == nil {
		prev = lastBranchAssistant(m)
	}
	if note := ai.ThinkingDropNotice(msg, prev); note != "" {
		m.appendMeta(note)
	}
	m.prevDropAssistant = msg
}

func lastBranchAssistant(m *Model) *ai.AssistantMessage {
	if m.engine == nil || m.engine.Opts.Session == nil {
		return nil
	}
	entries := session.ContextEntries(m.engine.Opts.Session)
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		if e.Type != "message" && e.Type != "" {
			continue
		}
		var am ai.AssistantMessage
		if json.Unmarshal(e.Message, &am) != nil || am.Role != ai.RoleAssistant {
			continue
		}
		return &am
	}
	return nil
}

func (m *Model) appendCacheMissNotice() {
	if m.engine == nil || m.engine.Opts.Session == nil {
		return
	}
	note := session.LastCacheMissNotice(m.engine.Opts.Session.Entries())
	if note == "" {
		return
	}
	m.appendMeta(note)
}

// View implements tea.Model.
func (m Model) View() string {
	return placeHardwareCursor(m.screenView(), m.cfg.HardwareCursor() && !m.quitting)
}

func (m Model) screenView() string {
	if m.quitting {
		return "bye\n"
	}
	if m.sessionPickerActive() {
		return m.present(m.sessions.view())
	}
	if m.settingsActive() {
		return m.present(m.settings.view())
	}
	if m.llamaActive() {
		return m.present(m.llama.view())
	}
	if m.mcpActive() {
		return m.present(m.mcpView())
	}
	if m.scopedModelsActive() {
		return m.present(m.scoped.view())
	}
	if m.modelPickerActive() {
		return m.present(m.models.view())
	}
	if m.thinkingPickerActive() {
		return m.present(m.thinkingPick.view())
	}
	if m.loginActive() {
		return m.present(m.loginView())
	}
	if m.extUI.active {
		return m.finishView(m.extUIView())
	}
	if s := m.visibleOverlay(); s != nil {
		return m.present(m.extCustomView(s))
	}
	if m.overlay == overlayTree || m.overlay == overlayTreeLabel || m.overlay == overlayTreeSummary || m.overlay == overlayTreeCustom {
		return m.present(m.treeView())
	}
	if m.overlay == overlayFork {
		return m.present(m.forkView())
	}
	if m.overlay == overlayTrust {
		return m.present(m.trustPick.view())
	}
	if m.overlay == overlayBug {
		return m.present(m.bugView())
	}
	if m.overlay == overlayMissingCwd {
		return m.present(m.missingCwdView())
	}

	raw, titles := m.rawChatBody()
	bodyStr, _ := wrapWithTitleHits(raw, titles, m.transcriptWidth())
	dock := m.viewDock()
	if m.altScreen && m.height > 0 {
		return m.withTitle(m.layoutFullscreen(bodyStr, dock))
	}
	return m.withTitle(m.present(bodyStr + dock))
}

func (m Model) viewDock() string {
	var dock strings.Builder
	dock.WriteString(m.widgets("aboveEditor"))
	if q := m.compactionQueueView(); q != "" {
		dock.WriteString(q)
		dock.WriteByte('\n')
	}
	if m.extCustomDock != nil && !m.extCustomDock.hidden {
		dock.WriteString(m.extCustomView(m.extCustomDock))
		dock.WriteString("\n")
	} else {
		dock.WriteString(m.framedEditor())
		dock.WriteString("\n")
	}
	dock.WriteString(m.widgets("belowEditor"))
	if m.complete.active {
		dock.WriteString(m.complete.view())
	}
	if m.copyFlash != "" && !m.copyFlashTree {
		dock.WriteString(m.metaStyle.Render(m.copyFlash))
		dock.WriteByte('\n')
	}
	dock.WriteString(m.footerStyle.Render(m.footerText()))
	return dock.String()
}

func (m Model) rawChatBody() (string, map[int]string) {
	var body strings.Builder
	titles := map[int]string{}
	line := 0
	write := func(s string) {
		body.WriteString(s)
		line += strings.Count(s, "\n")
	}
	if len(m.extHeader) > 0 {
		write(strings.Join(m.extHeader, "\n"))
		write("\n\n")
	}
	if s := m.startupView(); s != "" {
		write(s)
		if !strings.HasSuffix(s, "\n") {
			write("\n")
		}
		write("\n")
	}

	for _, e := range m.transcript {
		if e.foldID != "" {
			titles[line] = e.foldID
			write(m.foldRendered(e))
			write("\n\n")
			continue
		}
		switch e.role {
		case "thinking":
			if m.hideThinking {
				write(m.metaStyle.Render(m.hiddenThinkingText()))
			} else if e.rendered != "" {
				write(e.rendered)
			} else {
				write(m.metaStyle.Render(e.thinking))
			}
		case "tool":
			if e.partial {
				write(m.toolCallLine(e))
				out := e.toolOut
				if e.toolName == "codemode" {
					out = visualTail(out, m.codemodePreviewWidth(), 20)
				} else {
					out = previewTail(out, 20)
				}
				if out = strings.TrimRight(out, "\n"); out != "" {
					write("\n")
					write(m.toolStyle.Render(indent(out)))
				}
				m.writeShellElapsed(write, e)
			} else if e.toolOut != "" {
				style := m.toolStyle
				mark := "→"
				if e.isError {
					style = m.errStyle
					mark = "✗"
				}
				text, imgs := splitToolImages(e.toolOut)
				if text != "" || len(imgs) == 0 {
					write(style.Render(fmt.Sprintf("  %s %s", mark, m.toolResultText(e.toolName, text, m.toolsExpanded))))
				} else {
					write(style.Render("  " + mark))
				}
				for _, img := range imgs {
					write("\n")
					out := m.renderInlineImage(img)
					if strings.HasPrefix(out, "\x1b") {
						write(out)
					} else {
						write(style.Render(out))
					}
				}
			} else {
				write(m.toolCallLine(e))
				m.writeShellElapsed(write, e)
			}
		default:
			write(e.rendered)
		}
		write("\n\n")
	}

	if m.streamingThinking != "" {
		if m.hideThinking {
			write(m.metaStyle.Render(m.hiddenThinkingText()))
		} else {
			write(m.metaStyle.Render(m.streamingThinking))
		}
		write("\n\n")
	}
	if m.streamingActive && m.streaming != "" {
		write(m.streamStyle.Render(transformLatexJoins(transformMermaid(m.streaming, m.mermaidOpts(true)))))
		write("\n\n")
	}
	if wline := m.workingLine(); wline != "" {
		write(m.metaStyle.Render(wline))
		write("\n\n")
	}
	if m.bashRunning {
		write(m.renderBashHeader(m.bashCommand, m.bashExclude))
		if out := strings.TrimRight(previewTail(m.bashLive, 20), "\n"); out != "" {
			write("\n")
			write(indent(out))
		}
		write("\n")
		write(m.metaStyle.Render("…bash (Esc to cancel)"))
		write("\n\n")
	}
	return body.String(), titles
}

type pendingNav struct {
	target    string
	summarize bool
	custom    string
	replace   bool
}

func (m Model) turnBusy() bool {
	return m.running || m.agentEvents != nil
}

func (m *Model) restoreQueuedToEditor() {
	var parts []string
	if m.engine != nil {
		for _, item := range m.engine.TakeCompactionPending() {
			if strings.TrimSpace(item.Text) != "" {
				parts = append(parts, item.Text)
			}
		}
		s, f := m.engine.TakeQueues()
		parts = append(parts, s...)
		parts = append(parts, f...)
	}
	for _, q := range m.queued {
		if strings.TrimSpace(q.text) != "" {
			parts = append(parts, q.text)
		}
	}
	m.queued = nil
	var keep []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			keep = append(keep, p)
		}
	}
	if len(keep) == 0 {
		return
	}
	cur := m.editor.Value()
	if strings.TrimSpace(cur) != "" {
		keep = append(keep, cur)
	}
	m.editor.SetValue(strings.Join(keep, "\n\n"))
}

func osc52(text string) string {
	return "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte(text)) + "\x07"
}

func (m Model) withClip(s string) string {
	if m.clipOSC == "" {
		return s
	}
	return m.clipOSC + s
}

func (m Model) layoutWidth() int {
	w := m.width
	if w <= 0 {
		return 80
	}
	if m.altScreen {
		return w
	}
	return min(w, maxEditorWidth)
}

func (m Model) mermaidWidth() int {
	wrap := m.layoutWidth() - 2
	if wrap < 20 {
		wrap = 20
	}
	return wrap
}

func (m Model) hiddenThinkingText() string {
	if m.thinkingLabel != "" {
		return m.thinkingLabel
	}
	return "Thinking…"
}

func (m Model) workingLine() string {
	if m.workingVisible != nil && !*m.workingVisible {
		return ""
	}
	if m.workingFrames != nil && len(m.workingFrames) == 0 {
		return ""
	}
	if !m.running && (m.workingVisible == nil || !*m.workingVisible) {
		return ""
	}
	if len(m.workingFrames) > 0 {
		iv := m.workingInterval
		if iv <= 0 {
			iv = 120
		}
		idx := int(time.Now().UnixMilli()/int64(iv)) % len(m.workingFrames)
		return m.workingFrames[idx]
	}
	if m.workingMessage != "" {
		return m.workingMessage
	}
	if m.running {
		return "…working (Ctrl+C to interrupt)"
	}
	return ""
}

func (m Model) handleTerminalInput(msg tea.KeyMsg) (bool, Model) {
	if len(m.termHosts) == 0 {
		return false, m
	}
	payload := map[string]any{"key": msg.String(), "paste": msg.Paste}
	if msg.Type == tea.KeyRunes {
		payload["data"] = string(msg.Runes)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	for _, h := range m.termHosts {
		if h == nil {
			continue
		}
		res := h.SendHostEvent(ctx, "terminal.input", payload, true)
		if consume, _ := res["consume"].(bool); consume {
			if s, _ := res["data"].(string); s != "" {
				m.editor.insertPaste(s)
			}
			return true, m
		}
	}
	return false, m
}

func (m Model) mermaidOpts(streaming bool) mermaidOpts {
	return mermaidOpts{mode: m.cfg.MermaidMode(), width: m.mermaidWidth(), streaming: streaming}
}

func (m Model) markdownOSC8() bool {
	return m.termLinks && m.cfg.HyperlinksEnabled(true)
}

func (m Model) renderMarkdown(s string) string {
	if m.engine != nil && !strings.Contains(s, "\x1b") {
		s = m.engine.TransformMarkdown(s, "assistant", false)
	}
	s = indentMarkdownCodeBlocks(s, m.cfg.CodeBlockIndent())
	s = transformMermaid(s, m.mermaidOpts(false))
	s = transformLatexJoins(s)
	var subs map[rune]string
	if m.markdownOSC8() {
		s, subs = placeholderMarkdownLinks(s)
	}
	if m.glam == nil {
		return restoreMarkdownLinks(s, subs)
	}
	out, err := m.glam.Render(s)
	if err != nil {
		return restoreMarkdownLinks(s, subs)
	}
	return strings.TrimRight(restoreMarkdownLinks(out, subs), "\n")
}

// Run starts the interactive TUI. It requires a TTY.
func Run(cfg config.Config) error {
	return RunEngine(context.Background(), cfg, nil, nil)
}

// RunEngine starts the TUI with a preconfigured runtime engine (session, tools, skills).
// startup is sent once the TUI is showing. Pass nil when there is no CLI prompt.
func RunEngine(ctx context.Context, cfg config.Config, eng *runtime.Engine, startup []StartupPrompt) error {
	return runEngine(ctx, cfg, eng, false, startup)
}

// RunEngineResumePicker starts the TUI and opens the session picker (--resume).
// startup waits until a session is adopted. Cancelling the picker drops it.
func RunEngineResumePicker(ctx context.Context, cfg config.Config, eng *runtime.Engine, startup []StartupPrompt) error {
	return runEngine(ctx, cfg, eng, true, startup)
}

func runEngine(ctx context.Context, cfg config.Config, eng *runtime.Engine, openResume bool, startup []StartupPrompt) (err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	statusOn := false
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		fmt.Fprint(os.Stderr, "\x1b[?25h\x1b[0m\x1b[?1049l\n")
		if statusOn {
			fmt.Fprint(os.Stdout, programStatusClearSequence())
		}
		recordTUIPanic(eng, rec)
		err = fmt.Errorf("pigo panicked: %v", rec)
	}()
	m := New(cfg)
	m.engine = eng
	if query, keep := themeNeedsQuery(cfg.Theme, m.theme.Name); query {
		m.termColors = readTerminalColors(os.Stdin, os.Stdout, terminalColorQueryTimeout, keep)
		m.termColorsOK = true
		m.schemeNotify = keep
		m.loadTheme(cfg.Theme)
	}
	if m.imgProto == protoKitty && m.cfg.ShowImages() {
		if w, h, ok := readTerminalCellSize(os.Stdin, os.Stdout, terminalColorQueryTimeout); ok {
			m.cellWidthPx, m.cellHeightPx = w, h
		}
	}
	if eng != nil {
		m.provider = eng.Provider
		m.reloadFromSession()
		m.keys = keys.NewManager(eng.Opts.AgentDir)
		m.loadTheme(cfg.Theme)
		m.refreshGit()
		m.attachExtensions()
		if trust.HasProjectResources(eng.Opts.Cwd) && !eng.Opts.ProjectTrusted {
			m.appendMeta(trust.UntrustedHint)
		}
	}
	m.noteCrash()
	m.applyStartupChangelog()
	m.maybeWarnAnthropicExtraUsage()
	if openResume {
		next, _ := m.openSessionPicker()
		m = next.(Model)
	}
	m.startup = startup
	m.holdStartup = openResume && m.sessionPickerActive() && len(startup) > 0
	drainPendingTTY()
	// PIGO_PROGRAM_STATUS only. PI_PROGRAM_STATUS is not an alias.
	statusOn = readProgramStatus(os.Stdin, os.Stdout, terminalColorQueryTimeout, os.Getenv("PIGO_PROGRAM_STATUS"))
	if m.prog != nil {
		m.prog.setEnabled(statusOn)
		m.statusSeq = m.prog.takePending()
	}
	drainPendingTTY()
	var opts []tea.ProgramOption
	if useAltScreen(m.cfg) {
		opts = append(opts, tea.WithAltScreen())
		m.altScreen = true
	}
	if useMouseTracking(m.cfg) {
		opts = append(opts, tea.WithMouseCellMotion())
	}
	opts = append(opts, tea.WithInput(programInput()), tea.WithOutput(newHardwareCursorWriter(os.Stdout)), tea.WithContext(ctx), tea.WithoutSignalHandler())
	p := tea.NewProgram(m, opts...)
	if m.extHub != nil {
		m.extHub.send = func(msg tea.Msg) { p.Send(msg) }
	}
	if eng != nil {
		eng.SetKick(func(user string, images []ai.ImageContent) {
			p.Send(extKickMsg{user: user, images: images})
		})
		eng.SetOnSessionEvent(func(v any) {
			ev, ok := v.(map[string]any)
			if !ok || ev == nil {
				return
			}
			cp := make(map[string]any, len(ev))
			for k, val := range ev {
				cp[k] = val
			}
			p.Send(sessionEventMsg(cp))
		})
	}
	final, err := p.Run()
	if fm, ok := final.(Model); ok {
		if fm.cancel != nil {
			fm.cancel()
		}
		if fm.agentEvents != nil {
			drained := make(chan struct{})
			go func() {
				defer close(drained)
				for range fm.agentEvents {
				}
			}()
			select {
			case <-drained:
			case <-time.After(5 * time.Second):
			}
		}
	}
	if statusOn {
		fmt.Fprint(os.Stdout, programStatusClearSequence())
	}
	if errors.Is(err, tea.ErrProgramPanic) {
		recordCaughtPanic(eng, err)
	}
	if err != nil {
		if errors.Is(err, tea.ErrProgramKilled) || errors.Is(err, context.Canceled) {
			return nil
		}
		return err
	}
	if fm, ok := final.(Model); ok && fm.altScreen {
		if text := fullscreenExitText(fm); text != "" {
			fmt.Print(text)
			if !strings.HasSuffix(text, "\n") {
				fmt.Println()
			}
		}
	}
	return nil
}

func useAltScreen(cfg config.Config) bool {
	return cfg.TuiMode() == "fullscreen"
}

// useMouseTracking is true only in fullscreen, so regular mode keeps native
// terminal selection and copy/paste.
func useMouseTracking(cfg config.Config) bool {
	return useAltScreen(cfg)
}

func tuiModeScreenCmd(fullscreen bool) tea.Cmd {
	if fullscreen {
		return tea.Sequence(tea.EnterAltScreen, tea.EnableMouseCellMotion)
	}
	return tea.Sequence(tea.DisableMouse, tea.ExitAltScreen)
}

func fullscreenExitText(m Model) string {
	if m.cfg.FullscreenExit() == "resume-hint" {
		if m.engine != nil && m.engine.Opts.Session != nil {
			s := m.engine.Opts.Session
			return fmt.Sprintf("session %s\n%s\n", s.ID(), s.File())
		}
		return "pigo session ended\n"
	}
	var b strings.Builder
	for _, e := range m.transcript {
		if e.rendered == "" {
			continue
		}
		b.WriteString(e.rendered)
		b.WriteString("\n\n")
	}
	return strings.TrimRight(b.String(), "\n") + "\n"
}

func (m *Model) applyStartupChangelog() {
	if len(m.history) > 0 {
		return
	}
	dir := config.DefaultConfigDir()
	if m.engine != nil {
		dir = m.engine.Opts.AgentDir
	}
	notice := changelog.StartupNotice(&m.cfg, dir)
	if notice == "" {
		return
	}
	m.appendMarkdownMeta(notice)
}

func (m Model) keyIs(msg tea.KeyMsg, action string) bool {
	if m.keys == nil {
		return false
	}
	return m.keys.Matches(msg.String(), action)
}

func (m Model) handleClear() (tea.Model, tea.Cmd) {
	now := time.Now()
	if !m.lastClear.IsZero() && now.Sub(m.lastClear) < 500*time.Millisecond {
		if m.cancel != nil {
			m.cancel()
		}
		m.quitting = true
		return m, tea.Quit
	}
	m.lastClear = now
	m.editor.Reset()
	m.complete.hide()
	return m, nil
}

func (m Model) handleLlama(rest string) (tea.Model, tea.Cmd) {
	note := func(s string) (tea.Model, tea.Cmd) {
		m.appendMeta(s)
		return m, nil
	}
	args := strings.Fields(rest)
	if len(args) > 0 && args[0] == "search" {
		if len(args) < 2 {
			return note("usage: /llama search <query>")
		}
		query := strings.Join(args[1:], " ")
		m.appendMeta("searching Hugging Face for " + query + "...")
		return m, func() tea.Msg {
			found, err := llama.SearchHuggingFace(context.Background(), query, llama.FindHuggingFaceToken(), "")
			if err != nil {
				return llamaDoneMsg{text: err.Error()}
			}
			return llamaDoneMsg{text: llama.FormatSearch(found)}
		}
	}
	url := strings.TrimSpace(os.Getenv("LLAMA_BASE_URL"))
	key := strings.TrimSpace(os.Getenv("LLAMA_API_KEY"))
	if m.engine != nil {
		if p, ok := auth.Lookup(llama.ProviderID); ok {
			if res, err := auth.Resolve(context.Background(), auth.Open(m.engine.Opts.AgentDir), p, auth.ResolveOpts{}); err == nil && res != nil {
				if u := strings.TrimSpace(res.Env["LLAMA_BASE_URL"]); u != "" {
					url = u
				}
				if res.Auth.APIKey != "" && res.Auth.APIKey != "local" {
					key = res.Auth.APIKey
				}
			}
		}
	}
	if len(args) == 0 {
		return m.openLlamaManager()
	}
	c, err := llama.NewClient(url, key)
	if err != nil {
		return note(err.Error())
	}
	run := func(pending, done string, fn func() error) (tea.Model, tea.Cmd) {
		m.appendMeta(pending)
		return m, func() tea.Msg {
			if err := fn(); err != nil {
				return llamaDoneMsg{text: err.Error()}
			}
			_ = models.ApplyLlamaCatalog(c, nil)
			return llamaDoneMsg{text: done}
		}
	}
	switch args[0] {
	case "load":
		if len(args) < 2 {
			return note("usage: /llama load <model>")
		}
		id := args[1]
		return run("loading "+id+"...", "loaded "+id, func() error {
			_, err := c.LoadAndWait(context.Background(), id)
			return err
		})
	case "unload":
		if len(args) < 2 {
			return note("usage: /llama unload <model>")
		}
		id := args[1]
		return run("unloading "+id+"...", "unloaded "+id, func() error {
			return c.UnloadAndWait(context.Background(), id)
		})
	case "download":
		if len(args) < 2 {
			return note("usage: /llama download <model>")
		}
		id := args[1]
		return run("downloading "+id+"...", "downloaded "+id, func() error {
			_, err := c.DownloadAndWait(context.Background(), id)
			return err
		})
	default:
		return note("usage: /llama | /llama search <query> | /llama load <model> | /llama unload <model> | /llama download <model>")
	}
}

func lastAssistant(msgs []ai.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == ai.RoleAssistant {
			return msgs[i].Text()
		}
	}
	return ""
}

func indent(s string) string {
	lines := strings.Split(s, "\n")
	for i, ln := range lines {
		lines[i] = "  " + ln
	}
	return strings.Join(lines, "\n")
}

func previewTail(s string, n int) string {
	s = strings.TrimRight(s, "\n")
	if s == "" || n <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " …"
	}
	s = truncateDisplay(s, 200, " …")
	if s == "" {
		return "(no output)"
	}
	return s
}

const collapsedArgsChars = 100

// formatToolCallWithArgs renders a tool that has no custom renderer.
// Collapsed arguments are key=json pairs on the title line, cut to
// collapsedArgsChars. Expanded, each argument is a key: value line.
func formatToolCallWithArgs(title string, args map[string]any, expanded bool) string {
	if len(args) == 0 {
		return title
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if expanded {
		lines := make([]string, 0, len(keys)+1)
		lines = append(lines, title)
		for _, k := range keys {
			lines = append(lines, expandedArg(k, args[k]))
		}
		return strings.Join(lines, "\n")
	}
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + jsonText(args[k], false)
	}
	return title + " " + truncateRunes(strings.Join(parts, " "), collapsedArgsChars, "...")
}

func (m Model) toolCallLine(e entry) string {
	if e.toolCustom {
		return e.rendered
	}
	text := formatToolCallWithArgs("⚙ "+mcp.DisplayTitle(e.toolName), e.toolArgs, m.toolsExpanded)
	if p, ok := e.toolArgs["path"].(string); ok && p != "" && strings.Contains(text, p) {
		text = strings.Replace(text, p, m.linkPath(p, p), 1)
	}
	return m.toolStyle.Render(text)
}

func expandedArg(key string, value any) string {
	text := argText(value)
	text = strings.ReplaceAll(text, "\t", "   ")
	text = strings.ReplaceAll(text, "\r", "")
	text = strings.ReplaceAll(text, "\n", "\n    ")
	return "  " + key + ": " + text
}

func argText(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return jsonText(value, true)
}

func jsonText(value any, indent bool) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(value); err != nil {
		return fmt.Sprint(value)
	}
	return strings.TrimRight(b.String(), "\n")
}

func truncateRunes(s string, n int, tail string) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	keep := n - len([]rune(tail))
	if keep < 0 {
		keep = 0
	}
	return string(r[:keep]) + tail
}
