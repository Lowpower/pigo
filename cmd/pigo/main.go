package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/Lowpower/pigo/internal/bugreport"

	"github.com/spf13/cobra"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/codemode"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/migrate"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/sandbox"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/shell"
	"github.com/Lowpower/pigo/internal/tui"
	"github.com/Lowpower/pigo/internal/version"
)

func main() {
	codemode.DispatchWorker()
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		cwd, _ := os.Getwd()
		bugreport.RecordCrash("", bugreport.CrashInput{
			Kind:  bugreport.KindUncaught,
			Err:   rec,
			Stack: string(debug.Stack()),
			Cwd:   cwd,
		})
		fmt.Fprintf(os.Stderr, "pigo panicked: %v\n", rec)
		os.Exit(2)
	}()
	expanded := expandShortFlags(os.Args[1:])
	rest, unknown := peelUnknownFlags(expanded)
	extraFlags = unknown
	os.Args = append([]string{os.Args[0]}, rest...)
	if err := newRootCmd().Execute(); err != nil {
		os.Exit(exitStatus(err))
	}
}

type cliFlags struct {
	print           bool
	mode            string
	prompt          string
	configDir       string
	continueSession bool
	resume          bool
	sessionPath     string
	noSession       bool
	provider        string
	model           string
	thinking        string
	systemPrompt    string
	appendSystem    []string
	noContextFiles  bool
	noSkills        bool
	skills          []string
	noTools         bool
	tools           string
	excludeTools    string
	extension       []string
	noExtensions    bool
	theme           string
	themePaths      []string
	noThemes        bool
	listModels      bool
	listModelsQuery string
	offline         bool
	export          string
	fork            string
	sessionID       string
	name            string
	apiKey          string
	noBuiltinTools  bool
	noMCP           bool
	modelsFlag      string
	promptTemplates []string
	noPromptTpls    bool
	tuiMode         string
	noSandbox       bool
	approve         bool
	noApprove       bool
	sessionDir      string
	verbose         bool
}

