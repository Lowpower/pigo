package runtime

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/llama"
	"github.com/Lowpower/pigo/internal/mcp"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/tools"
)

// codeTool runs one codemode script. It is registered with the built-ins and
// stays out of the session until defaultTools or --tools names it.
type codeTool struct {
	engine *Engine
}

func (codeTool) Name() string { return "codemode" }

func (codeTool) PromptSnippet() string { return "Run JavaScript that calls other tools" }

func (codeTool) PromptGuidelines() []string {
	return []string{"Use codemode to batch independent tool calls (Promise.allSettled), chain them, or filter large output, instead of many separate calls."}
}

func (codeTool) Schema() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"code": map[string]any{
				"type":        "string",
				"description": "JavaScript source. Top-level await and return work.",
			},
		},
		"required": []any{"code"},
	}
}

func (t codeTool) Description() string {
	base := codescript.ToolDescription
	if t.engine == nil {
		return base
	}
	extra := t.engine.codemodeListing()
	if extra == "" {
		return base
	}
	return base + "\n\n" + extra
}

func (t codeTool) Execute(ctx context.Context, args map[string]any) (string, bool) {
	code, _ := args["code"].(string)
	if strings.TrimSpace(code) == "" {
		return "code is required", true
	}
	if t.engine == nil {
		return "codemode is not available", true
	}
	started := time.Now()
	res, err := codescript.Run(ctx, code, t.engine.scriptEnv())
	t.engine.noteScriptUsage(ctx, res.Usage)
	if err != nil {
		return res.WithErrorTook(time.Since(started), err), true
	}
	return res.WithTook(time.Since(started)), false
}

// noteScriptUsage records models.classify usage on the codemode tool result.
// A direct Execute with no outcome box falls back to a session usage entry.
func (e *Engine) noteScriptUsage(ctx context.Context, usage *ai.Usage) {
	if e == nil || usage == nil {
		return
	}
	if box := ext.OutcomeBox(ctx); box != nil {
		if box.Usage == nil {
			copied := *usage
			box.Usage = &copied
			return
		}
		sum := ai.AddUsage(*box.Usage, *usage)
		box.Usage = &sum
		return
	}
	if e.Opts.Session != nil {
		_, _ = e.Opts.Session.AppendUsage("classify", "", "", *usage, "")
	}
}

