package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/tools"
)

const pendingWaitDefault = 60 * time.Second

// PendingNamespace is a tool namespace whose tools are still coming.
type PendingNamespace struct {
	Name         string
	Description  string
	Instructions string
	Aliases      []string
}

type pendingEntry struct {
	ns   PendingNamespace
	host *ext.Host
	done chan struct{}
	err  string
}

type pendingOutcome struct {
	ns  PendingNamespace
	err string
}

func (e *Engine) initPendingLocked() {
	if e.pendingNS == nil {
		e.pendingNS = map[string]*pendingEntry{}
	}
	if e.pendingLast == nil {
		e.pendingLast = map[string]pendingOutcome{}
	}
	if e.pendingEpochCh == nil {
		e.pendingEpochCh = make(chan struct{})
	}
}

// RegisterPendingNamespace declares a namespace whose tools are still coming.
// Declaring the same name again replaces the earlier declaration.
func (e *Engine) RegisterPendingNamespace(h *ext.Host, ns PendingNamespace) error {
	if e == nil {
		return errors.New("engine is nil")
	}
	ns.Name = strings.TrimSpace(ns.Name)
	if ns.Name == "" {
		return errors.New("pending namespace name is required")
	}
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	e.initPendingLocked()
	if old := e.pendingNS[ns.Name]; old != nil {
		e.finishPendingLocked(old, "replaced")
	}
	e.pendingNS[ns.Name] = &pendingEntry{ns: ns, host: h, done: make(chan struct{})}
	delete(e.pendingLast, ns.Name)
	return nil
}

// SettlePendingNamespace marks a pending namespace ready, or failed with reason.
func (e *Engine) SettlePendingNamespace(h *ext.Host, name, reason string) error {
	if e == nil {
		return errors.New("engine is nil")
	}
	name = strings.TrimSpace(name)
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	e.initPendingLocked()
	entry := e.pendingNS[name]
	if entry == nil {
		return fmt.Errorf("namespace %q is not pending", name)
	}
	if h != nil && entry.host != nil && entry.host != h {
		return fmt.Errorf("namespace %q is owned by another extension", name)
	}
	e.finishPendingLocked(entry, reason)
	return nil
}

// PendingNamespaces returns the namespaces that are still pending.
func (e *Engine) PendingNamespaces() []PendingNamespace {
	if e == nil {
		return nil
	}
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	e.initPendingLocked()
	out := make([]PendingNamespace, 0, len(e.pendingNS))
	for _, entry := range e.pendingNS {
		out = append(out, clonePending(entry.ns))
	}
	return out
}