func newRootCmd() *cobra.Command {
	var f cliFlags

	cmd := &cobra.Command{
		Use:   "pigo [prompt...]",
		Short: "pigo — a coding agent",
		Long: `pigo — a coding agent

Environment:
  PIGO_CODING_AGENT_DIR           Agent config directory
  PIGO_CODING_AGENT_SESSION_DIR   Session storage directory (overridden by --session-dir)
  PIGO_TELEMETRY                  Override install ping and span export (1/true/yes or 0/false/no)
  PIGO_TELEMETRY_JSONL            Write finished spans as JSONL to stderr (1/true/yes)
  OTEL_EXPORTER_OTLP_ENDPOINT     Built-in OTLP/HTTP JSON traces (appends /v1/traces)
  PIGO_OFFLINE                    Skip network at startup (also set by --offline)
  PIGO_SHARE_VIEWER_URL           Base URL for /share viewer
  PIGO_OAUTH_CALLBACK_HOST        OAuth callback bind host (default 127.0.0.1)
  PIGO_SERVER_LISTEN              Default unix:// address for pigo server --listen
  PIGO_SERVER_CONNECT             Default unix:// address for pigo client --connect
`,
		SilenceUsage: true,
		Args:         cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return finishCoded(cmd, runRoot(cmd, args, f))
		},
	}

	cmd.Flags().BoolVarP(&f.print, "print", "p", false, "run non-interactively")
	cmd.Flags().StringVar(&f.mode, "mode", "", "output mode: text|json|rpc (json and rpc stick; text follows the TTY)")
	cmd.Flags().StringVar(&f.prompt, "prompt", "", "prompt text (alias of positional args)")
	cmd.Flags().StringVar(&f.configDir, "config-dir", "", "agent dir (default ~/.pigo/agent; env PIGO_CODING_AGENT_DIR)")
	cmd.Flags().BoolVarP(&f.continueSession, "continue", "c", false, "continue the most recent session in this directory")
	cmd.Flags().BoolVarP(&f.resume, "resume", "r", false, "resume a session (opens picker in interactive mode)")
	cmd.Flags().StringVar(&f.sessionPath, "session", "", "session file path or id")
	cmd.Flags().BoolVar(&f.noSession, "no-session", false, "do not persist a session")
	cmd.Flags().StringVar(&f.provider, "provider", "", "provider id")
	cmd.Flags().StringVar(&f.model, "model", "", "model id")
	cmd.Flags().StringVar(&f.thinking, "thinking", "", "thinking level: off|minimal|low|medium|high|xhigh|max")
	cmd.Flags().StringVar(&f.systemPrompt, "system-prompt", "", "replace the default system prompt (text or file path)")
	cmd.Flags().StringArrayVar(&f.appendSystem, "append-system-prompt", nil, "append text or file contents to the system prompt (repeatable)")
	cmd.Flags().BoolVarP(&f.noContextFiles, "no-context-files", "", false, "skip AGENTS.md / CLAUDE.md")
	cmd.Flags().BoolVar(&f.noSkills, "no-skills", false, "disable skill discovery")
	cmd.Flags().StringArrayVar(&f.skills, "skill", nil, "extra skill path (repeatable)")
	cmd.Flags().BoolVar(&f.noTools, "no-tools", false, "disable all tools")
	cmd.Flags().StringVarP(&f.tools, "tools", "t", "", "tools to enable: a,b replaces the default, +a,-b adjusts it, * matches")
	cmd.Flags().StringVar(&f.excludeTools, "exclude-tools", "", "tool names or * patterns to disable")
	cmd.Flags().StringArrayVarP(&f.extension, "extension", "e", nil, "extension to load (path, npm:<pkg>, git:<url>, or builtin:<name>; repeatable)")
	cmd.Flags().BoolVar(&f.noExtensions, "no-extensions", false, "skip extension auto-discovery and built-in extensions (explicit -e still loads)")
	cmd.Flags().StringVar(&f.theme, "use-theme", "", "theme name for this run (does not write settings)")
	cmd.Flags().StringArrayVar(&f.themePaths, "theme", nil, "load a theme file or directory (repeatable)")
	cmd.Flags().BoolVar(&f.noThemes, "no-themes", false, "disable theme discovery")
	cmd.Flags().BoolVar(&f.listModels, "list-models", false, "list known models and exit")
	cmd.Flags().StringVar(&f.listModelsQuery, "list-models-query", "", "filter --list-models")
	cmd.Flags().BoolVar(&f.offline, "offline", false, "skip network at startup (sets PIGO_OFFLINE=1)")
	cmd.Flags().StringVar(&f.export, "export", "", "export a session JSONL to HTML and exit")
	cmd.Flags().StringVar(&f.fork, "fork", "", "fork session file or id into a new session")
	cmd.Flags().StringVar(&f.sessionID, "session-id", "", "use exact project session id, creating it if missing")
	cmd.Flags().StringVarP(&f.name, "name", "n", "", "set session display name")
	cmd.Flags().StringVar(&f.apiKey, "api-key", "", "API key for this process (does not persist or enter the environment)")
	cmd.Flags().BoolVar(&f.noBuiltinTools, "no-builtin-tools", false, "disable built-in tools (extensions still load)")
	cmd.Flags().BoolVar(&f.noMCP, "no-mcp", false, "do not load MCP servers for this run")
	cmd.Flags().StringVar(&f.modelsFlag, "models", "", "comma-separated model patterns for Ctrl+P cycling")
	cmd.Flags().StringArrayVar(&f.promptTemplates, "prompt-template", nil, "load a prompt template file or directory")
	cmd.Flags().BoolVar(&f.noPromptTpls, "no-prompt-templates", false, "disable prompt template discovery")
	cmd.Flags().StringVar(&f.tuiMode, "tui-mode", "", "TUI layout: regular|fullscreen")
	cmd.Flags().BoolVar(&f.noSandbox, "no-sandbox", false, "disable OS sandbox wrapping and Docker tool isolation")
	cmd.Flags().BoolVarP(&f.approve, "approve", "a", false, "trust project-local files for this run")
	cmd.Flags().BoolVar(&f.noApprove, "no-approve", false, "ignore project-local files for this run")
	cmd.Flags().StringVar(&f.sessionDir, "session-dir", "", "directory for session storage and lookup")
	cmd.Flags().BoolVar(&f.verbose, "verbose", false, "force verbose startup (overrides quietStartup)")
	cmd.Flags().BoolP("version", "v", false, "print version and exit")

	cmd.AddCommand(newAuthCmd(), newConfigCmd(), newServerCmd(), newClientCmd(), newEvalCmd(), newMCPCmd())
	addPackageCommands(cmd)
	return cmd
}