func (e *Engine) scriptEnv() codescript.Env {
	e.syncMCPPending()
	e.mu.Lock()
	activeSet := e.activeToolNames != nil
	active := append([]string(nil), e.activeToolNames...)
	reg := e.Tools
	if e.scriptStore == nil {
		e.scriptStore = &codescript.Store{}
	}
	store := e.scriptStore
	e.mu.Unlock()

	var list []codescript.Tool
	if reg != nil {
		for _, tool := range reg.List() {
			// The model-facing codemode description lists other tools, so reading
			// it here would call scriptEnv again.
			desc := codescript.ToolDescription
			if tool.Name() != "codemode" {
				desc = tool.Description()
			}
			item := codescript.Tool{
				Name:        tool.Name(),
				Description: desc,
				Schema:      tool.Schema(),
				Exposure:    e.exposureOf(tool.Name()),
			}
			if info, ok := e.toolInfo(tool.Name()); ok {
				item.Exposure = info.Exposure
				item.Namespace = info.Namespace
				item.Aliases = info.Aliases
				if item.Description == "" {
					item.Description = info.Description
				}
				if item.Schema == nil {
					item.Schema = info.Schema
				}
			}
			item.OutputSchema = e.toolOutputSchema(tool)
			if c, ok := tool.(tools.PromptContributor); ok {
				item.Guidelines = append([]string(nil), c.PromptGuidelines()...)
			}
			list = append(list, item)
		}
	}
	namespaces := e.scriptNamespaces(list)
	pending := map[string]codescript.Namespace{}
	for _, ns := range e.PendingNamespaces() {
		pending[ns.Name] = codescript.Namespace{
			Name: ns.Name, Description: ns.Description, Instructions: ns.Instructions,
			Aliases: ns.Aliases, Pending: true,
		}
	}
	for i := range namespaces {
		if p, ok := pending[namespaces[i].Name]; ok {
			namespaces[i].Pending = true
			if namespaces[i].Description == "" {
				namespaces[i].Description = p.Description
			}
			namespaces[i].Aliases = append(namespaces[i].Aliases, p.Aliases...)
			delete(pending, namespaces[i].Name)
		}
	}
	for _, ns := range pending {
		namespaces = append(namespaces, ns)
	}
	return codescript.Env{
		Tools:      list,
		Namespaces: namespaces,
		Active:     active,
		ActiveSet:  activeSet,
		Store:      store,
		Refresh: func() ([]codescript.Tool, []codescript.Namespace) {
			next := e.scriptEnv()
			return next.Tools, next.Namespaces
		},
		WaitPending: func(ctx context.Context, name string) error {
			canon := e.pendingNamespaceName(name)
			if canon == "" {
				canon = name
			}
			return e.waitScriptNamespace(ctx, canon)
		},
		Exec: func(ctx context.Context, name string, args map[string]any) (string, bool) {
			if name == "codemode" || e.Tools == nil {
				return "unknown tool: " + name, true
			}
			parent := ext.ToolCallID(ctx)
			if parent != "" && e.hasNested(parent) {
				return scriptToolText(name, e.runNested(ctx, parent, name, args))
			}
			return scriptToolText(name, e.runLoose(ctx, name, args))
		},
		Models: func(typ, provider string) ([]codescript.ModelInfo, error) {
			return e.scriptModelList(typ, provider, true)
		},
		ModelsOfType: func(typ, provider string) ([]codescript.ModelInfo, error) {
			return e.scriptModelList(typ, provider, false)
		},
		ModelOfType: e.scriptModelOfType,
		Classify: func(ctx context.Context, args map[string]any) map[string]any {
			return e.classifyCall(ctx, args, false)
		},
		GenerateImages: func(ctx context.Context, args map[string]any) map[string]any {
			return e.doHostGenerateImages(ctx, args)
		},
	}
}

func (e *Engine) scriptNamespaces(tools []codescript.Tool) []codescript.Namespace {
	index := map[string]int{}
	var out []codescript.Namespace
	add := func(ns codescript.Namespace) {
		if ns.Name == "" {
			return
		}
		key := strings.ToLower(strings.ReplaceAll(strings.TrimPrefix(ns.Name, "mcp__"), "-", "_"))
		if i, ok := index[key]; ok {
			if out[i].Description == "" {
				out[i].Description = ns.Description
			}
			if out[i].Instructions == "" {
				out[i].Instructions = ns.Instructions
			}
			out[i].Aliases = append(out[i].Aliases, ns.Aliases...)
			return
		}
		index[key] = len(out)
		out = append(out, ns)
	}
	if e != nil && e.mcp != nil {
		for _, st := range e.mcp.Statuses() {
			ns := codescript.Namespace{
				Name:        mcp.Namespace(st.Name),
				Description: st.Description,
				Aliases:     []string{st.Name, mcp.Canon(st.Name)},
			}
			if text, ok := e.mcp.NamespaceText(st.Name); ok {
				ns.Name = text.Name
				if text.Description != "" {
					ns.Description = text.Description
				}
				ns.Instructions = text.Instructions
			}
			add(ns)
		}
	}
	if e != nil {
		for _, h := range e.Hosts {
			if h == nil {
				continue
			}
			for _, info := range h.ToolInfos() {
				if info.Namespace != "" {
					add(codescript.Namespace{Name: info.Namespace})
				}
			}
		}
	}
	for _, tool := range tools {
		if tool.Namespace != "" {
			add(codescript.Namespace{Name: tool.Namespace})
		}
	}
	return out
}

