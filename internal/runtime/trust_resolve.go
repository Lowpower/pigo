package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/llama"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/pkgmgr"
	"github.com/Lowpower/pigo/internal/sandbox"
	"github.com/Lowpower/pigo/internal/shell"
	"github.com/Lowpower/pigo/internal/tools"
	"github.com/Lowpower/pigo/internal/trust"
)

// Trust prompt actions. Parent is omitted when the working directory is the filesystem root.
const (
	TrustActionTrust       = "trust"
	TrustActionParent      = "parent"
	TrustActionSession     = "session"
	TrustActionDeny        = "deny"
	TrustActionDenySession = "deny-session"
)

// TrustPromptRequest is the question shown before project resources load.
type TrustPromptRequest struct {
	Cwd    string
	Parent string
}

// TrustChoice is the operator's answer.
type TrustChoice struct {
	Action string
}

// TrustPromptFunc asks for a startup decision. A nil prompt keeps ask untrusted.
type TrustPromptFunc func(TrustPromptRequest) (TrustChoice, error)

// ProjectTrustInfo is how this process resolved project trust.
type ProjectTrustInfo struct {
	Trusted   bool
	Source    string // override, resources, saved, session, default
	SavedPath string
}

// ProjectTrust returns the startup decision. The zero value means New did not resolve it.
func (e *Engine) ProjectTrust() ProjectTrustInfo {
	if e == nil {
		return ProjectTrustInfo{}
	}
	return e.projectTrust
}

// NoteSavedTrust records a /trust write. The running process keeps the trust bit it started with.
func (e *Engine) NoteSavedTrust(info ProjectTrustInfo) {
	if e == nil {
		return
	}
	e.projectTrust = info
}

func (e *Engine) finishStartupTrust(ctx context.Context, rs []pkgmgr.Resource, specs []string, hosts []*ext.Host, reg *tools.Registry, warnings []string) ([]pkgmgr.Resource, []*ext.Host, *tools.Registry, []string, error) {
	e.Hosts = hosts
	info, err := e.decideStartupTrust(ctx)
	if err != nil {
		return rs, hosts, reg, warnings, err
	}
	e.projectTrust = info
	e.Opts.ProjectTrusted = info.Trusted
	sandbox.SetProjectTrusted(info.Trusted)

	user := e.Opts.Config
	cli := e.Opts.Config
	if e.Opts.UserConfig != nil {
		user = *e.Opts.UserConfig
	}
	applied, err := config.ApplyProject(user, e.Opts.Cwd, info.Trusted)
	if err != nil {
		return rs, hosts, reg, warnings, err
	}
	e.Opts.Config = restoreStartupCLI(user, cli, applied)
	models.SetThinkingBudgets(e.Opts.Config.ThinkingBudgets)
	ai.SetHTTPIdleTimeout(e.Opts.Config.StreamIdleTimeout())
	ai.SetWebSocketConnectTimeout(e.Opts.Config.WebSocketConnectTimeout())
	shell.SetPath(e.Opts.Config.ShellPath)
	applyConfiguredProxy(e.Opts.Config.HTTPProxy)
	e.syncToolRunner()
	if len(e.Opts.Models) == 0 {
		e.rebindEnabledModels(e.Opts.Config.EnabledModels)
	}

	nextRS := resolvePackageResources(ctx, e.Opts)
	builtins, berr := pkgmgr.ApplyBuiltinFlags(nextRS, e.Opts.NoExtensions, e.Opts.NoTools, e.Opts.CLIExtensions)
	if berr != nil {
		return nextRS, hosts, reg, warnings, berr
	}
	e.builtinExts = builtins
	wasLlama := !e.disableLlama
	e.disableLlama = !builtinLoaded(builtins, "llama.cpp")
	if !e.disableLlama && !wasLlama {
		models.RefreshLlama(e.Opts.AgentDir)
	}
	nextSpecs, err := collectExtensionSpecs(ctx, e.Opts, nextRS)
	if err != nil {
		return nextRS, hosts, reg, warnings, err
	}
	have := map[string]bool{}
	for _, spec := range specs {
		have[spec] = true
	}
	var delta []string
	for _, spec := range nextSpecs {
		if !have[spec] {
			delta = append(delta, spec)
		}
	}
	if len(delta) > 0 && !e.Opts.NoTools {
		more, spawned, extra := spawnExtensions(ctx, delta, reg, e.Opts.UnknownFlags, e.Opts.BuiltinFlags)
		hosts = append(hosts, more...)
		reg = spawned
		warnings = append(warnings, extra...)
	}
	e.Opts.Extensions = nextSpecs
	return nextRS, hosts, reg, warnings, nil
}

