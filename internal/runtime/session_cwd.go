package runtime

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lowpower/pigo/internal/sandbox"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/trust"
)

// RebindCwd points the process and every cwd-bound resource at cwd.
// Project trust is decided again with the CLI override and saved default.
// Extensions are respawned after the process directory changes, so they
// inherit the session cwd.
func (e *Engine) RebindCwd(cwd string) error {
	if e == nil {
		return os.ErrInvalid
	}
	abs, err := filepath.Abs(cwd)
	if err != nil {
		return err
	}
	if err := os.Chdir(abs); err != nil {
		return err
	}
	e.closeMCP()
	e.Opts.Cwd = abs
	e.Opts.ProjectTrusted = trust.Decide(trust.Open(e.Opts.AgentDir), abs, trust.Options{
		Override: e.Opts.TrustOverride,
		Default:  e.trustDefault(),
	})
	sandbox.SetProjectTrusted(e.Opts.ProjectTrusted)
	err = e.reload(false)
	e.startMCP(context.Background())
	e.applyProjectTrust(context.Background())
	return err
}

func (e *Engine) trustDefault() string {
	if e == nil {
		return ""
	}
	if e.Opts.TrustDefault != "" {
		return e.Opts.TrustDefault
	}
	if e.Opts.UserConfig != nil {
		return e.Opts.UserConfig.ProjectTrustDefault()
	}
	return ""
}

// ActivateSession attaches opened. When its cwd differs from the engine, the
// runtime is rebound first. cwdOverride replaces a missing stored cwd for this
// process and does not rewrite the session file.
// adopted is false when an extension cancels the switch.
func (e *Engine) ActivateSession(opened *session.Manager, cwdOverride string) (bool, error) {
	if e == nil || opened == nil {
		return false, os.ErrInvalid
	}
	fallback := e.Opts.Cwd
	if fallback == "" {
		fallback, _ = os.Getwd()
	}
	if cwdOverride == "" && opened.Persisting() {
		if issue, missing := session.MissingCwd(opened.Header().Cwd, opened.File(), fallback); missing {
			return false, issue
		}
	}
	if !e.beginSessionChange("session_before_switch") {
		return false, nil
	}
	effective := strings.TrimSpace(opened.Header().Cwd)
	if cwdOverride != "" {
		opened.SetRuntimeCwd(cwdOverride)
		effective = opened.RuntimeCwd()
	}
	if effective == "" {
		effective = fallback
	}
	if !sameDir(effective, e.Opts.Cwd) {
		if err := e.RebindCwd(effective); err != nil {
			return false, err
		}
	}
	e.AdoptSession(opened)
	e.wakePendingWaiters()
	e.finishSessionChange()
	return true, nil
}

func sameDir(a, b string) bool {
	if a == "" || b == "" {
		return a == b
	}
	aa, ea := filepath.Abs(a)
	bb, eb := filepath.Abs(b)
	if ea == nil {
		a = aa
	}
	if eb == nil {
		b = bb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