func runRoot(cmd *cobra.Command, args []string, f cliFlags) error {
	if os.Getenv("AI_AGENT") == "" {
		_ = os.Setenv("AI_AGENT", "pigo")
	}
	if v, _ := cmd.Flags().GetBool("version"); v {
		fmt.Fprintf(cmd.OutOrStdout(), "pigo %s\n", version.Version)
		return nil
	}
	if f.provider != "" && strings.TrimSpace(f.model) == "" {
		return fmt.Errorf("--provider requires --model (for example: --provider %s --model <model>)", f.provider)
	}
	if f.offline {
		_ = os.Setenv("PIGO_OFFLINE", "1")
	}
	agentDir := f.configDir
	if agentDir == "" {
		agentDir = config.DefaultConfigDir()
	}
	bugreport.SetCrashAgentDir(agentDir)
	sandbox.SetAgentDir(agentDir)
	sandbox.SetNoSandbox(f.noSandbox)
	if f.thinking != "" && !models.IsThinkingLevel(f.thinking) {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: Invalid thinking level %q. Valid values: %s\n", f.thinking, strings.Join(models.ThinkingLevels, ", "))
		f.thinking = ""
	}
	fileCfg, err := config.Load(agentDir)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	cfg := fileCfg
	shell.SetPath(cfg.ShellPath)
	if f.provider != "" {
		cfg.Provider, cfg.DefaultProvider = f.provider, f.provider
	}
	if f.model != "" {
		applyModelSpec(&cfg.DefaultProvider, &cfg.DefaultModel, &cfg.Thinking, f.model)
		cfg.Provider, cfg.Model = cfg.DefaultProvider, cfg.DefaultModel
	}
	if f.thinking != "" {
		cfg.Thinking = f.thinking
	}
	if f.theme != "" {
		cfg.Theme = f.theme
	}
	if f.tuiMode != "" {
		switch strings.ToLower(strings.TrimSpace(f.tuiMode)) {
		case "regular", "fullscreen":
			cfg.TUIMode = strings.ToLower(strings.TrimSpace(f.tuiMode))
		default:
			return fmt.Errorf("--tui-mode requires regular or fullscreen")
		}
	}
	if f.verbose {
		cfg.QuietStartupFlag = false
	}
	apiKeyProvider := ""
	if f.apiKey != "" {
		apiKeyProvider = cfg.ResolvedProvider()
		auth.SetProcessAPIKey(apiKeyProvider, f.apiKey)
	}
	auth.ApplyEnv(agentDir)
	cwd, _ := os.Getwd()
	mig := migrate.Run(cwd, agentDir)
	for _, w := range mig.Warnings {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}
	offline := f.offline || os.Getenv("PIGO_OFFLINE") != ""
	catalogURL := ""
	if !offline {
		catalogURL = models.DefaultCatalogBaseURL()
	}
	if err := models.PrepareSessionCatalog(agentDir, catalogURL, offline, f.listModels); err != nil {
		return fmt.Errorf("models.json: %w", err)
	}
	auth.RegisterUserJSON()
	if f.listModels {
		q := f.listModelsQuery
		if q == "" && len(args) > 0 {
			q = args[0]
		}
		ids := auth.AuthenticatedIDs(auth.Open(agentDir))
		listed := models.SearchIn(models.Available(ids), q)
		models.SortModelsForList(listed)
		for _, m := range listed {
			fmt.Fprintf(cmd.OutOrStdout(), "%s/%s\t%s\n", m.Provider, m.ID, m.API)
		}
		return nil
	}

	if f.export != "" {
		outPath := ""
		if len(args) > 0 {
			outPath = args[0]
		}
		path, err := session.ExportHTMLFileWith(f.export, session.HTMLOptions{
			OutputPath: outPath,
			ThemeName:  cfg.Theme,
		})
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Exported to: %s\n", path)
		return nil
	}

	var override *bool
	if f.approve {
		v := true
		override = &v
	} else if f.noApprove {
		v := false
		override = &v
	}
	// Session lookup uses the user settings directory. Project settings are
	// applied only after the session cwd is known.
	sessionDir := resolveSessionDir(f.sessionDir, fileCfg.SessionDir, "")

	msgs, files := splitPromptArgs(args)
	if f.prompt != "" {
		msgs = append([]string{f.prompt}, msgs...)
	}
	if err := rejectRPCAtFiles(f.mode, files); err != nil {
		return err
	}
	fileText := ""
	var promptImages []ai.ImageContent
	if len(files) > 0 {
		inline, images, err := inlineFiles(cwd, files)
		if err != nil {
			return err
		}
		fileText = inline
		promptImages = images
	}

	mode, err := resolveAppMode(f.mode, f.print, isTTY(), config.StdoutIsTTY())
	if err != nil {
		return err
	}

	pick, err := selectStartupSession(cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr(), f, cwd, agentDir, sessionDir, mode)
	if errors.Is(err, errStartupAbort) {
		return nil
	}
	if err != nil {
		return err
	}
	sess := pick.sess
	effective := pick.cwd
	userCfg := fileCfg

	stdinContent := ""
	if mode != "rpc" {
		stdinContent = readPipedStdin()
		mode = notePipedStdin(mode, stdinContent)
	}
	prompt, restMsgs := buildInitialMessage(stdinContent, fileText, msgs)

	systemPrompt := resolvePromptInput(f.systemPrompt)
	appendSystem := make([]string, 0, len(f.appendSystem))
	for _, s := range f.appendSystem {
		appendSystem = append(appendSystem, resolvePromptInput(s))
	}

	cliProvider, cliModel, err := resolveRootModel(agentDir, &cfg, f.provider, f.model, f.apiKey != "", f.thinking, cmd.ErrOrStderr())
	if err != nil {
		if apiKeyProvider != "" {
			auth.ClearProcessAPIKey(apiKeyProvider)
		}
		return err
	}
	if f.apiKey != "" && cliProvider != "" && cliProvider != apiKeyProvider {
		auth.ClearProcessAPIKey(apiKeyProvider)
		auth.SetProcessAPIKey(cliProvider, f.apiKey)
	}

	f.skills = absFromLaunch(cwd, f.skills)
	f.extension = absFromLaunch(cwd, f.extension)
	f.promptTemplates = absFromLaunch(cwd, f.promptTemplates)
	f.themePaths = absFromLaunch(cwd, f.themePaths)
	if err := os.Chdir(effective); err != nil {
		return fmt.Errorf("chdir: %w", err)
	}

	exts := f.extension

	var trustPrompt runtime.TrustPromptFunc
	if mode == "interactive" {
		trustPrompt = tui.PromptProjectTrust
	}
	eng, err := runtime.New(cmd.Context(), runtime.Options{
		Config:         cfg,
		UserConfig:     &userCfg,
		Cwd:            effective,
		AgentDir:       agentDir,
		Session:        sess,
		SystemPrompt:   systemPrompt,
		AppendSystem:   appendSystem,
		NoContextFiles: f.noContextFiles,
		NoSkills:       f.noSkills,
		SkillPaths:     f.skills,
		NoTools:        f.noTools,
		NoBuiltinTools: f.noBuiltinTools,
		NoMCP:          f.noMCP,
		ToolAllow:      splitCSV(f.tools),
		ToolDeny:       splitCSV(f.excludeTools),
		CLIExtensions:  exts,
		NoExtensions:   f.noExtensions,
		ResolveTrust:   true,
		TrustPrompt:    trustPrompt,
		TrustOverride:  override,
		TrustDefault:   fileCfg.ProjectTrustDefault(),
		NoPromptTpls:   f.noPromptTpls,
		PromptPaths:    f.promptTemplates,
		ThemePaths:     f.themePaths,
		NoThemes:       f.noThemes,
		Models:         splitCSV(f.modelsFlag),
		CLIProvider:    cliProvider,
		CLIModel:       cliModel,
		CLIThinking:    f.thinking,
		Continuing:     f.continueSession || f.resume,
		CatalogBaseURL: catalogURL,
		Offline:        f.offline,
		SessionDir:     sessionDir,
		UnknownFlags:   extraFlags,
		BuiltinFlags:   builtinFlagNames(),
		InputSource:    inputSource(mode),
	})
	if err != nil {
		return err
	}
	cfg = eng.Opts.Config
	if f.theme != "" {
		cfg.Theme = f.theme
	}
	if f.tuiMode != "" {
		cfg.TUIMode = strings.ToLower(strings.TrimSpace(f.tuiMode))
	}
	if f.verbose {
		cfg.QuietStartupFlag = false
	}
	eng.Opts.Config = cfg
	for _, w := range eng.PromptTemplateWarnings() {
		fmt.Fprintln(cmd.ErrOrStderr(), w)
	}
	for _, w := range eng.ModelWarnings() {
		fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", w)
	}
	if mode != "interactive" {
		for _, w := range eng.SkillWarnings() {
			fmt.Fprintln(cmd.ErrOrStderr(), w)
		}
		for _, w := range eng.ExtensionWarnings() {
			fmt.Fprintln(cmd.ErrOrStderr(), w)
		}
	}
	ctx, stopSignals := watchShutdownSignals(cmd.Context())
	defer stopSignals()
	defer eng.Shutdown()
	if leftover := eng.UnclaimedFlags(); len(leftover) > 0 {
		return fmt.Errorf("%s", formatUnclaimed(leftover))
	}

	out := cmd.OutOrStdout()
	history := eng.History()
	switch mode {
	case "interactive":
		startup := interactiveStartup(prompt, restMsgs, promptImages)
		if tui.ShouldOpenResumePicker(mode, f.resume, f.sessionID, f.sessionPath, f.fork, f.noSession) {
			return finishSignalExit(ctx, tui.RunEngineResumePicker(ctx, cfg, eng, startup))
		}
		return finishSignalExit(ctx, tui.RunEngine(ctx, cfg, eng, startup))
	case "text", "print":
		prompts := printPrompts(prompt, restMsgs, len(promptImages) > 0)
		if len(prompts) == 0 {
			fmt.Fprintf(out, "provider=%s model=%s theme=%s\n", cfg.ResolvedProvider(), cfg.ResolvedModel(), cfg.Theme)
			return nil
		}
		hist := history
		var last []agent.Msg
		for i, p := range prompts {
			last = eng.RunPrintPrompt(ctx, hist, p, promptImagesFor(i, promptImages))
			hist = eng.History()
		}
		return finishSignalExit(ctx, finishPrintStatus(cmd, runtime.WritePrintText(out, last)))
	case "json":
		prompts := printPrompts(prompt, restMsgs, len(promptImages) > 0)
		if len(prompts) == 0 {
			return fmt.Errorf("--mode json requires a prompt")
		}
		if err := eng.WriteSessionHeader(out); err != nil {
			return err
		}
		hist := history
		for i, p := range prompts {
			if err := eng.PrintJSON(ctx, out, hist, p, promptImagesFor(i, promptImages)); err != nil {
				return err
			}
			hist = eng.History()
		}
		return finishSignalExit(ctx, nil)
	case "rpc":
		return finishSignalExit(ctx, eng.ServeRPC(ctx, cmd.InOrStdin(), out))
	default:
		return fmt.Errorf("unknown --mode %q (want: text|json|rpc)", mode)
	}
}