func (e *Engine) decideStartupTrust(ctx context.Context) (ProjectTrustInfo, error) {
	cwd := e.Opts.Cwd
	if e.Opts.TrustOverride != nil {
		return ProjectTrustInfo{Trusted: *e.Opts.TrustOverride, Source: "override"}, nil
	}
	if !trust.HasProjectResources(cwd) {
		return ProjectTrustInfo{Trusted: true, Source: "resources"}, nil
	}
	res := e.DispatchEvent(ctx, "project_trust", map[string]any{"cwd": cwd})
	switch asString(res["trusted"]) {
	case "yes", "no":
		trusted := asString(res["trusted"]) == "yes"
		if asBool(res["remember"]) {
			if err := trust.Open(e.Opts.AgentDir).Set(cwd, trusted); err != nil {
				return ProjectTrustInfo{}, err
			}
			_, path, _ := trust.Open(e.Opts.AgentDir).Lookup(cwd)
			return ProjectTrustInfo{Trusted: trusted, Source: "saved", SavedPath: path}, nil
		}
		return ProjectTrustInfo{Trusted: trusted, Source: "session"}, nil
	}
	if trusted, path, ok := trust.Open(e.Opts.AgentDir).Lookup(cwd); ok {
		return ProjectTrustInfo{Trusted: trusted, Source: "saved", SavedPath: path}, nil
	}
	switch e.trustDefault() {
	case "always":
		return ProjectTrustInfo{Trusted: true, Source: "default"}, nil
	case "never":
		return ProjectTrustInfo{Trusted: false, Source: "default"}, nil
	}
	if e.Opts.InputSource == "tui" && e.Opts.TrustPrompt != nil {
		choice, err := e.Opts.TrustPrompt(TrustPromptRequest{Cwd: cwd, Parent: trustParentDir(cwd)})
		if err != nil {
			return ProjectTrustInfo{}, err
		}
		return applyStartupChoice(e.Opts.AgentDir, cwd, choice)
	}
	return ProjectTrustInfo{Trusted: false, Source: "default"}, nil
}

func applyStartupChoice(agentDir, cwd string, choice TrustChoice) (ProjectTrustInfo, error) {
	st := trust.Open(agentDir)
	switch choice.Action {
	case TrustActionTrust:
		if err := st.Set(cwd, true); err != nil {
			return ProjectTrustInfo{}, err
		}
		_, path, _ := st.Lookup(cwd)
		return ProjectTrustInfo{Trusted: true, Source: "saved", SavedPath: path}, nil
	case TrustActionParent:
		if err := st.TrustParent(cwd); err != nil {
			return ProjectTrustInfo{}, err
		}
		trusted, path, ok := st.Lookup(cwd)
		if !ok {
			return ProjectTrustInfo{}, fmt.Errorf("trust: parent decision missing")
		}
		return ProjectTrustInfo{Trusted: trusted, Source: "saved", SavedPath: path}, nil
	case TrustActionSession:
		return ProjectTrustInfo{Trusted: true, Source: "session"}, nil
	case TrustActionDeny:
		if err := st.Set(cwd, false); err != nil {
			return ProjectTrustInfo{}, err
		}
		_, path, _ := st.Lookup(cwd)
		return ProjectTrustInfo{Trusted: false, Source: "saved", SavedPath: path}, nil
	case TrustActionDenySession:
		return ProjectTrustInfo{Trusted: false, Source: "session"}, nil
	default:
		return ProjectTrustInfo{}, fmt.Errorf("trust: unknown choice %q", choice.Action)
	}
}

func trustParentDir(cwd string) string {
	cur, err := filepath.Abs(cwd)
	if err != nil {
		cur = cwd
	}
	parent := filepath.Dir(cur)
	if parent == cur {
		return ""
	}
	return parent
}

func restoreStartupCLI(user, cli, applied config.Config) config.Config {
	if cli.Provider != user.Provider {
		applied.Provider = cli.Provider
		applied.DefaultProvider = cli.DefaultProvider
	}
	if cli.Model != user.Model {
		applied.Model = cli.Model
		applied.DefaultModel = cli.DefaultModel
	}
	if cli.Thinking != user.Thinking {
		applied.Thinking = cli.Thinking
	}
	if cli.Theme != user.Theme {
		applied.Theme = cli.Theme
	}
	if cli.TUIMode != user.TUIMode {
		applied.TUIMode = cli.TUIMode
	}
	if cli.QuietStartupFlag != user.QuietStartupFlag {
		applied.QuietStartupFlag = cli.QuietStartupFlag
	}
	return applied
}

func (e *Engine) rebindEnabledModels(patterns []string) {
	store := auth.Open(e.Opts.AgentDir)
	avail := models.Available(auth.AuthenticatedIDs(store))
	if len(avail) == 0 {
		avail = models.Catalog()
	}
	if e.disableLlama {
		avail = dropProviderModels(avail, llama.ProviderID)
	}
	e.Scoped = models.ResolvePatternsIn(patterns, avail)
	e.modelWarnings = models.AmbiguousExactPatterns(patterns, avail)
}

func applyConfiguredProxy(proxy string) {
	proxy = strings.TrimSpace(proxy)
	if proxy == "" {
		return
	}
	if os.Getenv("HTTP_PROXY") == "" && os.Getenv("http_proxy") == "" {
		_ = os.Setenv("HTTP_PROXY", proxy)
	}
	if os.Getenv("HTTPS_PROXY") == "" && os.Getenv("https_proxy") == "" {
		_ = os.Setenv("HTTPS_PROXY", proxy)
	}
}
