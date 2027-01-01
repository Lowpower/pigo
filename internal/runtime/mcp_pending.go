package runtime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/mcp"
)

const missingToolList = 10

func (e *Engine) scriptPendingWait() time.Duration {
	if e != nil && e.pendingWait > 0 {
		return e.pendingWait
	}
	return pendingWaitDefault
}

// syncMCPPending registers connecting MCP servers whose script tools are not
// registered yet, and settles the ones that finished.
func (e *Engine) syncMCPPending() {
	if e == nil || e.mcp == nil {
		return
	}
	toolsByNS := map[string]int{}
	for _, spec := range e.mcp.Tools() {
		toolsByNS[mcp.CanonNamespace(spec.Namespace)]++
	}
	want := map[string]PendingNamespace{}
	live := map[string]mcp.Status{}
	for _, st := range e.mcp.Statuses() {
		ns := mcp.Namespace(st.Name)
		live[ns] = st
		srv, ok := e.mcp.Server(st.Name)
		if !ok || !srv.Config.Enabled || !srv.Config.HasIndirectTools() {
			continue
		}
		if st.Status != "connecting" {
			continue
		}
		if toolsByNS[mcp.CanonNamespace(ns)] > 0 {
			continue
		}
		want[ns] = PendingNamespace{
			Name:        ns,
			Description: st.Description,
			Aliases:     []string{st.Name, mcp.Canon(st.Name)},
		}
	}

	e.mcpMu.Lock()
	if e.mcpPending == nil {
		e.mcpPending = map[string]bool{}
	}
	prev := make([]string, 0, len(e.mcpPending))
	for name := range e.mcpPending {
		prev = append(prev, name)
	}
	e.mcpMu.Unlock()

	pendingNow := map[string]bool{}
	for _, ns := range e.PendingNamespaces() {
		pendingNow[ns.Name] = true
	}
	for _, name := range prev {
		if _, ok := want[name]; ok {
			continue
		}
		if pendingNow[name] {
			_ = e.SettlePendingNamespace(nil, name, mcpPendingReason(live[name]))
		}
		e.mcpMu.Lock()
		delete(e.mcpPending, name)
		e.mcpMu.Unlock()
	}
	for name, ns := range want {
		if pendingNow[name] {
			e.mcpMu.Lock()
			e.mcpPending[name] = true
			e.mcpMu.Unlock()
			continue
		}
		if err := e.RegisterPendingNamespace(nil, ns); err != nil {
			continue
		}
		e.mcpMu.Lock()
		e.mcpPending[name] = true
		e.mcpMu.Unlock()
	}
}

func mcpPendingReason(st mcp.Status) string {
	switch st.Status {
	case "failed":
		if st.Err != "" {
			return st.Err
		}
		return "failed"
	case "disabled":
		return "mcp server is disabled"
	default:
		return ""
	}
}

func (e *Engine) pendingNamespaceName(query string) string {
	if e == nil || query == "" {
		return ""
	}
	list := e.PendingNamespaces()
	namespaces := make([]codescript.Namespace, 0, len(list))
	for _, ns := range list {
		namespaces = append(namespaces, codescript.Namespace{
			Name: ns.Name, Description: ns.Description, Instructions: ns.Instructions,
			Aliases: ns.Aliases, Pending: true,
		})
	}
	if ns, ok := codescript.PendingOwner(namespaces, query); ok {
		return ns.Name
	}
	return ""
}

func (e *Engine) waitScriptNamespace(ctx context.Context, name string) error {
	if e == nil || name == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	waitCtx, cancel := context.WithTimeout(ctx, e.scriptPendingWait())
	defer cancel()
	err := e.WaitPendingNamespace(waitCtx, name)
	e.installMCPTools()
	e.syncMCPPending()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
		return errPendingTimeout
	}
	return err
}

var errPendingTimeout = errors.New("pending namespace timed out")

func (e *Engine) resolveScriptTool(ctx context.Context, name string) (string, error) {
	if e == nil || name == "" {
		return name, nil
	}
	e.syncMCPPending()
	tools, namespaces := e.scriptCatalog()
	if tool, ok := codescript.ResolveCall(tools, namespaces, name); ok {
		return tool.Name, nil
	}
	owner, ok := codescript.PendingOwner(namespaces, name)
	if !ok {
		if settled := e.settledNamespaceName(name); settled != "" {
			return "", e.unavailablePendingTool(name, settled, nil)
		}
		return name, nil
	}
	err := e.waitScriptNamespace(ctx, owner.Name)
	tools, namespaces = e.scriptCatalog()
	if tool, found := codescript.ResolveCall(tools, namespaces, name); found {
		return tool.Name, nil
	}
	if ctx != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	return "", e.unavailablePendingTool(name, owner.Name, err)
}

func (e *Engine) settledNamespaceName(query string) string {
	if e == nil || query == "" {
		return ""
	}
	e.pendingMu.Lock()
	e.initPendingLocked()
	namespaces := make([]codescript.Namespace, 0, len(e.pendingLast))
	for name := range e.pendingLast {
		ns := codescript.Namespace{Name: name, Pending: true}
		if e.mcp != nil {
			for _, st := range e.mcp.Statuses() {
				if mcp.Namespace(st.Name) == name {
					ns.Aliases = []string{st.Name, mcp.Canon(st.Name)}
					break
				}
			}
		}
		namespaces = append(namespaces, ns)
	}
	e.pendingMu.Unlock()
	if ns, ok := codescript.PendingOwner(namespaces, query); ok {
		return ns.Name
	}
	return ""
}

func (e *Engine) unavailablePendingTool(call, namespace string, waitErr error) error {
	why := ""
	switch {
	case errors.Is(waitErr, errPendingTimeout):
		why = namespace + " is still connecting after a minute"
	case waitErr != nil && !errors.Is(waitErr, context.Canceled) && !errors.Is(waitErr, context.DeadlineExceeded):
		why = namespace + " failed to connect: " + waitErr.Error()
	default:
		e.pendingMu.Lock()
		e.initPendingLocked()
		last, ok := e.pendingLast[namespace]
		still := e.pendingNS[namespace] != nil
		e.pendingMu.Unlock()
		switch {
		case still:
			why = namespace + " is still connecting after a minute"
		case ok && last.err != "":
			why = namespace + " failed to connect: " + last.err
		}
	}
	if why != "" {
		return fmt.Errorf("Tool %q is not available: %s", call, why) //nolint:staticcheck // pi error text
	}
	tools, _ := e.scriptCatalog()
	var names []string
	for _, tool := range tools {
		if tool.Namespace == namespace || strings.HasPrefix(tool.Name, namespace+"__") {
			names = append(names, tool.Name)
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("Tool %q is not available: %s has no tools", call, namespace) //nolint:staticcheck // pi error text
	}
	listed := names
	extra := ""
	if len(listed) > missingToolList {
		listed = listed[:missingToolList]
		extra = ", ..."
	}
	return fmt.Errorf("Tool %q is not available: %s has no such tool. Its tools: %s%s", call, namespace, strings.Join(listed, ", "), extra) //nolint:staticcheck // pi error text
}

func (e *Engine) scriptCatalog() ([]codescript.Tool, []codescript.Namespace) {
	env := e.scriptEnv()
	return codescript.Callable(env), env.Namespaces
}