// resolveRootModel turns --model into one provider and id before startup.
// A catalog miss with a known provider keeps that custom id and warns.
// Several providers, an unknown provider, or a miss that names no provider is an error.
func resolveRootModel(agentDir string, cfg *config.Config, providerFlag, modelFlag string, inlineAPIKey bool, thinkingFlag string, stderr io.Writer) (string, string, error) {
	cliProvider := providerFlag
	if strings.TrimSpace(modelFlag) == "" {
		return cliProvider, "", nil
	}
	res, err := models.ResolveCLIModel(models.CLIModelRequest{
		Text:          modelFlag,
		Provider:      providerFlag,
		Authenticated: auth.AuthenticatedIDs(auth.Open(agentDir)),
		InlineAPIKey:  inlineAPIKey,
	})
	if err != nil {
		return "", "", err
	}
	if !res.Found {
		if res.Custom == nil {
			return "", "", fmt.Errorf("Model %q not found. Use --list-models to see available models.", strings.TrimSpace(modelFlag)) //nolint:revive,staticcheck // pi CLI text
		}
		id := res.Custom.ModelID
		if strings.TrimSpace(thinkingFlag) != "" {
			id = res.Custom.ModelText
		} else if res.Custom.Thinking != "" {
			cfg.Thinking = res.Custom.Thinking
		}
		if stderr != nil {
			fmt.Fprintf(stderr, "Warning: Model %q not found for provider %q. Using custom model id.\n", id, res.Custom.Provider)
		}
		cfg.Provider = res.Custom.Provider
		cfg.DefaultProvider = res.Custom.Provider
		cfg.Model = id
		cfg.DefaultModel = id
		return res.Custom.Provider, id, nil
	}
	cfg.Provider = res.Model.Provider
	cfg.DefaultProvider = res.Model.Provider
	cfg.Model = res.Model.ID
	cfg.DefaultModel = res.Model.ID
	if strings.TrimSpace(thinkingFlag) == "" && res.Thinking != "" {
		cfg.Thinking = res.Thinking
	}
	return res.Model.Provider, res.Model.ID, nil
}

