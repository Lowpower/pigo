package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/bugreport"
	"github.com/Lowpower/pigo/internal/cachewarm"
	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/compaction"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/llama"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/pkgmgr"
	"github.com/Lowpower/pigo/internal/prompt"
	"github.com/Lowpower/pigo/internal/sandbox"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/shell"
	"github.com/Lowpower/pigo/internal/skills"
	"github.com/Lowpower/pigo/internal/slash"
	"github.com/Lowpower/pigo/internal/telemetry"
	"github.com/Lowpower/pigo/internal/tools"
	"github.com/Lowpower/pigo/internal/trust"
)

// Options is the shared engine used by TUI, print, json, and rpc modes.
type Options struct {
	Config         config.Config
	UserConfig     *config.Config // user ~/.pigo/agent settings; Config is the trusted overlay
	Cwd            string
	AgentDir       string
	Session        *session.Manager // nil when --no-session
	SystemPrompt   string
	AppendSystem   []string
	NoContextFiles bool
	NoSkills       bool
	SkillPaths     []string
	NoTools        bool
	NoBuiltinTools bool
	NoMCP          bool
	ToolAllow      []string
	ToolDeny       []string
	Extensions     []string // argv[0] of each extension binary (CLI -e plus discovered)
	CLIExtensions  []string // explicit -e; kept across --no-extensions and /reload
	NoExtensions   bool     // skip auto-discovery and built-in extensions; CLI -e still loads
	ProjectTrusted bool
	// ResolveTrust decides project trust inside New, before project resources load.
	// Callers that already set ProjectTrusted leave this false.
	ResolveTrust bool
	// TrustPrompt asks when startup still has no decision. Nil stays untrusted on ask.
	TrustPrompt TrustPromptFunc
	// TrustOverride is the CLI --approve / --no-approve choice, when set.
	TrustOverride *bool
	// TrustDefault is defaultProjectTrust (ask, always, never) for later cwd changes.
	TrustDefault  string
	ContextWindow int
	NoPromptTpls  bool
	PromptPaths   []string
	ThemePaths    []string // --theme files or directories
	NoThemes      bool     // --no-themes: skip agentDir/cwd discovery
	Models        []string // --models cycling list
	CLIProvider   string
	CLIModel      string
	CLIThinking   string
	// Continuing is -c / -r. A scoped list does not choose the startup model.
	Continuing     bool
	CatalogBaseURL string
	Offline        bool
	SessionDir     string
	UnknownFlags   []ext.UnknownFlag
	// BuiltinFlags are CLI flag names this process already recognizes.
	// An extension flag with one of these names warns once; unknown flags stay claimable.
	BuiltinFlags []string
	InputSource  string
}

// Engine is a configured agent runner.
type Engine struct {
	Opts     Options
	Stream   ai.StreamFn
	Provider string
	Tools    *tools.Registry
	Hosts    []*ext.Host
	bugExts  []bugreport.Extension
	// builtinExts are the built-in extensions loaded for this session.
	// Their path is the name builtin:<name>, not a filesystem path.
	builtinExts []pkgmgr.Resource
	// disableLlama hides the llama.cpp provider when builtin:llama.cpp is off.
	disableLlama bool
	Skills       []skills.Skill
	Templates    []prompt.Template
	ThemeFiles   []string // enabled theme files from pkgmgr.Resolve; CLI --theme stays on Opts.ThemePaths
	// promptTemplateWarnings are the latest prompt-template load warnings.
	promptTemplateWarnings []string
	// skillWarnings are the latest skill-load warnings.
	skillWarnings []string
	// modelWarnings are startup model warnings without a "Warning:" prefix.
	// They cover ambiguous --models / enabledModels patterns, a saved model
	// whose provider never registered, and a saved id that left the catalog.
	modelWarnings []string
	// extLoadWarnings are extension spawn failures and built-in tool or flag overrides.
	extLoadWarnings []string
	// extCommandWarnings are built-in slash-command overrides from the latest rebuild.
	extCommandWarnings []string
	Scoped             []models.Spec
	System             string

	Steering  func() []ai.Message
	FollowUp  func() []ai.Message
	persisted int
	// contextGen increases when a boundary appends session entries that change
	// the next provider transcript. appliedGen is the generation already folded
	// into the in-memory transcript.
	contextGen int
	appliedGen int

	mu         sync.Mutex
	steer      []ai.Message
	follow     []ai.Message
	compacting bool
	// compactionQueue holds prompts typed while compaction is running, in
	// submission order. finishCompaction moves them before compacting becomes
	// false: into steer/follow when a turn is in flight, otherwise into
	// compactionReady for the TUI to send.
	compactionQueue []CompactionMessage
	compactionReady []CompactionMessage
	// activeToolNames is the session whitelist. nil means the default
	// model-visible set, not every registered name.
	activeToolNames []string
	loadedDeferred  map[string]bool
	// pendingTools are mcp names from the session that were not registered
	// yet. The next prompt waits for their servers, then keeps or drops them.
	pendingTools   []string
	turnNarrow     bool
	turnNames      []string
	turnGuidelines string
	nested         map[string]*nestedScope
	resultMeta     map[string]agent.ResultMeta
	toolEmit       func(agent.Event) bool
	addedByCall    map[string][]string

	onSessionEvent       func(any)
	pendingSessionEvents []any
	sessionEventMu       sync.Mutex
	uiHandler            uiHandlerFunc

	toolRunner tools.Runner
	// scriptStore keeps codemode store()/load() values for this session.
	scriptStore *codescript.Store

	// BeforeTree / AfterTree are optional NavigateTree hooks (#15 will wire extensions).
	BeforeTree func(session.TreePrep) session.TreeHookResult
	AfterTree  func(oldLeaf, newLeaf string)

	retryMu       sync.Mutex
	retryCancel   context.CancelFunc
	retryAttempt  int
	compactCancel context.CancelFunc

	extCommands        []extCommand
	extProviderIDs     map[string]bool
	providerBackup     map[string]providerBackup
	extStreams         map[string]ai.StreamFn
	virtuals           map[string]virtualModel
	routeStates        map[string]map[string]any
	pendingRouteReason string
	pendingFailed      *ai.AssistantMessage
	routerOn           bool
	baseStream         ai.StreamFn
	// boundTransport is the transport string captured by the current provider stream.
	boundTransport    string
	stopAfterTools    bool
	overflowAttempted bool
	// preambleAnchor is the built preamble last compared against the session.
	// While it is unchanged, a forced preamble in the session stays in place.
	preambleAnchor string
	sawPreamble    bool

	mcp   *mcp.Manager
	mcpMu sync.RWMutex
	// pendingNS holds namespaces whose tools are still coming, for this session.
	pendingMu      sync.Mutex
	pendingNS      map[string]*pendingEntry
	pendingLast    map[string]pendingOutcome
	pendingEpoch   uint64
	pendingEpochCh chan struct{}
	// projectTrust is the startup decision. /trust reads it for session-only status.
	projectTrust   ProjectTrustInfo
	mcpNames       map[string]bool
	mcpInfos       map[string]ext.ToolInfo
	mcpNoted       map[string]bool
	mcpSectionText string
	mcpEventNames  []string

	busy     bool
	runAbort context.CancelFunc
	// runActive is set for the whole user-level run, including before_agent_start,
	// and cleared once the run settles. runAbortRequested records an abort that
	// arrived while the run was active. agent_settled uses that flag, not stopReason.
	runActive         bool
	runAbortRequested bool
	// runStarting is the window before the agent loop exists. abortRequested
	// remembers an abort from that window so the loop stops itself.
	runStarting    bool
	abortRequested bool
	customTrigger  *customRun
	skipPersist    []string
	kickFn         func(user string, images []ai.ImageContent)
	wantShutdown   bool
	rpcWake        chan struct{}
	nextTurn       []ai.Message
	msgRenderers   map[string]*ext.Host
	entryRender    map[string]*ext.Host
	toolRender     map[string]*ext.Host
	mdTransforms   []*ext.Host
	autoComplete   []autoCompleteReg

	warmer     *cachewarm.Warmer
	warmReq    []ai.Message
	warmKey    string
	warmTokens int

	closeOnce       sync.Once
	shutdownOnce    sync.Once
	sessionExitOnce sync.Once
}

type autoCompleteReg struct {
	host     *ext.Host
	triggers []string
}

// New applies auth, discovers skills, loads tools/extensions, and builds the prompt.
func New(ctx context.Context, opts Options) (*Engine, error) {
	if err := config.ValidateToolList(opts.ToolAllow); err != nil {
		return nil, err
	}
	if opts.Cwd == "" {
		opts.Cwd, _ = os.Getwd()
	}
	if opts.AgentDir == "" {
		opts.AgentDir = config.DefaultConfigDir()
	}
	auth.ApplyEnv(opts.AgentDir)
	offline := opts.Offline || os.Getenv("PIGO_OFFLINE") != ""
	if len(opts.CLIExtensions) == 0 && len(opts.Extensions) > 0 {
		opts.CLIExtensions = opts.Extensions
	}
	if opts.ResolveTrust {
		opts.ProjectTrusted = false
		sandbox.SetProjectTrusted(false)
		applyConfiguredProxy(opts.Config.HTTPProxy)
		shell.SetPath(opts.Config.ShellPath)
	}
	rs := resolvePackageResources(ctx, opts)
	builtins, err := pkgmgr.ApplyBuiltinFlags(rs, opts.NoExtensions, opts.NoTools, opts.CLIExtensions)
	if err != nil {
		return nil, err
	}
	llamaOn := builtinLoaded(builtins, "llama.cpp")
	if err := models.PrepareSessionCatalog(opts.AgentDir, opts.CatalogBaseURL, offline, llamaOn); err != nil {
		return nil, fmt.Errorf("models.json: %w", err)
	}
	auth.RegisterUserJSON()
	models.SetThinkingBudgets(opts.Config.ThinkingBudgets)
	ai.SetHTTPIdleTimeout(opts.Config.StreamIdleTimeout())
	ai.SetWebSocketConnectTimeout(opts.Config.WebSocketConnectTimeout())

	store := auth.Open(opts.AgentDir)
	patterns := opts.Models
	if len(patterns) == 0 {
		if opts.UserConfig != nil {
			patterns = opts.UserConfig.EnabledModels
		} else {
			patterns = opts.Config.EnabledModels
		}
	}
	avail := models.Available(auth.AuthenticatedIDs(store))
	if len(avail) == 0 {
		avail = models.Catalog()
	}
	if !llamaOn {
		avail = dropProviderModels(avail, llama.ProviderID)
	}
	scoped := models.ResolvePatternsIn(patterns, avail)
	e := &Engine{
		Opts:          opts,
		Scoped:        scoped,
		modelWarnings: models.AmbiguousExactPatterns(patterns, avail),
		builtinExts:   builtins,
		disableLlama:  !llamaOn,
	}
	e.syncToolRunner()
	reg := e.builtinRegistry()
	if opts.NoTools || opts.NoBuiltinTools {
		reg = tools.NewRegistry()
	}

	extSpecs, err := collectExtensionSpecs(ctx, opts, rs)
	if err != nil {
		return nil, err
	}
	opts.Extensions = extSpecs
	e.Opts = opts

	var hosts []*ext.Host
	var extWarn []string
	if !opts.NoTools {
		hosts, reg, extWarn = spawnExtensions(ctx, extSpecs, reg, opts.UnknownFlags, opts.BuiltinFlags)
	}
	if opts.ResolveTrust {
		var trustErr error
		rs, hosts, reg, extWarn, trustErr = e.finishStartupTrust(ctx, rs, extSpecs, hosts, reg, extWarn)
		if trustErr != nil {
			for _, h := range hosts {
				if h != nil {
					_ = h.Close()
				}
			}
			return nil, trustErr
		}
		extSpecs = e.Opts.Extensions
		opts = e.Opts
	}

	sk, skillDiags := loadSkills(opts, rs)
	tpls, promptDiags := loadTemplates(opts, rs)
	themeFiles := loadThemeFiles(opts, rs)

	e.Tools = reg
	e.Hosts = hosts
	e.installActiveTools(e.selectedActiveNames())
	e.Skills = sk
	sys := e.promptSections().Render()

	kept, omitWarn := omitReplacedBuiltins(e.builtinExts, hosts)
	e.builtinExts = kept
	extWarn = append(extWarn, omitWarn...)
	e.setExtLoadWarnings(extWarn)
	e.setBugExtensions(hostPaths(hosts), extSpecs, rs)
	e.Templates = tpls
	e.skillWarnings = skills.FormatWarnings(skillDiags)
	e.promptTemplateWarnings = prompt.FormatWarnings(promptDiags)
	e.ThemeFiles = themeFiles
	e.System = sys
	e.Steering = e.drainSteer
	e.FollowUp = e.drainFollow
	e.applyProviders()
	e.resolveInitialModel()
	e.rebuildCommands()
	if !e.Opts.ResolveTrust {
		e.applyProjectTrust(ctx)
	}
	e.bindExtensionHooks()
	e.startMCP(ctx)
	e.wireTelemetry()
	if fn := e.bindStream(e.Provider); fn != nil {
		e.Stream = fn
	} else if e.Stream != nil {
		e.Stream = e.gatedStream(e.Stream)
	}
	if opts.Config.BlockImages() && e.Stream != nil {
		inner := e.Stream
		e.Stream = func(ctx context.Context, req ai.Context, opt ai.Options) (*ai.EventStream, error) {
			req.Messages = ai.BlockImages(req.Messages)
			return inner(ctx, req, opt)
		}
	}
	e.applyVirtualModels()
	e.wrapVirtualRoute()
	e.restoreSessionSelection()
	e.DispatchEvent(ctx, "session_start", map[string]any{
		"sessionId": e.sessionID(),
		"cwd":       e.Opts.Cwd,
		"reason":    "startup",
	})
	e.warmer = e.newCacheWarmer()
	e.extendResourcesFromExtensions(ctx, "startup")
	e.applySessionToolPolicy(e.Opts.Session)
	if e.Opts.Session == nil || !session.ReplaySystem(e.Opts.Session.GetBranch("")).Declared {
		e.rebuildSystemPrompt()
	}
	return e, nil
}