// WaitPendingNamespace waits until name is no longer pending, or ctx ends.
// A namespace that already failed returns that failure. An unknown name returns nil.
func (e *Engine) WaitPendingNamespace(ctx context.Context, name string) error {
	if e == nil {
		return errors.New("engine is nil")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	name = strings.TrimSpace(name)
	e.pendingMu.Lock()
	e.initPendingLocked()
	epoch := e.pendingEpoch
	epochCh := e.pendingEpochCh
	e.pendingMu.Unlock()

	for {
		e.pendingMu.Lock()
		e.initPendingLocked()
		if e.pendingEpoch != epoch {
			e.pendingMu.Unlock()
			return errors.New("session changed")
		}
		entry := e.pendingNS[name]
		if entry == nil {
			last, ok := e.pendingLast[name]
			e.pendingMu.Unlock()
			if ok && last.err != "" {
				return errors.New(last.err)
			}
			return nil
		}
		done := entry.done
		e.pendingMu.Unlock()

		select {
		case <-done:
		case <-epochCh:
			return errors.New("session changed")
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (e *Engine) finishPendingLocked(entry *pendingEntry, reason string) {
	if entry == nil {
		return
	}
	if e.pendingNS[entry.ns.Name] == entry {
		delete(e.pendingNS, entry.ns.Name)
	}
	entry.err = reason
	e.pendingLast[entry.ns.Name] = pendingOutcome{ns: clonePending(entry.ns), err: reason}
	select {
	case <-entry.done:
	default:
		close(entry.done)
	}
}

func (e *Engine) dropHostPending(h *ext.Host, reason string) {
	if e == nil || h == nil {
		return
	}
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	e.initPendingLocked()
	for _, entry := range e.pendingNS {
		if entry.host == h {
			e.finishPendingLocked(entry, reason)
		}
	}
}

func (e *Engine) clearPendingNamespaces(reason string) {
	if e == nil {
		return
	}
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	e.initPendingLocked()
	for _, entry := range e.pendingNS {
		e.finishPendingLocked(entry, reason)
	}
}

func (e *Engine) wakePendingWaiters() {
	if e == nil {
		return
	}
	e.pendingMu.Lock()
	defer e.pendingMu.Unlock()
	e.initPendingLocked()
	e.pendingEpoch++
	close(e.pendingEpochCh)
	e.pendingEpochCh = make(chan struct{})
}

func (e *Engine) installLateExtTool(h *ext.Host, info ext.ToolInfo) {
	if e == nil || h == nil || info.Name == "" {
		return
	}
	if e.Tools == nil {
		e.Tools = tools.NewRegistry()
	}
	e.Tools.Upsert(wrapExt(h, info))
	e.adoptLateExtTool(info.Name)
	e.rebuildSystemPrompt()
}

func (e *Engine) adoptLateExtTool(name string) {
	if e == nil || e.Opts.NoTools || e.Tools == nil || name == "" {
		return
	}
	if e.explicitToolSelection() {
		e.installActiveTools(e.selectedActiveNames())
		return
	}
	if !e.modelVisible(name) || config.ToolMatchesAny(e.Opts.ToolDeny, name) {
		return
	}
	names := e.activeSnapshot()
	for _, have := range names {
		if have == name {
			return
		}
	}
	e.installActiveTools(append(names, name))
}

func pendingFromArgs(args map[string]any) PendingNamespace {
	src := args
	if nested := asStringMap(args["namespace"]); nested != nil {
		src = nested
	}
	return PendingNamespace{
		Name:         argString(src, "name"),
		Description:  argString(src, "description"),
		Instructions: argString(src, "instructions"),
		Aliases:      argStringSlice(src["aliases"]),
	}
}

func pendingMaps(list []PendingNamespace) []any {
	out := make([]any, 0, len(list))
	for _, ns := range list {
		row := map[string]any{"name": ns.Name}
		if ns.Description != "" {
			row["description"] = ns.Description
		}
		if ns.Instructions != "" {
			row["instructions"] = ns.Instructions
		}
		if len(ns.Aliases) > 0 {
			aliases := make([]any, len(ns.Aliases))
			for i, a := range ns.Aliases {
				aliases[i] = a
			}
			row["aliases"] = aliases
		}
		out = append(out, row)
	}
	return out
}

func clonePending(ns PendingNamespace) PendingNamespace {
	ns.Aliases = append([]string(nil), ns.Aliases...)
	return ns
}

// awaitPendingCall waits for the pending namespace a script named, then
// resolves the real tool name. A name that already matches a registered tool
// returns immediately so waitMCPForCall can still cover MCP reconnects.
func (e *Engine) awaitPendingCall(ctx context.Context, name string) (string, string) {
	if e == nil {
		return name, ""
	}
	if e.Tools != nil && e.Tools.Has(name) {
		return name, ""
	}
	if resolved, ok := e.resolveScriptName(name); ok {
		return resolved, ""
	}
	ns := e.pendingNameFor(name)
	if ns == "" {
		return name, ""
	}
	if ctx == nil {
		ctx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(ctx, pendingWaitDefault)
	defer cancel()
	if err := e.WaitPendingNamespace(waitCtx, ns); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return "", fmt.Sprintf("namespace %s is still connecting", ns)
		}
		return "", err.Error()
	}
	if resolved, ok := e.resolveScriptName(name); ok {
		return resolved, ""
	}
	if e.Tools != nil && e.Tools.Has(name) {
		return name, ""
	}
	return "", "unknown tool: " + name
}

func (e *Engine) resolveScriptName(name string) (string, bool) {
	if e == nil {
		return "", false
	}
	return codescript.ResolveCall(e.scriptEnv(), name)
}

func (e *Engine) pendingNameFor(name string) string {
	if e == nil {
		return ""
	}
	return codescript.PendingNamespaceFor(scriptPending(e.PendingNamespaces()), name)
}

func (e *Engine) lookupWaitName(name string) string {
	if ns := e.pendingNameFor(name); ns != "" {
		return ns
	}
	return e.failedNameFor(name)
}

func (e *Engine) failedNameFor(name string) string {
	if e == nil {
		return ""
	}
	return codescript.PendingNamespaceFor(scriptPending(e.lastNamespaces(true)), name)
}

func (e *Engine) lastNamespaces(failed bool) []PendingNamespace {
	if e == nil {
		return nil
	}
	e.pendingMu.Lock()
	e.initPendingLocked()
	var out []PendingNamespace
	for _, last := range e.pendingLast {
		if (last.err != "") == failed && last.ns.Name != "" {
			out = append(out, clonePending(last.ns))
		}
	}
	e.pendingMu.Unlock()
	return out
}

func (e *Engine) settledNamespaces() []PendingNamespace {
	return e.lastNamespaces(false)
}

// waitNamedLookup waits for a namespace a script lookup named. Names that are
// not pending or recently failed return immediately.
func (e *Engine) waitNamedLookup(ctx context.Context, name string) error {
	if e == nil {
		return nil
	}
	ns := e.lookupWaitName(name)
	if ns == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(ctx, pendingWaitDefault)
	defer cancel()
	if err := e.WaitPendingNamespace(waitCtx, ns); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
			return fmt.Errorf("namespace %s is still connecting after one minute", ns)
		}
		return err
	}
	return nil
}

func scriptPending(list []PendingNamespace) []codescript.Namespace {
	out := make([]codescript.Namespace, 0, len(list))
	for _, ns := range list {
		out = append(out, codescript.Namespace{
			Name:         ns.Name,
			Description:  ns.Description,
			Instructions: ns.Instructions,
			Aliases:      append([]string(nil), ns.Aliases...),
		})
	}
	return out
}

func pendingWaitTimeout(args map[string]any) time.Duration {
	if args == nil {
		return pendingWaitDefault
	}
	switch v := args["timeoutMs"].(type) {
	case float64:
		if v > 0 {
			return time.Duration(v) * time.Millisecond
		}
	case int:
		if v > 0 {
			return time.Duration(v) * time.Millisecond
		}
	case int64:
		if v > 0 {
			return time.Duration(v) * time.Millisecond
		}
	}
	return pendingWaitDefault
}

func (e *Engine) handlePendingCall(h *ext.Host, name string, args map[string]any) (map[string]any, bool) {
	switch name {
	case "registerPendingNamespace":
		if err := e.RegisterPendingNamespace(h, pendingFromArgs(args)); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true}, true
	case "settlePendingNamespace":
		if err := e.SettlePendingNamespace(h, argString(args, "name"), argString(args, "error")); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true}, true
	case "getPendingNamespaces":
		return map[string]any{"namespaces": pendingMaps(e.PendingNamespaces())}, true
	case "waitPendingNamespace":
		ctx, cancel := context.WithTimeout(context.Background(), pendingWaitTimeout(args))
		defer cancel()
		if err := e.WaitPendingNamespace(ctx, argString(args, "name")); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, true
		}
		return map[string]any{"ok": true}, true
	default:
		return nil, false
	}
}