// finishPrintStatus reports a text-mode terminal failure the way pi v1.3.0 does.
// The sentence is written to stderr as-is. Cobra would prefix it with "Error:",
// so the command silences that printer before the process exits 1.
func finishPrintStatus(cmd *cobra.Command, err error) error {
	if err == nil {
		return nil
	}
	fmt.Fprintln(cmd.ErrOrStderr(), err.Error())
	cmd.SilenceErrors = true
	return err
}

func promptImagesFor(i int, images []ai.ImageContent) []ai.ImageContent {
	if i != 0 {
		return nil
	}
	return images
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func loadUserModels() error {
	dir := config.DefaultConfigDir()
	if err := models.LoadUserJSON(filepath.Join(dir, "models.json")); err != nil {
		return fmt.Errorf("models.json: %w", err)
	}
	auth.RegisterUserJSON()
	return nil
}

func authProviderFromFlags(cmd *cobra.Command) (string, error) {
	provider, _ := cmd.Flags().GetString("provider")
	model, _ := cmd.Flags().GetString("model")
	if provider == "" && model != "" {
		p, _, _ := models.ParseSpec(model)
		provider = p
	}
	if provider == "" {
		return "", fmt.Errorf("credential printing requires --provider <provider> or --model <model>")
	}
	return provider, nil
}

// resolveAppMode matches pi v1.3.0. rpc and json stay as set. text and an
// empty mode are interactive only when stdin and stdout are both terminals
// and --print was not passed.
func resolveAppMode(mode string, printFlag, stdinTTY, stdoutTTY bool) (string, error) {
	switch mode {
	case "", "text", "json", "rpc":
	default:
		return "", fmt.Errorf("unknown --mode %q (want: text|json|rpc)", mode)
	}
	if mode == "rpc" {
		return "rpc", nil
	}
	if mode == "json" {
		return "json", nil
	}
	if printFlag || !stdinTTY || !stdoutTTY {
		return "text", nil
	}
	return "interactive", nil
}

// notePipedStdin forces print when interactive mode still sees piped stdin.
// Non-TTY stdin already resolved to text; this covers the same order as pi.
func notePipedStdin(mode, content string) string {
	if content != "" && mode == "interactive" {
		return "text"
	}
	return mode
}

func isTTY() bool {
	st, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return st.Mode()&os.ModeCharDevice != 0
}

func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "manage stored provider credentials"}
	login := &cobra.Command{
		Use:   "login <provider>",
		Short: "store an API key for a provider (anthropic|openai|opencode)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			provider := args[0]
			fmt.Fprintf(cmd.ErrOrStderr(), "API key for %s: ", provider)
			key, err := readLine(cmd.InOrStdin())
			if err != nil {
				return err
			}
			return auth.SetAPIKey(config.DefaultConfigDir(), provider, strings.TrimSpace(key))
		},
	}
	logout := &cobra.Command{
		Use:   "logout <provider>",
		Short: "remove a stored API key",
		Args:  cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return auth.Delete(config.DefaultConfigDir(), args[0])
		},
	}
	printKey := &cobra.Command{
		Use:   "print-api-key",
		Short: "print a stored API key",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := loadUserModels(); err != nil {
				return err
			}
			provider, err := authProviderFromFlags(cmd)
			if err != nil {
				return err
			}
			key, err := auth.PrintSecret(cmd.Context(), config.DefaultConfigDir(), provider, auth.TypeAPIKey, 0)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), key)
			return nil
		},
	}
	printKey.Flags().String("provider", "", "provider id")
	printKey.Flags().String("model", "", "model spec (provider inferred)")
	printBearer := &cobra.Command{
		Use:   "print-bearer-token",
		Short: "print an OAuth bearer token",
		RunE: func(cmd *cobra.Command, _ []string) error {
			provider, err := authProviderFromFlags(cmd)
			if err != nil {
				return err
			}
			raw, _ := cmd.Flags().GetString("min-expiry")
			d := auth.DefaultBearerMinExpiry
			if raw != "" {
				d, err = auth.ParseMinExpiry(raw)
				if err != nil {
					return err
				}
			}
			key, err := auth.PrintSecret(cmd.Context(), config.DefaultConfigDir(), provider, auth.TypeOAuth, d)
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), key)
			return nil
		},
	}
	printBearer.Flags().String("provider", "", "provider id")
	printBearer.Flags().String("model", "", "model spec (provider inferred)")
	printBearer.Flags().String("min-expiry", "30m", "minimum remaining token validity")
	check := &cobra.Command{
		Use:   "check",
		Short: "check whether a provider is authenticated",
		Long:  "Check whether a provider is authenticated. Exits 0 when ready, 1 when not ready, and 2 when invalid or the command itself fails.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := loadUserModels(); err != nil {
				return exitCoded(2, err)
			}
			provider, err := authProviderFromFlags(cmd)
			if err != nil {
				return exitCoded(2, fmt.Errorf("auth checks require --provider <provider> or --model <model>"))
			}
			asJSON, _ := cmd.Flags().GetBool("json")
			showCreds, _ := cmd.Flags().GetBool("credentials")
			noRefresh, _ := cmd.Flags().GetBool("no-refresh")
			res := auth.CheckProvider(cmd.Context(), config.DefaultConfigDir(), provider, !noRefresh, showCreds)
			if asJSON {
				b, err := json.Marshal(res)
				if err != nil {
					return exitCoded(2, err)
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(b))
			} else if res.Status == "ready" {
				if res.Source != "" {
					fmt.Fprintf(cmd.OutOrStdout(), "%s: ok (%s, %s)\n", provider, res.AuthType, res.Source)
				} else {
					fmt.Fprintf(cmd.OutOrStdout(), "%s: ok (%s)\n", provider, res.AuthType)
				}
				if showCreds && res.Credentials != "" {
					fmt.Fprintln(cmd.OutOrStdout(), res.Credentials)
				}
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "%s: %s\n", provider, res.Reason)
			}
			switch res.Status {
			case "ready":
				return nil
			case "not_ready":
				return finishCoded(cmd, exitQuiet(1))
			default:
				return finishCoded(cmd, exitQuiet(2))
			}
		},
	}
	check.Flags().String("provider", "", "provider id")
	check.Flags().String("model", "", "model spec")
	check.Flags().Bool("json", false, "JSON output")
	check.Flags().Bool("credentials", false, "include the credential")
	check.Flags().Bool("no-refresh", false, "do not refresh OAuth tokens")
	cmd.AddCommand(login, logout, printKey, printBearer, check)
	return cmd
}