// resolveInitialModel picks the session model after extension providers and
// their credentials are registered. A saved provider that never registered,
// or a saved model id that left the catalog, falls back to the next
// authenticated model, with one warning.
func (e *Engine) resolveInitialModel() {
	opts := e.Opts
	savedProvider := opts.Config.ResolvedProvider()
	savedModel := opts.Config.ResolvedModel()
	authed := auth.AuthenticatedIDs(auth.Open(opts.AgentDir))
	authSet := map[string]bool{}
	for _, id := range authed {
		authSet[id] = true
	}
	_, savedFound := models.Lookup(savedProvider, savedModel)
	_, registered := models.LookupProvider(savedProvider)
	llamaBlocked := e.disableLlama && savedProvider == llama.ProviderID
	if llamaBlocked {
		registered = false
	}
	restores := e.sessionHasModelSelection()
	useScoped := opts.CLIProvider == "" && !opts.Continuing && !restores && len(e.Scoped) > 0
	var picked models.Model
	scopedThinking := ""
	if useScoped {
		picked = e.Scoped[0].Model
		scopedThinking = e.Scoped[0].Thinking
	} else {
		picked = models.PickInitial(models.PickOpts{
			CLIProvider:   opts.CLIProvider,
			CLIModel:      opts.CLIModel,
			SavedProvider: savedProvider,
			SavedModel:    savedModel,
			Authenticated: authed,
		})
	}
	savedMissing := savedProvider != "" && opts.CLIProvider == "" && !useScoped && !registered
	// A removed id is warned only when that fallback stays the startup model.
	// Continue, resume, and a session selection replace it afterwards.
	catalogMiss := savedProvider != "" && savedModel != "" && opts.CLIProvider == "" && !useScoped && registered && authSet[savedProvider] && !savedFound && !restores

	provider := picked.Provider
	modelID := picked.ID
	if e.disableLlama && provider == llama.ProviderID {
		provider = ""
		modelID = ""
	}
	if provider == "" {
		if savedMissing || savedProvider == "" || catalogMiss {
			provider = "anthropic"
			modelID = models.DefaultID("anthropic")
		} else {
			provider = savedProvider
			modelID = savedModel
		}
	}
	if savedMissing && !llamaBlocked {
		e.modelWarnings = append(e.modelWarnings, savedModelUnavailableWarning(savedProvider, savedModel, provider, modelID, opts))
	}
	if catalogMiss {
		e.modelWarnings = append(e.modelWarnings, savedModelRemovedWarning(savedProvider, savedModel, provider, modelID))
	}
	if e.disableLlama && provider != llama.ProviderID && (llamaBlocked || opts.CLIProvider == llama.ProviderID) {
		e.modelWarnings = append(e.modelWarnings, llamaDisabledWarning(provider, modelID))
	}
	if provider != "" && (picked.Provider != "" || savedMissing || catalogMiss) {
		e.Opts.Config.Provider = provider
		e.Opts.Config.DefaultProvider = provider
	}
	if modelID != "" && (picked.ID != "" || savedMissing || catalogMiss) {
		e.Opts.Config.Model = modelID
		e.Opts.Config.DefaultModel = modelID
	}
	if opts.CLIThinking == "" {
		if useScoped && scopedThinking != "" {
			e.Opts.Config.Thinking = scopedThinking
		} else if lvl := e.Opts.Config.ModelThinkingLevel(provider, e.Opts.Config.ResolvedModel()); lvl != "" {
			e.Opts.Config.Thinking = lvl
		}
	}
	if e.Opts.Config.Thinking == "" {
		e.Opts.Config.Thinking = "medium"
	}
	sf := boundStream(opts.AgentDir, provider, e.Opts.Config.Transport)
	if sf == nil {
		sf, _ = ai.DefaultStreamFn()
	}
	e.Stream = ai.WrapProviderRetry(sf, ai.ProviderRetry{
		Timeout:    e.Opts.Config.ProviderRetryTimeout(),
		MaxRetries: e.Opts.Config.ProviderRetryMaxRetries(),
		MaxDelay:   e.Opts.Config.ProviderRetryMaxDelay(),
	})
	e.Provider = provider
}

// sessionHasModelSelection reports a branch model that restoreSessionSelection
// will apply after this pick. Scoped startup must not run ahead of it.
func (e *Engine) sessionHasModelSelection() bool {
	if e == nil || e.Opts.Session == nil {
		return false
	}
	_, _, ok := session.BranchSelection(e.Opts.Session.GetBranch(""), nil)
	return ok
}

func savedModelRemovedWarning(savedProvider, savedModel, fallbackProvider, fallbackModel string) string {
	saved := savedProvider
	if savedModel != "" {
		saved += "/" + savedModel
	}
	using := fallbackProvider
	if fallbackModel != "" {
		using += "/" + fallbackModel
	}
	return fmt.Sprintf("saved model %s is unavailable because it is no longer in the catalog. Using %s.", saved, using)
}

func savedModelUnavailableWarning(savedProvider, savedModel, fallbackProvider, fallbackModel string, opts Options) string {
	reason := "no loaded extension registered it"
	if opts.NoExtensions || opts.NoTools {
		reason = "extensions not loaded"
	}
	saved := savedProvider
	if savedModel != "" {
		saved += "/" + savedModel
	}
	using := fallbackProvider
	if fallbackModel != "" {
		using += "/" + fallbackModel
	}
	return fmt.Sprintf("saved model %s is unavailable because its provider was not registered (%s). Using %s.", saved, reason, using)
}

func llamaDisabledWarning(usingProvider, usingModel string) string {
	using := usingProvider
	if usingModel != "" {
		using += "/" + usingModel
	}
	return fmt.Sprintf("builtin:llama.cpp is not loaded. Using %s.", using)
}

func omitReplacedBuiltins(builtins []pkgmgr.Resource, hosts []*ext.Host) ([]pkgmgr.Resource, []string) {
	type claim struct {
		kind string
		raw  string
		path string
	}
	taken := map[string]claim{}
	remember := func(kind, raw, path string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		key := kind + ":" + raw
		if _, ok := taken[key]; ok {
			return
		}
		taken[key] = claim{kind: kind, raw: raw, path: path}
	}
	for _, h := range hosts {
		if h == nil {
			continue
		}
		for _, t := range h.Tools() {
			remember("tool", t.Name, h.Name())
		}
		for _, c := range h.Commands() {
			remember("command", c.Name, h.Name())
		}
		for _, f := range h.Flags() {
			remember("flag", f.Name, h.Name())
		}
	}
	kept := make([]pkgmgr.Resource, 0, len(builtins))
	var warnings []string
	for _, b := range builtins {
		name := pkgmgr.BuiltinName(b.Path)
		tools, commands, flags := pkgmgr.ReplaceableSurface(name)
		var hit claim
		found := false
		for _, n := range tools {
			if c, ok := taken["tool:"+n]; ok {
				hit, found = c, true
				break
			}
		}
		if !found {
			for _, n := range commands {
				if c, ok := taken["command:"+n]; ok {
					hit, found = c, true
					break
				}
			}
		}
		if !found {
			for _, n := range flags {
				if c, ok := taken["flag:"+n]; ok {
					hit, found = c, true
					break
				}
			}
		}
		if !found {
			kept = append(kept, b)
			continue
		}
		registered := hit.raw
		switch hit.kind {
		case "command":
			registered = "/" + hit.raw
		case "flag":
			registered = "--" + hit.raw
		}
		warnings = append(warnings, fmt.Sprintf("Warning: Extension %s registers %s `%s`, so built-in extension `%s` was not loaded. To use `%s`, run `pigo config` and make sure it is enabled under Built-in extensions, then disable or remove the existing extension. We recommend only having one or the other loaded at a time.", hit.path, hit.kind, registered, name, name))
	}
	return kept, warnings
}

func builtinLoaded(list []pkgmgr.Resource, name string) bool {
	path := pkgmgr.BuiltinPath(name)
	for _, r := range list {
		if r.Path == path {
			return true
		}
	}
	return false
}

func dropProviderModels(list []models.Model, provider string) []models.Model {
	out := make([]models.Model, 0, len(list))
	for _, m := range list {
		if m.Provider == provider {
			continue
		}
		out = append(out, m)
	}
	return out
}

func (e *Engine) sessionModels(list []models.Model) []models.Model {
	if e == nil || !e.disableLlama {
		return list
	}
	return dropProviderModels(list, llama.ProviderID)
}

func spawnExtensions(ctx context.Context, specs []string, reg *tools.Registry, unknown []ext.UnknownFlag, builtinFlags []string) ([]*ext.Host, *tools.Registry, []string) {
	if reg == nil {
		reg = tools.NewRegistry()
	}
	builtinTools := map[string]bool{}
	for _, t := range reg.List() {
		builtinTools[t.Name()] = true
	}
	knownFlags := map[string]bool{}
	for _, name := range builtinFlags {
		knownFlags[name] = true
	}
	var hosts []*ext.Host
	var warnings []string
	warnedTool := map[string]bool{}
	warnedFlag := map[string]bool{}
	for _, spec := range specs {
		argv := strings.Fields(spec)
		if len(argv) == 0 {
			continue
		}
		h, err := ext.Spawn(ctx, argv[0], argv, ext.Options{
			UnknownFlags: unknown,
			Notify: func(level, text string) {
				fmt.Fprintf(os.Stderr, "pigo [%s] %s\n", level, text)
			},
		})
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("Warning: extension %q: %s", spec, err.Error()))
			continue
		}
		hosts = append(hosts, h)
		for _, t := range h.ToolInfos() {
			if builtinTools[t.Name] && !warnedTool[t.Name] {
				warnings = append(warnings, fmt.Sprintf("Warning: extension %q overrides built-in tool %q", h.Name(), t.Name))
				warnedTool[t.Name] = true
			}
			reg = replaceTool(reg, wrapExt(h, t))
		}
		for _, f := range h.Flags() {
			if knownFlags[f.Name] && !warnedFlag[f.Name] {
				warnings = append(warnings, fmt.Sprintf("Warning: extension %q overrides built-in flag %q", h.Name(), f.Name))
				warnedFlag[f.Name] = true
			}
		}
	}
	return hosts, reg, warnings
}

