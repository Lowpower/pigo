package runtime

import (
	"context"
	"encoding/json"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/mcp"
)

func (e *Engine) installResourceTools() {
	if e == nil || e.mcp == nil || e.Tools == nil {
		return
	}
	serverExposure, ok := mcp.WidestResourceExposure(e.mcp.Statuses())
	if !ok {
		e.Tools.Drop(resourceNameSet())
		e.mcpMu.Lock()
		for _, name := range mcp.ResourceToolNames {
			delete(e.mcpInfos, name)
			delete(e.mcpNames, name)
		}
		e.mcpMu.Unlock()
		e.dropResourceToolsFromActive()
		return
	}
	specs := mcp.ResourceToolSpecs(mcp.ResourceToolExposure(serverExposure))
	e.mcpMu.Lock()
	if e.mcpInfos == nil {
		e.mcpInfos = map[string]ext.ToolInfo{}
	}
	if e.mcpNames == nil {
		e.mcpNames = map[string]bool{}
	}
	for _, spec := range specs {
		e.mcpNames[spec.Name] = true
		e.mcpInfos[spec.Name] = ext.ToolInfo{
			Name:         spec.Name,
			Description:  spec.Description,
			Schema:       spec.Schema,
			OutputSchema: spec.OutputSchema,
			Exposure:     spec.Exposure,
			Annotations:  map[string]any{"readOnlyHint": true},
		}
	}
	e.mcpMu.Unlock()
	for _, spec := range specs {
		e.Tools.Upsert(mcpResourceTool{mgr: e.mcp, spec: spec})
	}
	e.syncResourceActivation(specs)
}

func (e *Engine) syncResourceActivation(specs []mcp.ToolSpec) {
	if e.explicitToolSelection() {
		e.installActiveTools(e.selectedActiveNames())
		return
	}
	e.adoptMCPTools(specs, nil)
	e.removeInvisibleResourceTools()
}

func (e *Engine) dropResourceToolsFromActive() {
	if e.explicitToolSelection() {
		e.installActiveTools(e.selectedActiveNames())
		return
	}
	e.removeNamedFromActive(resourceNameSet())
}

func (e *Engine) removeInvisibleResourceTools() {
	drop := map[string]bool{}
	for _, name := range mcp.ResourceToolNames {
		if config.ToolMatchesAny(e.Opts.ToolDeny, name) || !e.modelVisible(name) {
			drop[name] = true
		}
	}
	e.removeNamedFromActive(drop)
}

func (e *Engine) removeNamedFromActive(drop map[string]bool) {
	if len(drop) == 0 {
		return
	}
	e.mu.Lock()
	if e.activeToolNames == nil {
		e.mu.Unlock()
		return
	}
	var kept []string
	changed := false
	for _, name := range e.activeToolNames {
		if drop[name] {
			changed = true
			continue
		}
		kept = append(kept, name)
	}
	e.mu.Unlock()
	if changed {
		e.installActiveTools(kept)
	}
}

func resourceNameSet() map[string]bool {
	out := make(map[string]bool, len(mcp.ResourceToolNames))
	for _, name := range mcp.ResourceToolNames {
		out[name] = true
	}
	return out
}

type mcpResourceTool struct {
	mgr  *mcp.Manager
	spec mcp.ToolSpec
}

func (t mcpResourceTool) Name() string           { return t.spec.Name }
func (t mcpResourceTool) Description() string    { return t.spec.Description }
func (t mcpResourceTool) Schema() map[string]any { return t.spec.Schema }
func (t mcpResourceTool) OutputSchema() map[string]any {
	return t.spec.OutputSchema
}
func (t mcpResourceTool) Execute(ctx context.Context, args map[string]any) (string, bool) {
	if t.mgr == nil {
		return "mcp is not configured", true
	}
	var (
		res mcp.ResourceResult
		err error
	)
	switch t.spec.Name {
	case mcp.ToolListResources:
		res, err = t.mgr.ListResources(ctx, args)
	case mcp.ToolListResourceTemplates:
		res, err = t.mgr.ListResourceTemplates(ctx, args)
	case mcp.ToolReadResource:
		res, err = t.mgr.ReadResource(ctx, args)
	default:
		return "unknown tool: " + t.spec.Name, true
	}
	if err != nil {
		return err.Error(), true
	}
	if box := ext.OutcomeBox(ctx); box != nil && len(res.Script) > 0 {
		box.Structured = append(json.RawMessage(nil), res.Script...)
	}
	return res.Text, false
}