func (e *Engine) scriptModelList(kind, provider string, available bool) ([]codescript.ModelInfo, error) {
	switch kind {
	case "chat", "classifier", "image":
	default:
		return nil, fmt.Errorf("unknown model type %q", kind)
	}
	var list []models.Model
	if available {
		list = e.availableModels(kind)
	} else {
		list = models.OfType(kind)
	}
	list = e.sessionModels(e.mergeVirtual(filterProvider(list, provider)))
	out := make([]codescript.ModelInfo, 0, len(list))
	for _, m := range list {
		if m.ModelType() != kind {
			continue
		}
		out = append(out, scriptModelInfo(m))
	}
	return out, nil
}

func (e *Engine) scriptModelOfType(kind, provider, id string) (codescript.ModelInfo, bool, error) {
	switch kind {
	case "chat", "classifier", "image":
	default:
		return codescript.ModelInfo{}, false, fmt.Errorf("unknown model type %q", kind)
	}
	if e.disableLlama && provider == llama.ProviderID {
		return codescript.ModelInfo{}, false, nil
	}
	if vm, ok := e.lookupVirtual(provider, id); ok {
		m := vm.model()
		if m.ModelType() != kind {
			return codescript.ModelInfo{}, false, nil
		}
		return scriptModelInfo(m), true, nil
	}
	m, ok := models.ModelOfType(kind, provider, id)
	if !ok {
		return codescript.ModelInfo{}, false, nil
	}
	return scriptModelInfo(m), true, nil
}

func scriptModelInfo(m models.Model) codescript.ModelInfo {
	return codescript.ModelInfo{
		Type:          m.ModelType(),
		Provider:      m.Provider,
		ID:            m.ID,
		Name:          m.Name,
		API:           m.API,
		Input:         append([]string(nil), m.Input...),
		ContextWindow: m.ContextWindow,
	}
}

func (e *Engine) codemodeListing() string {
	if !e.codemodeActive() {
		return ""
	}
	env := e.scriptEnv()
	tools := codescript.Callable(env)
	if e.Opts.Config.CodemodeMode() != "only" {
		declared := map[string]bool{}
		for _, name := range e.modelFacingNames() {
			declared[name] = true
		}
		kept := make([]codescript.Tool, 0, len(tools))
		for _, tool := range tools {
			if !declared[tool.Name] {
				kept = append(kept, tool)
			}
		}
		tools = kept
	}
	return codescript.FormatListing(tools, e.Opts.Config.CodemodeInlineBudget())
}

func (e *Engine) codemodeActive() bool {
	if e == nil {
		return false
	}
	for _, name := range e.activeSnapshot() {
		if name == "codemode" {
			return true
		}
	}
	return false
}

func (e *Engine) codemodeOnly() bool {
	return e.codemodeActive() && e.Opts.Config.CodemodeMode() == "only"
}

// presentTools applies codemode.mode to the model-facing tool list.
// on appends a script-call note. only keeps codemode when that tool is active.
func (e *Engine) presentTools(tools []ai.Tool) []ai.Tool {
	if e == nil || len(tools) == 0 {
		return tools
	}
	if e.codemodeActive() && e.Opts.Config.CodemodeMode() == "on" {
		out := append([]ai.Tool(nil), tools...)
		for i, tool := range out {
			if tool.Name == "" || tool.Name == "codemode" {
				continue
			}
			note := "Callable from a codemode script as await tools." + codescript.JSName(tool.Name) + "(args)."
			if strings.Contains(tool.Description, note) {
				continue
			}
			if strings.TrimSpace(tool.Description) == "" {
				tool.Description = note
			} else {
				tool.Description = tool.Description + " " + note
			}
			out[i] = tool
		}
		tools = out
	}
	if e.codemodeOnly() {
		return filterAITools(tools, []string{"codemode"})
	}
	return tools
}