// replaceTool registers tool, replacing an existing name in place so a later
// extension does not restore the previous implementation.
func replaceTool(reg *tools.Registry, tool tools.Tool) *tools.Registry {
	if reg == nil {
		return tools.NewRegistry(tool)
	}
	replaced := false
	next := make([]tools.Tool, 0, len(reg.List())+1)
	for _, existing := range reg.List() {
		if existing.Name() == tool.Name() {
			next = append(next, tool)
			replaced = true
			continue
		}
		next = append(next, existing)
	}
	if !replaced {
		next = append(next, tool)
	}
	return tools.NewRegistry(next...)
}

func (e *Engine) setExtLoadWarnings(w []string) {
	e.mu.Lock()
	e.extLoadWarnings = append([]string(nil), w...)
	e.mu.Unlock()
}

func (e *Engine) builtinRegistry() *tools.Registry {
	base := tools.NewBuiltins(tools.Options{
		AutoResize: e.Opts.Config.AutoResize(),
		ImageResize: func() *models.ImageResize {
			return e.currentModel().ImageResize()
		},
		ShellPrefix:  e.Opts.Config.ShellPrefix(),
		Cwd:          e.Opts.Cwd,
		EnvFn:        e.sessionToolEnv,
		ImageCapable: func() bool { return e.currentModel().SupportsImage() },
		Runner:       e.toolRunner,
	})
	return tools.NewRegistry(append(base.List(), codeTool{engine: e}, searchTool{engine: e})...)
}

func (e *Engine) syncToolRunner() {
	if e == nil {
		return
	}
	wantDocker := !sandbox.NoSandbox() && e.Opts.Config.ContainerImage() != ""
	if !wantDocker {
		if e.toolRunner != nil {
			_ = e.toolRunner.Close()
		}
		e.toolRunner = tools.NewHostRunner()
		return
	}
	if tools.SameDockerContainer(e.toolRunner, e.Opts.Config.ContainerImage(), e.Opts.Cwd, e.Opts.Config.ContainerNetwork()) {
		return
	}
	if e.toolRunner != nil {
		_ = e.toolRunner.Close()
	}
	mounts := make([]tools.Mount, 0, len(e.Opts.Config.Container.Mounts))
	for _, m := range e.Opts.Config.Container.Mounts {
		mounts = append(mounts, tools.Mount{Host: m.Host, Container: m.Container})
	}
	e.toolRunner = tools.NewDockerRunner(tools.DockerOptions{
		Image:      e.Opts.Config.ContainerImage(),
		Cwd:        e.Opts.Cwd,
		Mounts:     mounts,
		ExtraAllow: e.Opts.Config.Container.Env,
		Network:    e.Opts.Config.ContainerNetwork(),
	})
}

func (e *Engine) sessionToolEnv() map[string]string {
	m := map[string]string{"AI_AGENT": "pigo"}
	if e == nil {
		return m
	}
	if e.Opts.Session != nil {
		id := e.Opts.Session.ID()
		m["PIGO_SESSION_ID"] = id
		m["PI_SESSION_ID"] = id
		if f := e.Opts.Session.File(); f != "" {
			m["PIGO_SESSION_FILE"] = f
			m["PI_SESSION_FILE"] = f
		}
	}
	if e.Provider != "" {
		m["PIGO_PROVIDER"] = e.Provider
		m["PI_PROVIDER"] = e.Provider
	}
	if model := e.Opts.Config.ResolvedModel(); model != "" {
		m["PIGO_MODEL"] = model
		m["PI_MODEL"] = model
	}
	if lvl := strings.TrimSpace(e.Opts.Config.Thinking); lvl != "" {
		m["PIGO_REASONING_LEVEL"] = lvl
		m["PI_REASONING_LEVEL"] = lvl
	}
	return m
}

func (e *Engine) applyProjectTrust(ctx context.Context) {
	if e.Opts.ProjectTrusted || !trust.HasProjectResources(e.Opts.Cwd) {
		return
	}
	res := e.DispatchEvent(ctx, "project_trust", map[string]any{"cwd": e.Opts.Cwd})
	switch asString(res["trusted"]) {
	case "yes":
		e.Opts.ProjectTrusted = true
		if asBool(res["remember"]) {
			_ = trust.Open(e.Opts.AgentDir).Set(e.Opts.Cwd, true)
		}
		e.applyResolved(resolvePackageResources(ctx, e.Opts))
		e.System = e.promptSections().Render()
	case "no":
		if asBool(res["remember"]) {
			_ = trust.Open(e.Opts.AgentDir).Set(e.Opts.Cwd, false)
		}
	}
}

func (e *Engine) emitSession(v any) {
	if e == nil {
		return
	}
	e.sessionEventMu.Lock()
	fn := e.onSessionEvent
	if fn == nil {
		e.pendingSessionEvents = append(e.pendingSessionEvents, v)
		e.sessionEventMu.Unlock()
		return
	}
	e.sessionEventMu.Unlock()
	fn(v)
}

// SetOnSessionEvent registers a listener for session JSON events (TUI status).
func (e *Engine) SetOnSessionEvent(fn func(any)) {
	e.setSessionEventListener(fn)
}

func (e *Engine) setSessionEventListener(fn func(any)) {
	if e == nil {
		return
	}
	e.sessionEventMu.Lock()
	e.onSessionEvent = fn
	pending := e.pendingSessionEvents
	e.pendingSessionEvents = nil
	e.sessionEventMu.Unlock()
	if fn == nil {
		return
	}
	for _, v := range pending {
		fn(v)
	}
}

func (e *Engine) recordEntry(entry *session.Entry, err error) {
	if err == nil && entry != nil {
		e.emitSession(map[string]any{"type": "entry_appended", "entry": entry})
	}
}

func (e *Engine) currentModel() models.Model {
	provider := e.Provider
	id := e.Opts.Config.ResolvedModel()
	if vm, ok := e.lookupVirtual(provider, id); ok {
		return vm.model()
	}
	if m, ok := models.Lookup(provider, id); ok {
		return m
	}
	return models.Model{Provider: provider, ID: id}
}

func (e *Engine) sessionHook(event string) bool {
	hook := e.DispatchEvent(context.Background(), event, map[string]any{
		"sessionId": e.sessionID(),
		"cwd":       e.Opts.Cwd,
	})
	return !hookCancelled(hook)
}

func (e *Engine) beginSessionChange(event string) bool {
	if !e.sessionHook(event) {
		return false
	}
	e.DispatchEvent(context.Background(), "session_shutdown", map[string]any{"sessionId": e.sessionID()})
	return true
}

func (e *Engine) finishSessionChange() {
	e.DispatchEvent(context.Background(), "session_start", map[string]any{
		"sessionId": e.sessionID(),
		"cwd":       e.Opts.Cwd,
	})
	e.extendResourcesFromExtensions(context.Background(), "startup")
	e.rebuildSystemPrompt()
}

func hookCancelled(m map[string]any) bool {
	return asBool(m["cancel"]) || asBool(m["cancelled"])
}

func (e *Engine) setCompacting(v bool) {
	e.mu.Lock()
	e.compacting = v
	e.mu.Unlock()
}

// CompactionMessage is one prompt submitted while compaction is running.
// Follow selects follow-up delivery; otherwise the prompt is steering.
type CompactionMessage struct {
	Text   string
	Images []ai.ImageContent
	Follow bool
}

// EnqueueCompaction appends a prompt while compaction is running.
// It returns false when compaction is not running, or the prompt is empty.
func (e *Engine) EnqueueCompaction(text string, images []ai.ImageContent, follow bool) bool {
	if e == nil {
		return false
	}
	text = strings.TrimSpace(text)
	if text == "" && len(images) == 0 {
		return false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.compacting {
		return false
	}
	e.compactionQueue = append(e.compactionQueue, CompactionMessage{
		Text:   text,
		Images: append([]ai.ImageContent(nil), images...),
		Follow: follow,
	})
	return true
}

// CompactionPending is the compaction queue still waiting to be sent,
// in submission order. Live items come before items already released
// to the idle TUI.
func (e *Engine) CompactionPending() []CompactionMessage {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]CompactionMessage, 0, len(e.compactionQueue)+len(e.compactionReady))
	out = append(out, e.compactionQueue...)
	out = append(out, e.compactionReady...)
	return out
}

// TakeCompactionPending removes every compaction prompt so the TUI can
// put the text back in the editor.
func (e *Engine) TakeCompactionPending() []CompactionMessage {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := append([]CompactionMessage{}, e.compactionQueue...)
	out = append(out, e.compactionReady...)
	e.compactionQueue = nil
	e.compactionReady = nil
	return out
}

// TakeCompactionReady removes prompts left for an idle TUI after compaction.
// A second call is empty.
func (e *Engine) TakeCompactionReady() []CompactionMessage {
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.compactionReady
	e.compactionReady = nil
	return out
}

// RestoreCompactionReady puts prompts back at the front of the idle queue
// when the TUI could not send them.
func (e *Engine) RestoreCompactionReady(items []CompactionMessage) {
	if e == nil || len(items) == 0 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.compactionReady = append(append([]CompactionMessage{}, items...), e.compactionReady...)
}

// finishCompaction delivers queued prompts and clears the compacting flag
// under one lock, so a prompt cannot arrive in the gap between the two.
func (e *Engine) finishCompaction() {
	if e == nil {
		return
	}
	e.mu.Lock()
	queued := e.compactionQueue
	e.compactionQueue = nil
	delivered := false
	// busy covers the agent loop, including PrepareNextTurn. runStarting covers
	// MaybeCompact before the loop exists. After agent_end, overflow compaction
	// leaves the prompts for the TUI: the continue path moves them onto the
	// live queues, and an idle settle sends them.
	if e.busy || e.runStarting {
		for _, item := range queued {
			msg := ai.Message{Role: ai.RoleUser, Content: item.Text, Images: item.Images}
			if item.Follow {
				e.follow = append(e.follow, msg)
			} else {
				e.steer = append(e.steer, msg)
			}
		}
		delivered = len(queued) > 0
	} else if len(queued) > 0 {
		e.compactionReady = append(e.compactionReady, queued...)
	}
	e.compacting = false
	e.mu.Unlock()
	if delivered {
		e.emitQueueUpdate()
	}
}

func (e *Engine) pendingCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.steer) + len(e.follow)
}

// ContextWindow is the effective window for the selected model.
// An explicit Options or settings value wins. A virtual selection then uses
// the catalog window of the latest successful physical reply on the current
// branch, then the virtual model's registered window, then the catalog value,
// then config.DefaultContextWindow.
func (e *Engine) ContextWindow() int {
	return e.ContextWindowFor(nil)
}

// ContextWindowFor is ContextWindow with msgs searched ahead of the session
// branch. Pass nil to read the branch only.
func (e *Engine) ContextWindowFor(msgs []ai.Message) int {
	if e.Opts.ContextWindow > 0 {
		return e.Opts.ContextWindow
	}
	if e.Opts.Config.ContextWindow > 0 {
		return e.Opts.Config.ContextWindow
	}
	provider := e.activeProvider()
	id := e.Opts.Config.ResolvedModel()
	if vm, ok := e.lookupVirtual(provider, id); ok {
		if msg, found := e.latestPhysicalReply(msgs); found {
			if m, ok := models.Lookup(msg.Provider, msg.Model); ok && m.ContextWindow > 0 {
				return m.ContextWindow
			}
		}
		if vm.ContextWindow > 0 {
			return vm.ContextWindow
		}
	}
	if m, ok := models.Lookup(provider, id); ok && m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return config.DefaultContextWindow
}

func (e *Engine) maxTokens() int {
	provider := e.Provider
	if provider == "" {
		provider = e.Opts.Config.ResolvedProvider()
	}
	id := e.Opts.Config.ResolvedModel()
	if vm, ok := e.lookupVirtual(provider, id); ok && vm.MaxTokens > 0 {
		return vm.MaxTokens
	}
	return models.MaxTokens(provider, id)
}

// CompactResult is the outcome of a manual or threshold compaction.
type CompactResult struct {
	Messages             []ai.Message
	Summary              string
	FirstKeptEntryID     string
	TokensBefore         int
	EstimatedTokensAfter int
}

// CompactNow runs a manual compaction (RPC compact), including customInstructions.
func (e *Engine) CompactNow(ctx context.Context, msgs []ai.Message, customInstructions string) ([]ai.Message, string, error) {
	r, err := e.CompactNowResult(ctx, msgs, customInstructions)
	return r.Messages, r.Summary, err
}