func newConfigCmd() *cobra.Command {
	var f packageFlags
	cmd := &cobra.Command{
		Use:   "config",
		Short: "enable or disable extensions, skills, prompts, and themes",
		Args:  cobra.NoArgs,
	}
	cmd.Flags().Bool("print", false, "print resolved provider/model/theme")
	addPackageFlags(cmd, &f, true, false)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		printDump, _ := cmd.Flags().GetBool("print")
		if printDump {
			dir := config.DefaultConfigDir()
			cfg, err := config.Load(dir)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "dir=%s\nprovider=%s\nmodel=%s\ntheme=%s\nthinking=%s\n",
				dir, cfg.ResolvedProvider(), cfg.ResolvedModel(), cfg.Theme, cfg.Thinking)
			return nil
		}
		m, err := openPackageManager(f)
		if err != nil {
			return err
		}
		if f.local && !m.Trusted {
			return fmt.Errorf("project is not trusted; use --approve to modify local resource config")
		}
		if !isTTY() {
			return fmt.Errorf("config editor requires a TTY (use --print to dump settings)")
		}
		return tui.RunConfigSelector(m, f.local)
	}
	return cmd
}

func readLine(r io.Reader) (string, error) {
	s := bufio.NewScanner(r)
	if !s.Scan() {
		if err := s.Err(); err != nil {
			return "", err
		}
		return "", io.EOF
	}
	return s.Text(), nil
}

// silence unused context import in case of build tags; runRoot uses cmd.Context.
var _ = context.Background