// CompactNowResult is CompactNow with the full compact payload.
func (e *Engine) CompactNowResult(ctx context.Context, msgs []ai.Message, customInstructions string) (CompactResult, error) {
	s := e.compactionSettings()
	s.CustomInstructions = customInstructions
	return e.runCompaction(ctx, "manual", msgs, s, false)
}

func (e *Engine) compactionSettings() compaction.Settings {
	s := compaction.DefaultSettings()
	provider := e.activeProvider()
	model := e.Opts.Config.ResolvedModel()
	s.ReserveTokens = e.Opts.Config.CompactionReserveTokens(provider, model)
	s.KeepRecentTokens = e.Opts.Config.CompactionKeepRecentTokens(provider, model)
	s.Provider = provider
	return s
}

func (e *Engine) activeProvider() string {
	if e.Provider != "" {
		return e.Provider
	}
	return e.Opts.Config.ResolvedProvider()
}

func (e *Engine) runCompaction(ctx context.Context, reason string, msgs []ai.Message, s compaction.Settings, willRetry bool) (CompactResult, error) {
	ctx, span := telemetry.Start(ctx, "pigo.compaction")
	defer span.End()
	span.SetAttribute("pigo.compaction.reason", reason)

	if s.Provider == "" {
		s.Provider = e.activeProvider()
	}
	cctx, cancel := context.WithCancel(ctx)
	e.mu.Lock()
	e.compactCancel = cancel
	e.mu.Unlock()
	defer func() {
		e.mu.Lock()
		e.compactCancel = nil
		e.mu.Unlock()
		cancel()
	}()

	e.setCompacting(true)
	defer e.finishCompaction()
	var path []session.Entry
	if e.Opts.Session != nil {
		path = e.Opts.Session.GetBranch("")
	}
	body, base := compactionBody(msgs, path)
	if lists, ok := priorCompactionFiles(base); ok {
		s.PriorRead = lists.ReadFiles
		s.PriorModified = lists.ModifiedFiles
		s.UsePriorFiles = true
	}
	s.PreviousSummary = base.Summary
	cut, cutErr := compaction.FindCutPoint(body, s.KeepRecentTokens)
	tokensBefore := e.ContextTokens(msgs)
	span.SetAttribute("pigo.compaction.tokens_before", tokensBefore)
	keep := ""
	resultOf := func(messages []ai.Message, summary string) CompactResult {
		return CompactResult{
			Messages:             messages,
			Summary:              summary,
			FirstKeptEntryID:     keep,
			TokensBefore:         tokensBefore,
			EstimatedTokensAfter: e.ContextTokens(messages),
		}
	}
	if cutErr != nil {
		span.RecordError(cutErr)
		e.failCompaction(cctx, reason, cutErr)
		return resultOf(msgs, ""), cutErr
	}
	if e.Opts.Session != nil {
		if base.Found {
			keep = session.FirstKeptEntryID(base.Entries, nil, cut.Index)
		} else {
			keep = session.FirstKeptEntryID(session.ContextEntries(e.Opts.Session), msgs, cut.Index)
		}
	}

	hook := e.DispatchEvent(cctx, "session_before_compact", map[string]any{
		"reason": reason, "willRetry": false, "customInstructions": s.CustomInstructions,
		"firstKeptEntryId": keep,
	})
	if asBool(hook["cancel"]) {
		return resultOf(msgs, ""), nil
	}
	if replacement := asString(hook["compaction"]); replacement != "" {
		e.emitSession(map[string]any{"type": "compaction_start", "reason": reason})
		appended := false
		if e.Opts.Session != nil {
			if entry, err := e.Opts.Session.AppendCompaction(replacement, keep, tokensBefore, session.CompactionMeta{
				SystemMessage: e.currentSystemCheckpoint(),
				FromHook:      true,
				Usage:         usageFromHook(hook["usage"]),
			}); err == nil && entry != nil {
				appended = true
				e.emitSession(map[string]any{"type": "entry_appended", "entry": entry})
			}
		}
		out := resultOf(msgs, replacement)
		if appended {
			// The hook still returns the pre-compaction messages. The token
			// estimate follows the projection the compaction entry just wrote.
			out.EstimatedTokensAfter = e.ContextTokens(session.ModelMessages(session.ContextEntries(e.Opts.Session)))
		}
		e.emitSession(map[string]any{
			"type": "compaction_end", "reason": reason,
			"result": compactPayload(out), "aborted": false, "willRetry": false,
		})
		e.DispatchEvent(cctx, "session_compact", map[string]any{
			"reason": reason, "summary": replacement, "firstKeptEntryId": keep, "fromExtension": true,
		})
		return out, nil
	}
	e.emitSession(map[string]any{"type": "compaction_start", "reason": reason})
	var compacted []ai.Message
	var summary string
	var usage ai.Usage
	err := e.withSummarizationRetry(cctx, map[string]any{"source": "compaction", "reason": reason}, func() error {
		var cerr error
		compacted, summary, usage, cerr = compaction.CompactPrepared(cctx, e.directStream(), e.Opts.Config.ResolvedModel(), body, s, cut)
		return cerr
	})
	if err != nil {
		span.RecordError(err)
		e.failCompaction(cctx, reason, err)
		return resultOf(msgs, ""), err
	}
	if summary == "" || compacted == nil {
		compacted = msgs
	}
	// Append before measuring the tail. Kept assistant usage still describes
	// the pre-compaction context, and the new entry is what marks it stale.
	if summary != "" && e.Opts.Session != nil {
		files := compaction.CollectFileLists(body[:cut.Index], s.PriorRead, s.PriorModified, s.UsePriorFiles)
		recorded := usage
		if entry, err := e.Opts.Session.AppendCompaction(summary, keep, tokensBefore, session.CompactionMeta{
			SystemMessage: e.currentSystemCheckpoint(),
			Details:       files,
			Usage:         &recorded,
		}); err == nil && entry != nil {
			e.emitSession(map[string]any{"type": "entry_appended", "entry": entry})
		}
	}
	out := resultOf(compacted, summary)
	span.SetAttribute("pigo.compaction.tokens_after", out.EstimatedTokensAfter)
	e.emitSession(map[string]any{
		"type": "compaction_end", "reason": reason,
		"result": compactPayload(out), "aborted": false, "willRetry": willRetry,
	})
	if summary != "" {
		e.DispatchEvent(cctx, "session_compact", map[string]any{
			"reason": reason, "summary": summary, "firstKeptEntryId": keep, "fromExtension": false,
		})
	}
	return out, nil
}

func (e *Engine) failCompaction(ctx context.Context, reason string, err error) {
	aborted := errors.Is(err, compaction.ErrSummarizeAborted) || errors.Is(err, context.Canceled)
	e.emitSession(map[string]any{
		"type": "compaction_end", "reason": reason,
		"result": nil, "aborted": aborted,
		"willRetry": false, "errorMessage": err.Error(),
	})
	e.DispatchEvent(ctx, "session_compact_failed", map[string]any{
		"reason": reason, "aborted": aborted, "errorMessage": err.Error(),
	})
}

func compactPayload(r CompactResult) map[string]any {
	return map[string]any{
		"summary":              r.Summary,
		"firstKeptEntryId":     r.FirstKeptEntryID,
		"tokensBefore":         r.TokensBefore,
		"estimatedTokensAfter": r.EstimatedTokensAfter,
	}
}

// AbortCompact cancels an in-flight compact and any retry wait.
func (e *Engine) AbortCompact() {
	e.AbortRetry()
	e.mu.Lock()
	c := e.compactCancel
	e.mu.Unlock()
	if c != nil {
		c()
	}
}

func (e *Engine) queueTexts() (steering, follow []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	steering = make([]string, 0, len(e.steer))
	for _, m := range e.steer {
		steering = append(steering, m.Content)
	}
	follow = make([]string, 0, len(e.follow))
	for _, m := range e.follow {
		follow = append(follow, m.Content)
	}
	return steering, follow
}

func (e *Engine) emitQueueUpdate() {
	s, f := e.queueTexts()
	e.emitSession(map[string]any{"type": "queue_update", "steering": s, "followUp": f})
}

// TakeQueues empties steering and follow-up queues, returning their texts in
// that order. Used by the TUI to restore queued messages before aborting a turn
// so NavigateTree can run.
func (e *Engine) TakeQueues() (steering, follow []string) {
	e.mu.Lock()
	steering = make([]string, 0, len(e.steer))
	for _, m := range e.steer {
		steering = append(steering, m.Content)
	}
	follow = make([]string, 0, len(e.follow))
	for _, m := range e.follow {
		follow = append(follow, m.Content)
	}
	e.steer = nil
	e.follow = nil
	e.mu.Unlock()
	e.emitQueueUpdate()
	return steering, follow
}

func (e *Engine) queueUser(dst *[]ai.Message, text string, images []ai.ImageContent) {
	text = strings.TrimSpace(text)
	if text == "" && len(images) == 0 {
		return
	}
	e.mu.Lock()
	*dst = append(*dst, ai.Message{Role: ai.RoleUser, Content: text, Images: images})
	e.mu.Unlock()
	e.emitQueueUpdate()
}

// PushSteer queues a user message for the in-flight turn.
func (e *Engine) PushSteer(text string) {
	e.queueUser(&e.steer, text, nil)
}

// PushSteerImages queues a steering message with optional image blocks.
func (e *Engine) PushSteerImages(text string, images []ai.ImageContent) {
	e.queueUser(&e.steer, text, images)
}

// PushFollow queues a user message for after the current turn.
func (e *Engine) PushFollow(text string) {
	e.queueUser(&e.follow, text, nil)
}

// PushFollowImages queues a follow-up message with optional image blocks.
func (e *Engine) PushFollowImages(text string, images []ai.ImageContent) {
	e.queueUser(&e.follow, text, images)
}

func (e *Engine) drainSteer() []ai.Message {
	e.mu.Lock()
	out := drainQueue(&e.steer, e.Opts.Config.SteeringMode)
	e.mu.Unlock()
	if len(out) > 0 {
		e.emitQueueUpdate()
	}
	return e.fitMessages(out)
}

func (e *Engine) drainFollow() []ai.Message {
	e.mu.Lock()
	out := drainQueue(&e.follow, e.Opts.Config.FollowUpMode)
	e.mu.Unlock()
	if len(out) > 0 {
		e.emitQueueUpdate()
	}
	return e.fitMessages(out)
}

// FitPromptImages applies the current model's image resize profile to user
// attachments. Images already inside the limits keep their original bytes.
func (e *Engine) FitPromptImages(text string, images []ai.ImageContent) (string, []ai.ImageContent) {
	if e == nil || len(images) == 0 {
		return text, images
	}
	return tools.FitUserImages(text, images, e.Opts.Config.AutoResize(), e.currentModel().ImageResize())
}

func (e *Engine) fitMessages(msgs []ai.Message) []ai.Message {
	if len(msgs) == 0 {
		return msgs
	}
	for i := range msgs {
		if len(msgs[i].Images) == 0 {
			continue
		}
		msgs[i].Content, msgs[i].Images = e.FitPromptImages(msgs[i].Content, msgs[i].Images)
	}
	return msgs
}

// drainQueue: "all" empties the queue; "one-at-a-time" (default) returns only
// the oldest message.
func drainQueue(q *[]ai.Message, mode string) []ai.Message {
	if q == nil || len(*q) == 0 {
		return nil
	}
	if strings.EqualFold(strings.TrimSpace(mode), "all") {
		out := *q
		*q = nil
		return out
	}
	out := []ai.Message{(*q)[0]}
	*q = (*q)[1:]
	return out
}

func wrapExt(h *ext.Host, info ext.ToolInfo) tools.Tool {
	return extTool{
		host: h, name: info.Name, desc: info.Description, schema: info.Schema,
		snippet: info.PromptSnippet, guidelines: append([]string(nil), info.PromptGuidelines...),
	}
}

type extTool struct {
	host       *ext.Host
	name       string
	desc       string
	schema     map[string]any
	snippet    string
	guidelines []string
}

func (t extTool) Name() string           { return t.name }
func (t extTool) Description() string    { return t.desc }
func (t extTool) Schema() map[string]any { return t.schema }

func (t extTool) PromptSnippet() string { return normalizePromptSnippet(t.snippet) }

func (t extTool) PromptGuidelines() []string { return normalizePromptGuidelines(t.guidelines) }

// normalizePromptSnippet collapses a snippet to one line. Blank text is absent.
func normalizePromptSnippet(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// normalizePromptGuidelines trims each guideline, drops blanks, and keeps the
// first occurrence of each line.
func normalizePromptGuidelines(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, g := range in {
		g = strings.TrimSpace(g)
		if g == "" || seen[g] {
			continue
		}
		seen[g] = true
		out = append(out, g)
	}
	return out
}

func (t extTool) Execute(ctx context.Context, args map[string]any) (string, bool) {
	res := t.host.CallToolFull(ctx, t.name, args)
	if box := ext.OutcomeBox(ctx); box != nil {
		box.Structured = res.Structured
		box.Usage = res.Usage
	}
	return res.Text, res.IsError
}

const shutdownWait = 5 * time.Second

// Shutdown aborts an in-flight run, waits for it to settle, then Close.
// Process exit uses this so a signal or hangup still persists the aborted turn.
func (e *Engine) Shutdown() {
	if e == nil {
		return
	}
	e.shutdownOnce.Do(func() {
		e.abortActiveRun()
		e.waitIdle(shutdownWait)
		e.Close()
	})
}

// abortActiveRun cancels the current turn the same way the abort host call does.
func (e *Engine) abortActiveRun() {
	if e == nil {
		return
	}
	e.mu.Lock()
	fn := e.runAbort
	starting := e.runStarting
	active := e.runActive || e.busy || e.runStarting
	if starting {
		e.abortRequested = true
		fn = nil
	}
	e.mu.Unlock()
	if !active && fn == nil {
		return
	}
	if fn != nil {
		fn()
	} else if active {
		e.noteRunAbort()
	}
	e.AbortRetry()
	e.AbortCompact()
}

func (e *Engine) waitIdle(timeout time.Duration) {
	if e == nil {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		e.mu.Lock()
		idle := !e.busy && !e.compacting && !e.runStarting
		e.mu.Unlock()
		if idle {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (e *Engine) emitProcessSessionShutdown() {
	if e == nil {
		return
	}
	e.sessionExitOnce.Do(func() {
		e.DispatchEvent(context.Background(), "session_shutdown", map[string]any{"sessionId": e.sessionID()})
	})
}

// Close flushes telemetry then stops extension subprocesses.
// Process exit emits session_shutdown once before hosts are closed.
func (e *Engine) Close() {
	if e == nil {
		return
	}
	e.closeOnce.Do(func() {
		e.emitProcessSessionShutdown()
		e.cancelCacheWarmer()
		e.releaseSessionResources(e.sessionID())
		e.closeMCP()
		e.clearPendingNamespaces("engine closed")
		e.wakePendingWaiters()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = telemetry.Shutdown(ctx)
		if e.toolRunner != nil {
			_ = e.toolRunner.Close()
			e.toolRunner = nil
		}
		for _, h := range e.Hosts {
			_ = h.Close()
		}
	})
}

func (e *Engine) cancelCacheWarmer() {
	if e != nil && e.warmer != nil {
		e.warmer.Cancel()
	}
}

// releaseSessionResources drops process-local provider state for sessionID.
// An empty id is ignored so one engine cannot clear another live session.
func (e *Engine) releaseSessionResources(sessionID string) {
	if sessionID == "" {
		return
	}
	_ = ai.CleanupSessionResources(sessionID)
}

func (e *Engine) releaseReplacedSession(oldID string) {
	e.cancelCacheWarmer()
	if oldID == "" || oldID == e.sessionID() {
		return
	}
	e.releaseSessionResources(oldID)
}

func (e *Engine) wireTelemetry() {
	telemetry.Init(e.Opts.Config)
	if !telemetry.Allowed(e.Opts.Config) {
		return
	}
	telemetry.AddExporter(telemetry.NewEventExporter(e.emitSpanEvent))
}

func (e *Engine) emitSpanEvent(event string, payload map[string]any) {
	if e == nil {
		return
	}
	for _, h := range e.Hosts {
		if h != nil && h.Subscribed(event) {
			h.EmitEvent(event, payload)
		}
	}
}

// applyToolCallHook runs tool_call. args is the input after a rewrite.
// blocked is true when the tool must not run; reason is the error text.
// parent is set for a call another tool made, and is omitted otherwise.
func (e *Engine) applyToolCallHook(ctx context.Context, id, name, parent string, args map[string]any) (map[string]any, string, bool) {
	payload := map[string]any{
		"toolCallId": id, "toolName": name, "input": args,
	}
	if parent != "" {
		payload["parentToolCallId"] = parent
	}
	pre := e.DispatchEvent(ctx, "tool_call", payload)
	if v := asMap(pre["input"]); v != nil {
		args = v
	}
	if !asBool(pre["block"]) {
		return args, "", false
	}
	if asBool(pre["terminate"]) {
		e.mu.Lock()
		e.stopAfterTools = true
		e.mu.Unlock()
	}
	reason := asString(pre["reason"])
	if reason == "" {
		reason = "blocked by extension"
	}
	return args, reason, true
}

// applyToolResultHook runs tool_result. rewritten is true when content changed.
func (e *Engine) applyToolResultHook(ctx context.Context, id, name, parent string, args map[string]any, content string, isErr bool, details json.RawMessage) (string, bool, bool) {
	payload := map[string]any{
		"toolCallId": id, "toolName": name, "input": args,
		"content": content, "isError": isErr,
	}
	if parent != "" {
		payload["parentToolCallId"] = parent
	}
	putDetails(payload, details)
	post := e.DispatchEvent(ctx, "tool_result", payload)
	next := content
	if v, ok := post["content"]; ok {
		next = fmt.Sprint(v)
	}
	if v, ok := post["isError"]; ok {
		isErr = asBool(v)
	}
	return next, isErr, next != content
}

// Executor returns the tool executor for the agent loop.
func (e *Engine) Executor() agent.ToolExecutor {
	return agent.ToolFunc(func(ctx context.Context, c agent.ToolCall) (string, bool) {
		if e.Tools == nil {
			return "", true
		}
		args, reason, blocked := e.applyToolCallHook(ctx, c.ID, c.Name, "", c.Args)
		if blocked {
			return reason, true
		}
		c.Args = args
		e.DispatchEvent(ctx, "tool_execution_start", map[string]any{
			"toolCallId": c.ID, "toolName": c.Name, "input": c.Args,
		})
		e.bindToolEmit(ctx)
		e.openNested(ctx, c.ID)
		box := &ext.ToolResult{}
		sink := &tools.StructuredSink{}
		details := &tools.DetailSink{}
		callCtx := tools.WithDetailSink(tools.WithStructuredSink(ext.WithOutcome(ext.WithToolCallID(ctx, c.ID), box), sink), details)
		before := e.activeSnapshot()
		result, isErr, duration := e.runRegisteredTool(callCtx, c.Name, c.Args)
		if len(box.Structured) == 0 && len(sink.Raw) > 0 {
			box.Structured = sink.Raw
		}
		snap := e.finishNested(c.ID)
		usage := box.Usage
		if snap.usage != nil {
			if usage == nil {
				usage = snap.usage
			} else {
				sum := ai.AddUsage(*usage, *snap.usage)
				usage = &sum
			}
		}
		e.storeResultMeta(c.ID, agent.ResultMeta{Usage: usage, Nested: snap.calls, Structured: box.Structured, Details: details.Raw, DurationMs: duration})
		if added := addedNames(before, e.activeSnapshot()); len(added) > 0 {
			e.noteAddedTools(c.ID, added)
		}
		end := map[string]any{
			"toolCallId": c.ID, "toolName": c.Name, "input": c.Args,
			"content": result, "isError": isErr,
		}
		putDuration(end, duration)
		putDetails(end, details.Raw)
		e.DispatchEvent(ctx, "tool_execution_end", end)
		result, isErr, _ = e.applyToolResultHook(ctx, c.ID, c.Name, "", c.Args, result, isErr, details.Raw)
		normalized, imgErr := tools.NormalizeToolResultImages(result, e.Opts.Config.AutoResize(), e.currentModel().ImageResize())
		if imgErr != nil {
			return imgErr.Error(), true
		}
		return normalized, isErr
	})
}

func (e *Engine) runRegisteredTool(ctx context.Context, name string, args map[string]any) (string, bool, *int) {
	if e == nil || e.Tools == nil {
		return "", true, nil
	}
	e.waitMCPForCall(ctx, name, args)
	call, result, isErr, ok := e.Tools.Ready(name, args)
	if !ok {
		return result, isErr, nil
	}
	started := time.Now()
	result, isErr = call.Execute(ctx)
	ms := int(time.Since(started).Round(time.Millisecond) / time.Millisecond)
	return result, isErr, &ms
}

func putDetails(payload map[string]any, raw json.RawMessage) {
	if payload == nil || len(raw) == 0 {
		return
	}
	var v any
	if json.Unmarshal(raw, &v) == nil {
		payload["details"] = v
	}
}

func putDuration(payload map[string]any, ms *int) {
	if payload == nil || ms == nil {
		return
	}
	payload["durationMs"] = *ms
}

// PromptTools is the tool declaration that the next request would send.
func (e *Engine) PromptTools() []ai.Tool {
	if e == nil {
		return nil
	}
	tools, _ := e.requestTools()
	return tools
}

// ContextTokens is the current context occupancy for msgs, including the
// system prompt and tool definitions when no assistant usage is available.
// With a session, usage from before the latest context_edit or compaction is
// discarded and the transcript is estimated at ceil(chars/4).
func (e *Engine) ContextTokens(msgs []ai.Message) int {
	if e == nil {
		return compaction.ContextTokens(msgs, "", nil)
	}
	system, tools := e.System, e.PromptTools()
	if e.Opts.Session == nil {
		return compaction.ContextTokens(msgs, system, tools)
	}
	return session.ContextOccupancy(e.Opts.Session.GetBranch(""), msgs, system, tools)
}

// MaybeCompact runs compaction when the estimate exceeds the window.
func (e *Engine) MaybeCompact(ctx context.Context, msgs []ai.Message) ([]ai.Message, string, error) {
	if !e.Opts.Config.CompactionEnabled() {
		return msgs, "", nil
	}
	window := e.ContextWindowFor(msgs)
	s := e.compactionSettings()
	if !compaction.ShouldCompact(e.ContextTokens(msgs), window, s) {
		return msgs, "", nil
	}
	r, err := e.runCompaction(ctx, "threshold", msgs, s, false)
	return r.Messages, r.Summary, err
}

type promptPrep struct {
	User    string
	Images  []ai.ImageContent
	Handled bool
}

func (e *Engine) preparePrompt(ctx context.Context, user string, images []ai.ImageContent) (promptPrep, error) {
	if e.Compacting() {
		return promptPrep{}, fmt.Errorf("cannot submit a prompt while compaction is in progress")
	}
	if cmd, ok := slash.Parse(user); ok && e.DispatchCommand(cmd.Name, cmd.Rest) {
		return promptPrep{Handled: true}, nil
	}
	source := e.Opts.InputSource
	if source == "" {
		source = "cli"
	}
	in := e.DispatchEvent(ctx, "input", map[string]any{
		"text": user, "images": imagesPayload(images), "source": source,
	})
	action := asString(in["action"])
	if action == "handled" {
		return promptPrep{Handled: true}, nil
	}
	if action == "transform" {
		if t := asString(in["text"]); t != "" {
			user = t
		}
		if imgs := imagesFromPayload(in["images"]); len(imgs) > 0 {
			images = imgs
		}
	}
	if cmd, ok := slash.Parse(user); ok && !slash.IsBuiltin(cmd.Name) && !e.hasCommand(cmd.Name) {
		if expanded, ok := prompt.ExpandTemplate(user, e.Templates); ok {
			user = expanded
		} else if e.Opts.Config.SkillCommandsEnabled() {
			if body, ok := skills.ExpandCommand(e.Skills, cmd.Name, cmd.Rest); ok {
				user = body
			}
		}
	}
	return promptPrep{User: user, Images: images}, nil
}

// queuePrepared runs prompt preflight and queues the message when it was not
// consumed by a slash command or input handler. queued is false when the input
// was handled or when preflight failed.
func (e *Engine) queuePrepared(ctx context.Context, user string, images []ai.ImageContent, push func(string, []ai.ImageContent)) (queued bool, err error) {
	prep, err := e.preparePrompt(ctx, user, images)
	if err != nil {
		return false, err
	}
	if prep.Handled {
		return false, nil
	}
	push(prep.User, prep.Images)
	return true, nil
}

// RunPrompt runs one user prompt through the agent loop (print/json/rpc/TUI).
func (e *Engine) RunPrompt(ctx context.Context, history []ai.Message, user string, images []ai.ImageContent) *agent.Stream {
	return e.runPrompt(ctx, history, user, images, true)
}

func (e *Engine) runPrompt(ctx context.Context, history []ai.Message, user string, images []ai.ImageContent, prepare bool) *agent.Stream {
	e.mu.Lock()
	e.stopAfterTools = false
	e.mu.Unlock()

	// A custom sendMessage(triggerTurn) bypasses user-input preparation. The
	// message is already a custom_message; the empty user string from kick is not a prompt.
	trigger := e.claimCustomTrigger(user, images)
	if prepare && trigger == nil {
		prep, err := e.preparePrompt(ctx, user, images)
		if err != nil || prep.Handled {
			return agent.Finished(nil)
		}
		user, images = prep.User, prep.Images
	}
	if trigger == nil {
		user, images = e.FitPromptImages(user, images)
	}
	if err := e.waitDirectMCP(ctx); err != nil {
		return agent.Finished(nil)
	}
	e.installMCPTools()
	e.settleLoadedTools(ctx)

	// Busy from preparation, including before_agent_start, so a second
	// sendMessage steers into this run instead of starting another.
	e.beginRunStart()
	loopStarted := false
	defer func() {
		if !loopStarted {
			e.finishRunStart()
			e.setBusy(false)
		}
	}()

	sent := e.System
	payload := map[string]any{
		"messageType": "user", "prompt": user, "images": imagesPayload(images), "systemPrompt": sent,
	}
	if trigger != nil {
		msg := map[string]any{
			"customType": trigger.CustomType, "content": trigger.Content, "display": trigger.Display,
		}
		if trigger.Details != nil {
			msg["details"] = trigger.Details
		}
		payload = map[string]any{
			"messageType": "custom", "message": msg, "systemPrompt": sent,
		}
	}
	start := e.DispatchEvent(ctx, "before_agent_start", payload)
	// systemPrompt is already on the outbound payload, so an unchanged echo is
	// not a turn override. A different value replaces this request only.
	returned := asString(start["systemPrompt"])
	force := asString(start["forceSystemPrompt"])
	synced := e.syncSystem(force)
	sys := synced
	if returned != "" && returned != sent {
		sys = returned
	} else if force == "" {
		e.System = synced
	}

	e.overflowAttempted = false
	queued := e.fitMessages(e.TakeNextTurn())
	hookMsgs, hookTexts := e.takeHookMessages(start, trigger)
	var head []ai.Message
	var skip []string
	if trigger != nil {
		if trigger.Content != "" && !historyEndsWith(history, trigger.Content) {
			head = append(head, ai.Message{Role: ai.RoleUser, Content: trigger.Content})
			skip = append(skip, trigger.Content)
		}
	} else {
		head = append(head, ai.Message{Role: ai.RoleUser, Content: user, Images: images})
	}
	head = append(head, hookMsgs...)
	skip = append(skip, hookTexts...)
	// nextTurn stays ahead of the starting message. Hook messages follow it.
	history = append(append([]ai.Message(nil), history...), queued...)
	history = append(history, head...)
	newUsers := append(append([]ai.Message(nil), queued...), head...)
	e.skipNextUserPersist(skip...)
	compacted, _, err := e.MaybeCompact(ctx, history)
	if err == nil {
		history = compacted
	}
	// End the starting phase before the loop so a later abort cancels the run
	// instead of sticking to the next one. The hook's abort flag stays set.
	e.finishRunStart()
	loopStarted = true
	return e.runLoopWithSystem(ctx, history, newUsers, sys)
}

func historyEndsWith(history []ai.Message, content string) bool {
	if content == "" || len(history) == 0 {
		return false
	}
	last := history[len(history)-1]
	return last.Role == ai.RoleUser && last.Content == content && len(last.Images) == 0
}

func (e *Engine) runLoop(ctx context.Context, history, newUsers []ai.Message) *agent.Stream {
	return e.runLoopWithSystem(ctx, history, newUsers, e.System)
}

func (e *Engine) runLoopWithSystem(ctx context.Context, history, newUsers []ai.Message, system string) *agent.Stream {
	e.persistPendingUsers(history)
	req := ai.Context{System: system, Messages: history}
	if tools, fromSession := e.requestTools(); fromSession || e.Tools != nil {
		req.Tools = tools
	}
	sf := e.Stream
	if e.consumeAbortRequested() {
		// Abort during before_agent_start is applied once the run exists.
		// Cancelling ctx here would drop agent_end, so the turn stops itself.
		// The latch is what agent_settled reads; the context is still live.
		e.latchRunAbort()
		sf = abortedRunStream
	} else if sf == nil {
		sf, _ = ai.DefaultStreamFn()
	}
	return agent.Run(ctx, sf, req, e.Executor(), agent.Config{
		Model:           e.Opts.Config.ResolvedModel(),
		Thinking:        e.Opts.Config.Thinking,
		ThinkingDisplay: e.Opts.Config.ThinkingDisplay,
		Steering:        e.Steering,
		FollowUp:        e.FollowUp,
		NewUserMessages: newUsers,
		SessionID:       e.sessionID(),
		Provider:        e.Provider,
		CacheRetention:  e.Opts.Config.CacheRetention(),
		OnLifecycle: func(ev agent.Event) {
			e.onAgentLifecycle(ctx, ev)
		},
		OnMessageEnd: func(m *ai.AssistantMessage) *ai.AssistantMessage {
			return e.rewriteAssistantMessageEnd(ctx, m)
		},
		PrepareNextTurn: func(ctx context.Context, msgs []ai.Message) []ai.Message {
			out, _, err := e.MaybeCompact(ctx, msgs)
			if err != nil {
				return msgs
			}
			return out
		},
		RefreshMessages: e.refreshModelMessages,
		OnTurnBoundary: func(ctx context.Context, ev agent.Event, transcript []ai.Message) bool {
			return e.onTurnBoundary(ctx, ev, transcript)
		},
		ToolAddedNames: e.toolAddedNames,
		ToolResultMeta: e.takeResultMeta,
		PrepareTurn:    func() { e.prepareTurnLoadout(ctx) },
		TurnSystem:     func(base string) string { return e.appendGuidelines(base) },
		NextTools: func() []ai.Tool {
			tools, _ := e.requestTools()
			return tools
		},
	})
}

func (e *Engine) sessionID() string {
	if e.Opts.Session != nil {
		return e.Opts.Session.ID()
	}
	return ""
}

// AdoptSession attaches a session manager and records how many entries are already persisted.
func (e *Engine) AdoptSession(s *session.Manager) {
	oldID := e.sessionID()
	e.Opts.Session = s
	if s == nil {
		e.persisted = 0
		e.releaseReplacedSession(oldID)
		return
	}
	e.persisted = len(session.ModelMessages(session.ContextEntries(s)))
	e.applySessionToolPolicy(s)
	e.restoreSessionSelection()
	e.releaseReplacedSession(oldID)
}

// NewSession starts a fresh session, emitting shutdown/start extension events.
func (e *Engine) NewSession(parent string) bool {
	oldID := e.sessionID()
	if !e.beginSessionChange("session_before_switch") {
		return false
	}
	if e.Opts.Session != nil {
		e.Opts.Session = session.NewAt(e.Opts.Cwd, e.Opts.AgentDir, e.Opts.SessionDir)
		if parent != "" {
			e.Opts.Session.SetParentSession(parent)
		}
	}
	e.persisted = 0
	e.mu.Lock()
	e.pendingTools = nil
	e.mu.Unlock()
	e.wakePendingWaiters()
	e.finishSessionChange()
	e.releaseReplacedSession(oldID)
	return true
}

// SwitchSession opens a session file after extension hooks.
// A session from another project rebinds the runtime to that session's cwd.
func (e *Engine) SwitchSession(path string) (*session.Manager, error) {
	return e.SwitchSessionAt(path, "")
}

// SwitchSessionAt is SwitchSession with a cwd used when the stored cwd is missing.
func (e *Engine) SwitchSessionAt(path, cwdOverride string) (*session.Manager, error) {
	m, err := session.Open(path)
	if err != nil {
		return nil, err
	}
	ok, err := e.ActivateSession(m, cwdOverride)
	if err != nil || !ok {
		return nil, err
	}
	return m, nil
}

// NavigateTree moves the session leaf. Callers must not invoke this while streaming.
func (e *Engine) NavigateTree(ctx context.Context, targetID string, opts session.NavigateOpts) (session.NavigateResult, error) {
	if e.Opts.Session == nil {
		return session.NavigateResult{}, fmt.Errorf("no session")
	}
	if e.Compacting() {
		return session.NavigateResult{}, fmt.Errorf("wait for compaction to finish before navigating the session tree")
	}
	sess := e.Opts.Session
	oldLeaf := sess.LeafID()
	if targetID == oldLeaf {
		return session.NavigateResult{OldLeafID: oldLeaf, NewLeafID: oldLeaf}, nil
	}
	abandoned, ancestor := session.AbandonedBranch(sess, oldLeaf, targetID)
	prep := session.TreePrep{
		TargetID:            targetID,
		OldLeafID:           oldLeaf,
		CommonAncestorID:    ancestor,
		EntriesToSummarize:  abandoned,
		UserWantsSummary:    opts.Summarize,
		CustomInstructions:  opts.CustomInstructions,
		ReplaceInstructions: opts.ReplaceInstructions,
		Label:               opts.Label,
	}
	extTree := e.DispatchEvent(ctx, "session_before_tree", map[string]any{
		"targetId":           targetID,
		"oldLeafId":          oldLeaf,
		"commonAncestorId":   ancestor,
		"userWantsSummary":   opts.Summarize,
		"customInstructions": opts.CustomInstructions,
		"label":              opts.Label,
	})
	if hookCancelled(extTree) {
		return session.NavigateResult{Cancelled: true, OldLeafID: oldLeaf, NewLeafID: oldLeaf}, nil
	}
	if s := asString(extTree["customInstructions"]); s != "" {
		opts.CustomInstructions = s
	}
	if s := asString(extTree["label"]); s != "" {
		opts.Label = s
	}
	if s := asString(extTree["summary"]); s != "" {
		opts.Summary = s
		opts.FromHook = true
		opts.Usage = usageFromHook(extTree["usage"])
	}
	if e.BeforeTree != nil {
		hook := e.BeforeTree(prep)
		if hook.Cancel {
			return session.NavigateResult{Cancelled: true, OldLeafID: oldLeaf, NewLeafID: oldLeaf}, nil
		}
		if hook.CustomInstructions != "" {
			opts.CustomInstructions = hook.CustomInstructions
		}
		if hook.ReplaceInstructions != nil {
			opts.ReplaceInstructions = *hook.ReplaceInstructions
		}
		if hook.Label != nil {
			opts.Label = *hook.Label
		}
		if hook.Summary != "" {
			opts.Summary = hook.Summary
			opts.FromHook = true
			opts.Usage = nil
			if hook.Usage != nil {
				u := *hook.Usage
				opts.Usage = &u
			}
		}
	}
	if opts.Summarize && opts.Summary == "" && len(abandoned) > 0 {
		priorRead, priorModified := branchPriorFiles(abandoned)
		var summary string
		var files compaction.FileLists
		var usage ai.Usage
		err := e.withSummarizationRetry(ctx, map[string]any{"source": "branchSummary"}, func() error {
			var serr error
			summary, files, usage, serr = compaction.GenerateBranchSummary(ctx, e.directStream(), e.Opts.Config.ResolvedModel(), session.ModelMessages(abandoned), compaction.BranchSummaryOpts{
				CustomInstructions:  opts.CustomInstructions,
				ReplaceInstructions: opts.ReplaceInstructions,
				ReserveTokens:       e.Opts.Config.BranchSummaryReserveTokens(),
				ContextWindow:       e.ContextWindow(),
				Provider:            e.activeProvider(),
				PriorRead:           priorRead,
				PriorModified:       priorModified,
			})
			return serr
		})
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, compaction.ErrSummaryAborted) || errors.Is(err, compaction.ErrSummarizeAborted) {
				return session.NavigateResult{Cancelled: true, Aborted: true, OldLeafID: oldLeaf, NewLeafID: oldLeaf}, nil
			}
			return session.NavigateResult{}, err
		}
		opts.Summary = summary
		opts.Details = files.Stored()
		if summary != compaction.NoContentSummary {
			recorded := usage
			opts.Usage = &recorded
		}
	}
	res, err := sess.Navigate(targetID, opts)
	if err != nil {
		return res, err
	}
	e.restoreSessionSelection()
	if e.AfterTree != nil {
		e.AfterTree(res.OldLeafID, res.NewLeafID)
	}
	e.DispatchEvent(ctx, "session_tree", map[string]any{
		"oldLeafId": res.OldLeafID,
		"newLeafId": res.NewLeafID,
		"cancelled": res.Cancelled,
	})
	return res, nil
}

// Compacting reports whether auto-compaction is running.
func (e *Engine) Compacting() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.compacting
}

// History restores provider-facing messages from the attached session.
func (e *Engine) History() []ai.Message {
	if e.Opts.Session == nil {
		return nil
	}
	msgs := session.ModelMessages(session.ContextEntries(e.Opts.Session))
	e.persisted = len(msgs)
	return msgs
}

// Reload rediscovers skills, extensions, and rebuilds the system prompt (/reload).
// A settings load or project-overlay error is returned after the rest of reload runs.
func (e *Engine) Reload() error {
	return e.reload(true)
}

func (e *Engine) reload(emitStart bool) error {
	ctx := context.Background()
	prevActive := append([]string(nil), e.activeSnapshot()...)
	prevRegistered := map[string]bool{}
	for _, name := range registeredNames(e) {
		prevRegistered[name] = true
	}
	prevDefault := map[string]bool{}
	if !e.explicitToolSelection() {
		for _, name := range e.effectiveDefaultNames() {
			prevDefault[name] = true
		}
	}
	var loadErr error
	if e.Opts.AgentDir != "" {
		loaded, err := config.Load(e.Opts.AgentDir)
		if err != nil {
			loadErr = err
		} else {
			if e.Opts.UserConfig != nil {
				*e.Opts.UserConfig = loaded
			}
			applied, applyErr := config.ApplyProject(loaded, e.Opts.Cwd, e.Opts.ProjectTrusted)
			if applyErr != nil {
				loadErr = applyErr
				e.Opts.Config = loaded
			} else {
				e.Opts.Config = applied
			}
			if e.Opts.CLIProvider != "" {
				e.Opts.Config.Provider = e.Opts.CLIProvider
				e.Opts.Config.DefaultProvider = e.Opts.CLIProvider
				e.Provider = e.Opts.CLIProvider
			}
			if e.Opts.CLIModel != "" {
				e.Opts.Config.Model = e.Opts.CLIModel
				e.Opts.Config.DefaultModel = e.Opts.CLIModel
			}
			if e.Opts.CLIThinking != "" {
				e.Opts.Config.Thinking = e.Opts.CLIThinking
			}
		}
	}
	rs := resolvePackageResources(ctx, e.Opts)
	builtins, berr := pkgmgr.ApplyBuiltinFlags(rs, e.Opts.NoExtensions, e.Opts.NoTools, e.Opts.CLIExtensions)
	if berr != nil && loadErr == nil {
		loadErr = berr
	}
	e.builtinExts = builtins
	e.disableLlama = !builtinLoaded(builtins, "llama.cpp")
	if !e.disableLlama {
		models.RefreshLlama(e.Opts.AgentDir)
	}
	e.applyResolved(rs)

	e.dropAllVirtuals()
	e.unroute()
	for _, h := range e.Hosts {
		_ = h.Close()
	}
	e.clearPendingNamespaces("session reloaded")
	e.wakePendingWaiters()
	e.dropAllProviders()
	e.Hosts = nil
	e.bugExts = nil
	e.extCommands = nil
	e.extStreams = nil
	e.syncToolRunner()
	reg := e.builtinRegistry()
	if e.Opts.NoTools || e.Opts.NoBuiltinTools {
		reg = tools.NewRegistry()
	}
	var loadWarn []string
	if !e.Opts.NoTools {
		specs, err := collectExtensionSpecs(ctx, e.Opts, rs)
		if err == nil {
			e.Opts.Extensions = specs
			var hosts []*ext.Host
			var spawned *tools.Registry
			hosts, spawned, loadWarn = spawnExtensions(ctx, specs, reg, e.Opts.UnknownFlags, e.Opts.BuiltinFlags)
			e.Hosts = hosts
			kept, omitWarn := omitReplacedBuiltins(e.builtinExts, hosts)
			e.builtinExts = kept
			loadWarn = append(loadWarn, omitWarn...)
			e.setBugExtensions(hostPaths(hosts), specs, rs)
			reg = spawned
		}
	}
	if e.bugExts == nil {
		e.setBugExtensions(nil, nil, rs)
	}
	e.setExtLoadWarnings(loadWarn)
	e.Tools = reg
	e.applyProviders()
	e.rebuildCommands()
	e.bindExtensionHooks()
	e.wireTelemetry()
	if fn := e.bindStream(e.Provider); fn != nil {
		e.Stream = fn
	}
	e.applyVirtualModels()
	e.wrapVirtualRoute()
	e.restoreSessionSelection()

	if emitStart {
		e.DispatchEvent(ctx, "session_start", map[string]any{
			"sessionId": e.sessionID(),
			"cwd":       e.Opts.Cwd,
			"reason":    "reload",
		})
		e.extendResourcesFromExtensions(ctx, "reload")
	}
	e.resetActiveToolsAfterReload(prevActive, prevRegistered, prevDefault)
	e.rebuildSystemPrompt()
	return loadErr
}

// PersistTranscript writes new agent messages to the session file.
func (e *Engine) PersistTranscript(msgs []agent.Msg) {
	if e.Opts.Session == nil {
		return
	}
	if e.persisted > len(msgs) {
		e.persisted = 0
	}
	for _, msg := range msgs[e.persisted:] {
		var (
			entry *session.Entry
			err   error
		)
		switch msg.Role {
		case agent.RoleAssistant:
			entry, err = e.Opts.Session.AppendMessage("assistant", msg.Assistant)
		case agent.RoleToolResult:
			payload := map[string]any{
				"role": "toolResult", "toolName": msg.ToolName, "toolCallId": msg.ToolCallID,
				"content": msg.Text, "isError": msg.IsError,
			}
			if len(msg.AddedToolNames) > 0 {
				payload["addedToolNames"] = msg.AddedToolNames
			}
			if msg.Usage != nil {
				payload["usage"] = msg.Usage
			}
			if msg.NestedCalls != nil {
				payload["nestedCalls"] = msg.NestedCalls
			}
			if len(msg.Structured) > 0 {
				payload["structuredContent"] = json.RawMessage(msg.Structured)
			}
			if len(msg.Details) > 0 {
				payload["details"] = json.RawMessage(msg.Details)
			}
			putDuration(payload, msg.DurationMs)
			entry, err = e.Opts.Session.AppendMessage("toolResult", payload)
		default:
			entry, err = e.Opts.Session.AppendMessage("user", userSessionPayload(msg.Text, msg.Images))
		}
		if err == nil && entry != nil {
			e.recordEntry(entry, nil)
		}
	}
	e.persisted = len(msgs)
}

// persistPendingUsers writes user messages that are already in history but not
// yet on disk, before the provider is called. A non-user in that suffix means
// the prefix index no longer lines up (for example after compaction shrinks
// history), so the turn-end persist keeps those lines.
func (e *Engine) persistPendingUsers(history []ai.Message) {
	if e == nil {
		return
	}
	defer func() {
		e.mu.Lock()
		e.skipPersist = nil
		e.mu.Unlock()
	}()
	if e.Opts.Session == nil || e.persisted > len(history) {
		return
	}
	pending := history[e.persisted:]
	for _, m := range pending {
		if m.Role != ai.RoleUser {
			return
		}
	}
	for _, m := range pending {
		if len(m.Images) == 0 && e.consumeSkipPersist(m.Content) {
			e.persisted++
			continue
		}
		entry, err := e.Opts.Session.AppendMessage("user", userSessionPayload(m.Content, m.Images))
		if err != nil || entry == nil {
			return
		}
		e.recordEntry(entry, nil)
		e.persisted++
	}
}

func userSessionPayload(text string, images []ai.ImageContent) map[string]any {
	payload := map[string]any{"role": "user", "content": text}
	if len(images) > 0 {
		payload["content"] = agent.UserContentBlocks(text, images)
	}
	return payload
}

// CycleModel steps through --models or the catalog (ctrl+p).
func (e *Engine) CycleModel(backward bool) (models.Spec, bool) {
	scoped := e.Scoped
	if len(scoped) == 0 {
		for _, m := range e.sessionModels(e.mergeVirtual(models.Catalog())) {
			scoped = append(scoped, models.Spec{Model: m})
		}
	}
	next, ok := models.Cycle(e.Opts.Config.ResolvedProvider(), e.Opts.Config.ResolvedModel(), scoped, backward)
	if !ok {
		return models.Spec{}, false
	}
	e.ApplyModel(next.Provider, next.ID, next.Thinking)
	return next, true
}

// SetScopedModels replaces the Ctrl+P cycle list. An empty slice means implicit-all.
func (e *Engine) SetScopedModels(specs []models.Spec) {
	e.Scoped = append([]models.Spec(nil), specs...)
}

// PersistEnabledModels writes settings.json enabledModels.
// A nil pointer deletes the key (all enabled). A non-nil slice (including empty) is written as-is.
func (e *Engine) PersistEnabledModels(patterns *[]string) error {
	apply := func(c *config.Config) {
		if patterns == nil {
			c.EnabledModels = nil
			return
		}
		c.EnabledModels = append([]string{}, (*patterns)...)
	}
	apply(&e.Opts.Config)
	if e.Opts.UserConfig != nil {
		apply(e.Opts.UserConfig)
	}
	if e.Opts.AgentDir == "" {
		return nil
	}
	return config.Save(e.Opts.AgentDir, e.persistableConfig())
}

// CycleThinking steps thinking levels (shift+tab).
func (e *Engine) CycleThinking() string {
	level, _ := e.CycleThinkingOK()
	return level
}

// CycleThinkingOK cycles thinking for reasoning models. ok is false when the
// current model does not support thinking.
func (e *Engine) CycleThinkingOK() (string, bool) {
	m := e.currentModel()
	if !m.SupportsReasoning() {
		return e.Opts.Config.Thinking, false
	}
	cur := models.ClampThinking(e.Opts.Config.Thinking, m)
	next := models.NextThinkingLevelIn(cur, m.ThinkingLevelsFor())
	return e.SetThinkingLevel(next, false), true
}

// SetThinkingLevel clamps and applies a thinking level. persist writes settings.json.
func (e *Engine) SetThinkingLevel(level string, persist bool) string {
	m := e.currentModel()
	effective := models.ClampThinking(level, m)
	if !m.SupportsReasoning() {
		effective = "off"
	}
	prev := e.Opts.Config.Thinking
	e.Opts.Config.Thinking = effective
	if persist {
		e.Opts.Config.DefaultThinkingLevel = level
		if e.Opts.UserConfig != nil {
			e.Opts.UserConfig.Thinking = effective
			e.Opts.UserConfig.DefaultThinkingLevel = level
		}
	}
	if effective != prev {
		if e.Opts.Session != nil {
			entry, err := e.Opts.Session.AppendThinkingLevelChange(effective)
			e.recordEntry(entry, err)
		}
		e.DispatchEvent(context.Background(), "thinking_level_select", map[string]any{
			"level": effective, "previousLevel": prev,
		})
	}
	return effective
}

// ApplyModel sets the session provider/model without writing settings.json.
func (e *Engine) ApplyModel(provider, id, thinking string) {
	e.setModel(provider, id, thinking, false)
}

// PersistModel applies the model and writes it as the saved default.
func (e *Engine) PersistModel(provider, id, thinking string) error {
	e.setModel(provider, id, thinking, true)
	if e.Opts.AgentDir == "" {
		return nil
	}
	return config.Save(e.Opts.AgentDir, e.persistableConfig())
}

func (e *Engine) persistableConfig() config.Config {
	if e.Opts.UserConfig != nil {
		return *e.Opts.UserConfig
	}
	return e.Opts.Config
}

// RefreshSessionConfig rebuilds Config from UserConfig plus trusted project overlay.
func (e *Engine) RefreshSessionConfig() {
	if e.Opts.UserConfig == nil {
		return
	}
	applied, err := config.ApplyProject(*e.Opts.UserConfig, e.Opts.Cwd, e.Opts.ProjectTrusted)
	if err != nil {
		e.Opts.Config = *e.Opts.UserConfig
		return
	}
	e.Opts.Config = applied
}

func (e *Engine) setModel(provider, id, thinking string, persist bool) {
	prevProvider := e.Provider
	prevID := e.Opts.Config.ResolvedModel()
	if provider != "" {
		e.Provider = provider
		e.Opts.Config.Provider = provider
		if persist {
			e.Opts.Config.DefaultProvider = provider
			if e.Opts.UserConfig != nil {
				e.Opts.UserConfig.Provider = provider
				e.Opts.UserConfig.DefaultProvider = provider
			}
		}
		if e.Opts.AgentDir != "" {
			if fn := e.bindStream(provider); fn != nil {
				e.assignBaseStream(fn)
			}
		}
		e.wrapVirtualRoute()
	}
	if id != "" {
		e.Opts.Config.Model = id
		if persist {
			e.Opts.Config.DefaultModel = id
			if e.Opts.UserConfig != nil {
				e.Opts.UserConfig.Model = id
				e.Opts.UserConfig.DefaultModel = id
			}
		}
	}
	if thinking != "" {
		e.SetThinkingLevel(thinking, persist)
	} else if lvl := e.Opts.Config.ModelThinkingLevel(e.Provider, e.Opts.Config.ResolvedModel()); lvl != "" {
		e.SetThinkingLevel(lvl, persist)
	} else {
		e.SetThinkingLevel(e.Opts.Config.Thinking, persist)
	}
	if e.Provider != prevProvider || e.Opts.Config.ResolvedModel() != prevID {
		if e.Opts.Session != nil {
			entry, err := e.Opts.Session.AppendModelChange(e.Provider, e.Opts.Config.ResolvedModel())
			e.recordEntry(entry, err)
		}
		e.DispatchEvent(context.Background(), "model_select", map[string]any{
			"provider": e.Provider, "modelId": e.Opts.Config.ResolvedModel(),
			"previousProvider": prevProvider, "previousModelId": prevID,
		})
	}
}

// PersistThinking writes the thinking level as the saved default.
func (e *Engine) PersistThinking(level string) error {
	level = strings.TrimSpace(level)
	if level == "" {
		return nil
	}
	e.SetThinkingLevel(level, true)
	if e.Opts.AgentDir == "" {
		return nil
	}
	return config.Save(e.Opts.AgentDir, e.persistableConfig())
}

// PrintText runs one prompt and writes its settled text the way pi v1.3.0
// text mode does: only the last message, after the run finishes.
func (e *Engine) PrintText(ctx context.Context, out io.Writer, history []ai.Message, user string, images []ai.ImageContent) error {
	return WritePrintText(out, e.RunPrintPrompt(ctx, history, user, images))
}

// RunPrintPrompt runs one text-mode prompt, including settle continuation,
// and writes nothing. Assistant stop reasons stay on the returned transcript.
func (e *Engine) RunPrintPrompt(ctx context.Context, history []ai.Message, user string, images []ai.ImageContent) []agent.Msg {
	ctx, cancel := context.WithCancel(ctx)
	cancel = e.SetRunAbort(cancel)
	defer func() {
		cancel()
		e.SetRunAbort(nil)
	}()
	e.BeginUserRun()
	hist := history
	first := true
	var last []agent.Msg
	for {
		var stream *agent.Stream
		if first {
			stream = e.RunPrompt(ctx, hist, user, images)
			first = false
		} else {
			stream = e.Continue(ctx, hist)
		}
		for ev := range stream.Events() {
			if ev.Type == agent.EventAgentEnd {
				last = ev.Messages
			}
		}
		e.PersistTranscript(last)
		cont := e.BeforeSettle(ctx)
		if printTerminalFailed(last) {
			if cont {
				e.DispatchEvent(settleNotifyCtx(ctx), "agent_settled", e.agentSettledPayload(ctx))
				e.finishUserRun()
			}
			return last
		}
		if !cont {
			return last
		}
		hist = e.History()
	}
}

// WritePrintText writes pi v1.3.0 text-mode output for one settled transcript.
// Only the last message is considered. Text blocks are written to out, each
// followed by a newline. An error or abort leaves out untouched and returns
// the error sentence. A length stop writes the text blocks and returns
// ErrOutputLimit.
func WritePrintText(out io.Writer, last []agent.Msg) error {
	a := terminalAssistant(last)
	if a == nil {
		return nil
	}
	if a.StopReason == ai.StopError || a.StopReason == ai.StopAborted {
		msg := a.ErrorMessage
		if msg == "" {
			msg = "Request " + string(a.StopReason)
		}
		return fmt.Errorf("%s", msg)
	}
	for _, c := range a.Content {
		if c == nil || c.Type != ai.KindText {
			continue
		}
		if _, err := fmt.Fprintf(out, "%s\n", c.Text); err != nil {
			return err
		}
	}
	if a.StopReason == ai.StopLength {
		return ErrOutputLimit
	}
	return nil
}

func terminalAssistant(last []agent.Msg) *ai.AssistantMessage {
	if len(last) == 0 {
		return nil
	}
	m := last[len(last)-1]
	if m.Role != agent.RoleAssistant {
		return nil
	}
	return m.Assistant
}

func printTerminalFailed(last []agent.Msg) bool {
	a := terminalAssistant(last)
	return a != nil && (a.StopReason == ai.StopError || a.StopReason == ai.StopAborted)
}

// WriteSessionHeader writes the session JSONL header as one JSON object.
func (e *Engine) WriteSessionHeader(out io.Writer) error {
	if e.Opts.Session == nil {
		return nil
	}
	return json.NewEncoder(out).Encode(e.Opts.Session.Header())
}

// outputLimitError is the print-mode failure for a final reply cut off at the
// model's output token limit. The sentence matches pi v1.3.0.
type outputLimitError struct{}

func (outputLimitError) Error() string {
	return "Response was truncated: the model reached its output token limit."
}

// ErrOutputLimit is returned by WritePrintText when the settled assistant reply
// stopped because it hit the output token limit. JSON mode does not return it.
var ErrOutputLimit error = outputLimitError{}

func printStopErr(last []agent.Msg) error {
	for i := len(last) - 1; i >= 0; i-- {
		a := last[i].Assistant
		if a == nil {
			continue
		}
		if a.StopReason == ai.StopError || a.StopReason == ai.StopAborted {
			msg := strings.TrimSpace(a.ErrorMessage)
			if msg == "" {
				msg = "Request " + string(a.StopReason)
			}
			return fmt.Errorf("%s", msg)
		}
		return nil
	}
	return nil
}

// PrintJSON writes NDJSON agent events (--mode json).
func (e *Engine) PrintJSON(ctx context.Context, out io.Writer, history []ai.Message, user string, images []ai.ImageContent) error {
	return e.printJSON(ctx, out, history, user, images, true)
}

func (e *Engine) printJSON(ctx context.Context, out io.Writer, history []ai.Message, user string, images []ai.ImageContent, prepare bool) error {
	ctx, cancel := context.WithCancel(ctx)
	cancel = e.SetRunAbort(cancel)
	defer func() {
		cancel()
		e.SetRunAbort(nil)
	}()
	enc := json.NewEncoder(out)
	e.sessionEventMu.Lock()
	write := e.onSessionEvent
	e.sessionEventMu.Unlock()
	if write == nil {
		// The agent loop emits session entries from its own goroutine while
		// this loop encodes events. Encoder.Encode is not concurrency-safe,
		// and a torn Write splits a JSONL line.
		var mu sync.Mutex
		write = func(v any) {
			mu.Lock()
			defer mu.Unlock()
			_ = enc.Encode(v)
		}
		e.sessionEventMu.Lock()
		prev := e.onSessionEvent
		e.sessionEventMu.Unlock()
		e.setSessionEventListener(write)
		defer e.setSessionEventListener(prev)
	}
	e.BeginUserRun()
	e.retryAttempt = 0
	hist := history
	continued := false
	prefixLen := 0
	var last []agent.Msg
	for {
		var stream *agent.Stream
		if !continued {
			stream = e.runPrompt(ctx, hist, user, images, prepare)
		} else {
			stream = e.runLoop(ctx, hist, nil)
		}
		for ev := range stream.Events() {
			if ev.Type == agent.EventMessageEnd && ev.Assistant != nil &&
				ev.Assistant.StopReason != ai.StopError && e.retryAttempt > 0 {
				e.emitSession(map[string]any{
					"type":    "auto_retry_end",
					"success": true,
					"attempt": e.retryAttempt,
				})
				e.retryAttempt = 0
			}
			if ev.Type == agent.EventAgentEnd {
				ev.WillRetry = e.willRetryAfterAgentEnd(ev)
			}
			payload, err := agent.ToJSON(ev)
			if err != nil {
				return err
			}
			write(payload)
			if ev.Type == agent.EventAgentEnd {
				last = ev.Messages
			}
		}
		if continued {
			if prefixLen > len(last) {
				prefixLen = len(last)
			}
			e.persisted = 0
			e.PersistTranscript(last[prefixLen:])
		} else {
			e.PersistTranscript(last)
		}
		// A cancel settles this run. Overflow recovery and auto-retry are further
		// provider requests, so they are skipped the same way as continue.
		if !e.runWasAborted(ctx) && e.prepareOverflow(ctx, last) {
			hist = stripLastAssistant(last)
			prefixLen = len(hist)
			continued = true
			continue
		}
		if !e.runWasAborted(ctx) && e.prepareRetry(ctx, last) {
			hist = stripLastAssistant(last)
			prefixLen = len(hist)
			continued = true
			continue
		}
		if e.BeforeSettle(ctx) {
			hist = e.History()
			prefixLen = len(hist)
			continued = true
			continue
		}
		break
	}
	write(map[string]any{"type": "agent_settled", "aborted": e.runWasAborted(ctx)})
	return printStopErr(last)
}

func boundStream(agentDir, provider, transport string) ai.StreamFn {
	if provider == "" {
		return nil
	}
	p, ok := auth.Lookup(provider)
	if !ok {
		return nil
	}
	store := auth.Open(agentDir)
	stream := func(key, base string, headers map[string]string) ai.StreamFn {
		return ai.StreamFor(provider, ai.ClientConfig{APIKey: key, BaseURL: base, Headers: headers, Transport: transport})
	}
	return func(ctx context.Context, reqCtx ai.Context, opts ai.Options) (*ai.EventStream, error) {
		res, err := auth.Resolve(ctx, store, p, auth.ResolveOpts{})
		if err != nil {
			if auth.IsFederationError(err) || auth.IsModelsJSONError(err) {
				return nil, err
			}
			return stream("", "", nil)(ctx, reqCtx, opts)
		}
		if res == nil {
			key := auth.APIKey(agentDir, provider)
			if key == "" {
				if auth.CheckAuth(store, provider) != nil {
					return stream("", "", nil)(ctx, reqCtx, opts)
				}
				return ai.EchoStreamFn()(ctx, reqCtx, opts)
			}
			return stream(key, "", nil)(ctx, reqCtx, opts)
		}
		key := res.Auth.APIKey
		if key == "" {
			key = auth.Secret(res)
		}
		if key == "" && len(res.Auth.Headers) == 0 {
			if auth.CheckAuth(store, provider) == nil {
				return ai.EchoStreamFn()(ctx, reqCtx, opts)
			}
		}
		return stream(key, res.Auth.BaseURL, res.Auth.Headers)(ctx, reqCtx, opts)
	}
}
