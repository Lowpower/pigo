package runtime

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/llama"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/slash"
	"github.com/Lowpower/pigo/internal/tools"
)

const mcpBuiltinPath = "builtin:mcp"

func (e *Engine) setBusy(v bool) {
	e.mu.Lock()
	e.busy = v
	notify := !v && e.wantShutdown
	e.mu.Unlock()
	if notify {
		e.notifyRPCShutdown()
	}
}

// customRun is an idle sendMessage(triggerTurn) waiting to start a run.
type customRun struct {
	CustomType string
	Content    string
	Display    bool
	Details    any
}

func (e *Engine) beginRunStart() {
	e.mu.Lock()
	e.busy = true
	e.runStarting = true
	e.abortRequested = false
	e.mu.Unlock()
}

func (e *Engine) finishRunStart() {
	e.mu.Lock()
	e.runStarting = false
	e.mu.Unlock()
}

func (e *Engine) isRunStarting() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runStarting
}

func (e *Engine) consumeAbortRequested() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.abortRequested
	e.abortRequested = false
	return v
}

// PeekCustomTrigger reports the custom message armed for the next run.
func (e *Engine) PeekCustomTrigger() (string, bool) {
	if e == nil {
		return "", false
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.customTrigger == nil {
		return "", false
	}
	return e.customTrigger.Content, true
}

// claimCustomTrigger takes the armed custom run when this call is that kick.
// A different user prompt leaves it in place so the kick can still start it.
func (e *Engine) claimCustomTrigger(user string, images []ai.ImageContent) *customRun {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.customTrigger
	if t == nil || len(images) > 0 {
		return nil
	}
	if user != "" && user != t.Content {
		return nil
	}
	e.customTrigger = nil
	return t
}

func (e *Engine) armCustomTrigger(t customRun) {
	e.mu.Lock()
	e.customTrigger = &t
	e.mu.Unlock()
}

func (e *Engine) hasKick() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.kickFn != nil
}

func (e *Engine) skipNextUserPersist(texts ...string) {
	if len(texts) == 0 {
		return
	}
	e.mu.Lock()
	e.skipPersist = append(e.skipPersist, texts...)
	e.mu.Unlock()
}

func (e *Engine) consumeSkipPersist(text string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, s := range e.skipPersist {
		if s == text {
			e.skipPersist = append(e.skipPersist[:i], e.skipPersist[i+1:]...)
			return true
		}
	}
	return false
}

func abortedRunStream(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
	return ai.EmitMessage(ctx, &ai.AssistantMessage{
		Role: ai.RoleAssistant, StopReason: ai.StopAborted, ErrorMessage: "aborted",
	}), nil
}

// IsIdle reports whether no agent turn is in flight.
func (e *Engine) IsIdle() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.busy && !e.compacting
}

// SetKick is called by TUI/RPC to start a turn from an extension.
func (e *Engine) SetKick(fn func(user string, images []ai.ImageContent)) {
	e.mu.Lock()
	e.kickFn = fn
	e.mu.Unlock()
}

// SetRunAbort stores the cancel func for the in-flight turn.
// The returned func records a user abort, then cancels. Callers that cancel
// the turn themselves should invoke the returned func so the abort is visible
// when settle runs against a different context.
func (e *Engine) SetRunAbort(fn context.CancelFunc) context.CancelFunc {
	if e == nil {
		return fn
	}
	if fn == nil {
		e.mu.Lock()
		e.runAbort = nil
		e.mu.Unlock()
		return nil
	}
	wrapped := func() {
		e.noteRunAbort()
		fn()
	}
	e.mu.Lock()
	e.runAbort = wrapped
	e.mu.Unlock()
	return wrapped
}

// BeginUserRun marks the start of one user-level run. Abort requests after
// this, including during before_agent_start, are reported on agent_settled.
// A later continue or retry stays in the same run and does not clear the flag.
func (e *Engine) BeginUserRun() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.runActive = true
	e.runAbortRequested = false
	e.mu.Unlock()
}

func (e *Engine) finishUserRun() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.runActive = false
	e.mu.Unlock()
}

func (e *Engine) noteRunAbort() {
	if e == nil {
		return
	}
	e.mu.Lock()
	if e.runActive {
		e.runAbortRequested = true
	}
	e.mu.Unlock()
}

// latchRunAbort records an abort that already took effect, including one
// requested while the run was starting and applied when the loop began.
func (e *Engine) latchRunAbort() {
	if e == nil {
		return
	}
	e.mu.Lock()
	e.runAbortRequested = true
	e.mu.Unlock()
}

// runWasAborted reports a user cancel of this run. Assistant stopReason is
// not consulted: a closed extension stream can be StopAborted without a
// cancel, and an error can be present at the same time as a cancel.
func (e *Engine) runWasAborted(ctx context.Context) bool {
	if e == nil {
		return ctx != nil && ctx.Err() != nil
	}
	e.mu.Lock()
	requested := e.runAbortRequested
	e.mu.Unlock()
	if requested {
		return true
	}
	return ctx != nil && ctx.Err() != nil
}

func (e *Engine) agentSettledPayload(ctx context.Context) map[string]any {
	return map[string]any{"aborted": e.runWasAborted(ctx)}
}

func (e *Engine) requestShutdown() {
	e.mu.Lock()
	e.wantShutdown = true
	e.mu.Unlock()
	e.notifyRPCShutdown()
}

func (e *Engine) armRPCShutdown() chan struct{} {
	ch := make(chan struct{}, 1)
	e.mu.Lock()
	e.rpcWake = ch
	already := e.wantShutdown
	e.mu.Unlock()
	if already {
		e.notifyRPCShutdown()
	}
	return ch
}

func (e *Engine) disarmRPCShutdown() {
	e.mu.Lock()
	e.rpcWake = nil
	e.mu.Unlock()
}

func (e *Engine) notifyRPCShutdown() {
	if e == nil {
		return
	}
	e.mu.Lock()
	ch := e.rpcWake
	e.mu.Unlock()
	if ch == nil {
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (e *Engine) rpcReadyToExit() bool {
	return e.WantShutdown() && e.IsIdle()
}

// WantShutdown reports whether an extension asked the host to exit.
func (e *Engine) WantShutdown() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.wantShutdown
}

func (e *Engine) modeName() string {
	switch e.Opts.InputSource {
	case "tui":
		return "tui"
	case "rpc":
		return "rpc"
	case "json":
		return "json"
	default:
		return "print"
	}
}

func (e *Engine) hasUI() bool {
	m := e.modeName()
	return m == "tui" || m == "rpc"
}

func asStringMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func argString(args map[string]any, key string) string {
	if args == nil {
		return ""
	}
	s, _ := args[key].(string)
	return s
}

func argBool(args map[string]any, key string, def bool) bool {
	if args == nil {
		return def
	}
	v, ok := args[key]
	if !ok {
		return def
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "1"
	}
	return def
}

func argStringSlice(v any) []string {
	switch t := v.(type) {
	case []string:
		return append([]string(nil), t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// HandleHostCall is the session/runtime side of host_request.
func (e *Engine) HandleHostCall(h *ext.Host, name string, args map[string]any) map[string]any {
	if args == nil {
		args = map[string]any{}
	}
	if res, ok := e.handlePendingCall(h, name, args); ok {
		return res
	}
	switch name {
	case "events.on":
		h.SubscribeBus(argString(args, "event"))
		return map[string]any{"ok": true}
	case "events.emit":
		e.fanoutBus(argString(args, "event"), asStringMap(args["data"]))
		return map[string]any{"ok": true}
	case "getContextUsage":
		return e.contextUsageMap()
	case "isIdle":
		return map[string]any{"idle": e.IsIdle()}
	case "hasPendingMessages":
		return map[string]any{"pending": e.pendingCount() > 0}
	case "abort":
		e.mu.Lock()
		fn := e.runAbort
		if e.runStarting {
			// The agent loop does not exist yet. Remember the abort and stop
			// the run when it starts, instead of cancelling hook delivery.
			e.abortRequested = true
			fn = nil
		}
		e.mu.Unlock()
		if fn != nil {
			fn()
		} else {
			e.noteRunAbort()
		}
		e.AbortRetry()
		e.AbortCompact()
		return map[string]any{"ok": true}
	case "shutdown":
		e.requestShutdown()
		return map[string]any{"ok": true}
	case "waitForIdle":
		deadline := time.Now().Add(120 * time.Second)
		for time.Now().Before(deadline) {
			if e.IsIdle() {
				return map[string]any{"idle": true}
			}
			time.Sleep(50 * time.Millisecond)
		}
		return map[string]any{"idle": e.IsIdle()}
	case "mode":
		return map[string]any{"mode": e.modeName(), "hasUI": e.hasUI(), "cwd": e.Opts.Cwd, "trusted": e.Opts.ProjectTrusted}
	case "getSystemPrompt":
		return map[string]any{"prompt": e.System}
	case "getSystemPromptOptions":
		return map[string]any{
			"cwd": e.Opts.Cwd, "agentDir": e.Opts.AgentDir, "custom": e.Opts.SystemPrompt,
			"append": e.Opts.AppendSystem, "noContextFiles": e.Opts.NoContextFiles, "projectTrusted": e.Opts.ProjectTrusted,
		}
	case "compact":
		go func() {
			_, _, _ = e.CompactNow(context.Background(), e.History(), argString(args, "customInstructions"))
		}()
		return map[string]any{"ok": true}
	case "reload":
		if err := e.Reload(); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		return map[string]any{"ok": true}
	case "getActiveTools":
		return map[string]any{"names": e.activeToolNamesCopy()}
	case "getAllTools":
		return map[string]any{"tools": e.allToolInfo()}
	case "executeTool":
		return e.executeNested(context.Background(), argString(args, "parentToolCallId"), argString(args, "name"), asStringMap(args["args"]))
	case "setActiveTools":
		added := e.SetActiveTools(argStringSlice(args["names"]))
		if added == nil {
			added = []string{}
		}
		return map[string]any{"added": added, "active": e.activeToolNamesCopy()}
	case "getCommands":
		return map[string]any{"commands": e.commandInfo()}
	case "setModel":
		ok := e.applyExtModel(argString(args, "provider"), argString(args, "id"))
		return map[string]any{"ok": ok}
	case "getThinkingLevel":
		return map[string]any{"level": e.Opts.Config.Thinking}
	case "setThinkingLevel":
		lvl := argString(args, "level")
		if models.IsThinkingLevel(lvl) {
			e.Opts.Config.Thinking = lvl
			if e.Opts.Session != nil {
				_, _ = e.Opts.Session.AppendThinkingLevelChange(lvl)
			}
			e.DispatchEvent(context.Background(), "thinking_level_select", map[string]any{"thinkingLevel": lvl})
		}
		return map[string]any{"level": e.Opts.Config.Thinking}
	case "session.info":
		return e.sessionInfo()
	case "session.entries":
		return map[string]any{"entries": e.sessionEntries()}
	case "session.branch":
		return map[string]any{"entries": e.sessionBranch()}
	case "session.leaf":
		id := ""
		if e.Opts.Session != nil {
			id = e.Opts.Session.LeafID()
		}
		return map[string]any{"id": id}
	case "appendEntry":
		return e.doAppendEntry(argString(args, "customType"), args["data"])
	case "setLabel":
		return e.doSetLabel(argString(args, "entryId"), argString(args, "label"))
	case "setSessionName":
		if e.Opts.Session != nil {
			e.Opts.Session.SetName(argString(args, "name"))
			_, _ = e.Opts.Session.AppendSessionInfo(argString(args, "name"))
		}
		return map[string]any{"ok": true}
	case "getSessionName":
		name := ""
		if e.Opts.Session != nil {
			name = e.Opts.Session.Name()
		}
		return map[string]any{"name": name}
	case "sendMessage":
		return e.doSendMessage(args)
	case "sendUserMessage":
		return e.doSendUserMessage(h, args)
	case "newSession":
		ok := e.NewSession(argString(args, "parentSession"))
		return map[string]any{"cancelled": !ok}
	case "fork":
		return e.doFork(argString(args, "entryId"), argString(args, "position"))
	case "navigateTree":
		opts := session.NavigateOpts{
			Summarize:           argBool(args, "summarize", false),
			CustomInstructions:  argString(args, "customInstructions"),
			ReplaceInstructions: argBool(args, "replaceInstructions", false),
			Label:               argString(args, "label"),
		}
		res, err := e.NavigateTree(context.Background(), argString(args, "targetId"), opts)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		return map[string]any{"cancelled": false, "oldLeaf": res.OldLeafID, "newLeaf": res.NewLeafID}
	case "switchSession":
		m, err := e.SwitchSession(argString(args, "path"))
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		if m == nil {
			return map[string]any{"cancelled": true}
		}
		return map[string]any{"cancelled": false, "file": m.File(), "id": m.ID()}
	case "exec":
		return e.doExec(args)
	case "model.list", "model.getAll":
		return map[string]any{"models": modelsToAny(e.sessionModels(e.mergeVirtual(models.Catalog())))}
	case "model.getAvailable":
		ids := auth.AuthenticatedIDs(auth.Open(e.Opts.AgentDir))
		return map[string]any{"models": modelsToAny(e.sessionModels(e.mergeVirtual(models.Available(ids))))}
	case "model.getAllModels":
		return map[string]any{"models": modelsToAny(e.sessionModels(e.mergeVirtual(models.AllModels())))}
	case "model.getAllAvailable":
		return map[string]any{"models": modelsToAny(e.sessionModels(e.mergeVirtual(e.availableModels(""))))}
	case "model.getModelsOfType":
		kind := argString(args, "type")
		if kind == "" {
			return map[string]any{"error": "type is required"}
		}
		list := filterProvider(models.OfType(kind), argString(args, "provider"))
		return map[string]any{"models": modelsToAny(e.sessionModels(e.mergeVirtual(list)))}
	case "model.getModelOfType":
		kind := argString(args, "type")
		provider := argString(args, "provider")
		if kind == "" {
			return map[string]any{"error": "type is required"}
		}
		if e.disableLlama && provider == llama.ProviderID {
			return map[string]any{}
		}
		m, ok := models.ModelOfType(kind, provider, argString(args, "id"))
		if !ok {
			return map[string]any{}
		}
		return map[string]any{"model": modelToAny(m)}
	case "model.getAvailableOfType":
		kind := argString(args, "type")
		if kind == "" {
			return map[string]any{"error": "type is required"}
		}
		list := filterProvider(e.availableModels(kind), argString(args, "provider"))
		return map[string]any{"models": modelsToAny(e.sessionModels(e.mergeVirtual(list)))}
	case "model.classify":
		return e.doHostClassify(context.Background(), args)
	case "model.generateImages":
		return e.doHostGenerateImages(context.Background(), args)
	case "model.find":
		provider := argString(args, "provider")
		id := argString(args, "id")
		if e.disableLlama && provider == llama.ProviderID {
			return map[string]any{}
		}
		if vm, ok := e.lookupVirtual(provider, id); ok {
			return map[string]any{"model": modelToAny(vm.model())}
		}
		m, ok := models.Lookup(provider, id)
		if !ok {
			return map[string]any{}
		}
		return map[string]any{"model": modelToAny(m)}
	case "model.hasConfiguredAuth":
		p := argString(args, "provider")
		ids := auth.AuthenticatedIDs(auth.Open(e.Opts.AgentDir))
		ok := false
		for _, id := range ids {
			if id == p {
				ok = true
				break
			}
		}
		return map[string]any{"ok": ok}
	case "model.stream", "model.streamSimple", "model.complete":
		return e.doHostModelStream(h, name, args)
	case "model.refresh":
		_ = models.PrepareSessionCatalog(e.Opts.AgentDir, e.Opts.CatalogBaseURL, e.Opts.Offline, !e.disableLlama)
		return map[string]any{"ok": true}
	case "registerMessageRenderer":
		e.setRenderer(&e.msgRenderers, argString(args, "customType"), h)
		return map[string]any{"ok": true}
	case "registerEntryRenderer":
		e.setRenderer(&e.entryRender, argString(args, "customType"), h)
		return map[string]any{"ok": true}
	case "registerMarkdownTransformer":
		e.mu.Lock()
		e.mdTransforms = append(e.mdTransforms, h)
		e.mu.Unlock()
		return map[string]any{"ok": true}
	case "addAutocompleteProvider":
		e.mu.Lock()
		e.autoComplete = append(e.autoComplete, autoCompleteReg{host: h, triggers: argStringSlice(args["triggerCharacters"])})
		e.mu.Unlock()
		return map[string]any{"ok": true}
	case "registerToolRenderer":
		e.setRenderer(&e.toolRender, argString(args, "name"), h)
		return map[string]any{"ok": true}
	case "model.getApiKeyAndHeaders", "model.getProviderAuth", "model.getApiKeyForProvider":
		return map[string]any{"error": "credentials are not exposed to extensions"}
	case "model.isUsingOAuth":
		c, ok := auth.Get(e.Opts.AgentDir, argString(args, "provider"))
		return map[string]any{"ok": ok && c.Type == auth.TypeOAuth}
	case "model.getProvider":
		return e.providerSnapshot(argString(args, "provider"))
	case "model.getProviderDisplayName":
		return map[string]any{"name": providerDisplayName(argString(args, "provider"))}
	case "model.getProviderAuthStatus":
		return e.providerAuthStatus(argString(args, "provider"))
	default:
		return map[string]any{"error": "unknown host method: " + name}
	}
}

func (e *Engine) activeToolNamesCopy() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.activeToolNames == nil {
		if e.Tools == nil {
			return []string{}
		}
		var names []string
		for _, t := range e.Tools.List() {
			names = append(names, t.Name())
		}
		return names
	}
	return append([]string(nil), e.activeToolNames...)
}

func (e *Engine) allToolInfo() []map[string]any {
	if e.Tools == nil {
		return []map[string]any{}
	}
	var out []map[string]any
	for _, t := range e.Tools.List() {
		item := map[string]any{
			"name": t.Name(), "description": t.Description(), "parameters": t.Schema(),
			"exposure": e.exposureOf(t.Name()), "sourceInfo": e.toolSourceInfo(t.Name()),
		}
		if schema := e.toolOutputSchema(t); schema != nil {
			item["outputSchema"] = schema
		}
		if guides := toolPromptGuidelines(t); len(guides) > 0 {
			item["promptGuidelines"] = guides
		}
		if info, ok := e.toolInfo(t.Name()); ok {
			if info.Namespace != "" {
				item["namespace"] = info.Namespace
			}
			if info.Annotations != nil {
				item["annotations"] = info.Annotations
			}
			if len(info.ReachesTools) > 0 {
				item["reachesTools"] = append([]string(nil), info.ReachesTools...)
			}
		}
		out = append(out, item)
	}
	return out
}

// toolOutputSchema returns the declared result schema for a tool.
// MCP and extension metadata win; built-in tools fall back to OutputSchemer.
func (e *Engine) toolOutputSchema(tool tools.Tool) map[string]any {
	if tool == nil {
		return nil
	}
	if info, ok := e.toolInfo(tool.Name()); ok && info.OutputSchema != nil {
		return info.OutputSchema
	}
	if s, ok := tool.(tools.OutputSchemer); ok {
		return s.OutputSchema()
	}
	return nil
}

func toolPromptGuidelines(tool tools.Tool) []string {
	c, ok := tool.(tools.PromptContributor)
	if !ok {
		return nil
	}
	guides := c.PromptGuidelines()
	if len(guides) == 0 {
		return nil
	}
	return append([]string(nil), guides...)
}

func (e *Engine) toolSourceInfo(name string) map[string]any {
	if _, ok := e.mcpInfo(name); ok {
		return builtinToolSource(mcpBuiltinPath)
	}
	if h := e.extensionHostForTool(name); h != nil {
		return e.extensionToolSource(h)
	}
	return builtinToolSource("builtin:" + name)
}

func (e *Engine) extensionHostForTool(name string) *ext.Host {
	if e == nil {
		return nil
	}
	var found *ext.Host
	for _, h := range e.Hosts {
		if h == nil {
			continue
		}
		if _, ok := h.ToolByName(name); ok {
			found = h
		}
	}
	return found
}

func (e *Engine) extensionToolSource(h *ext.Host) map[string]any {
	path := h.Name()
	info := map[string]any{
		"path": path, "source": path, "scope": "temporary", "origin": "top-level",
	}
	if e == nil {
		return info
	}
	for _, extn := range e.bugExts {
		if extn.Path != path {
			continue
		}
		if extn.Source != "" {
			info["source"] = extn.Source
		}
		if extn.Scope != "" {
			info["scope"] = extn.Scope
		}
		if extn.Origin != "" {
			info["origin"] = extn.Origin
		}
		if extn.BaseDir != "" {
			info["baseDir"] = extn.BaseDir
		}
		break
	}
	return info
}

func builtinToolSource(path string) map[string]any {
	return map[string]any{
		"path": path, "source": "builtin", "scope": "temporary", "origin": "top-level",
	}
}

func (e *Engine) commandInfo() []map[string]any {
	var out []map[string]any
	for _, c := range e.SlashCommands() {
		out = append(out, map[string]any{"name": c.Name, "description": c.Description, "source": "extension"})
	}
	for _, c := range slash.Builtins() {
		out = append(out, map[string]any{"name": c.Name, "description": c.Description, "source": "builtin"})
	}
	for _, s := range e.Skills {
		out = append(out, map[string]any{"name": s.Name, "description": s.Description, "source": "skill"})
	}
	for _, t := range e.Templates {
		out = append(out, map[string]any{"name": t.Name, "description": t.Description, "source": "prompt"})
	}
	return out
}

func (e *Engine) sessionInfo() map[string]any {
	m := map[string]any{"cwd": e.Opts.Cwd, "mode": e.modeName(), "hasUI": e.hasUI()}
	if e.Opts.Session != nil {
		m["id"] = e.Opts.Session.ID()
		m["file"] = e.Opts.Session.File()
		m["name"] = e.Opts.Session.Name()
		m["leafId"] = e.Opts.Session.LeafID()
	}
	m["provider"] = e.Provider
	m["model"] = e.Opts.Config.ResolvedModel()
	m["thinkingLevel"] = e.Opts.Config.Thinking
	m["idle"] = e.IsIdle()
	if len(e.Scoped) > 0 {
		var scoped []map[string]any
		for _, s := range e.Scoped {
			scoped = append(scoped, map[string]any{"provider": s.Provider, "id": s.ID, "thinking": s.Thinking})
		}
		m["scopedModels"] = scoped
	}
	return m
}

func (e *Engine) sessionEntries() []map[string]any {
	if e.Opts.Session == nil {
		return []map[string]any{}
	}
	return entriesToAny(e.Opts.Session.Entries())
}

func (e *Engine) sessionBranch() []map[string]any {
	if e.Opts.Session == nil {
		return []map[string]any{}
	}
	return entriesToAny(e.Opts.Session.GetBranch(""))
}

func entriesToAny(in []session.Entry) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, e := range in {
		item := map[string]any{"id": e.ID, "type": e.Type, "timestamp": e.Timestamp}
		if e.CustomType != "" {
			item["customType"] = e.CustomType
		}
		if e.Label != nil {
			item["label"] = *e.Label
		}
		out = append(out, item)
	}
	return out
}

func (e *Engine) doAppendEntry(customType string, data any) map[string]any {
	if e.Opts.Session == nil {
		return map[string]any{"error": "no session"}
	}
	ent, err := e.Opts.Session.AppendCustomEntry(customType, data)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	e.recordEntry(ent, nil)
	return map[string]any{"id": ent.ID}
}

func (e *Engine) doSetLabel(entryID, label string) map[string]any {
	if e.Opts.Session == nil {
		return map[string]any{"error": "no session"}
	}
	ent, err := e.Opts.Session.AppendLabel(entryID, label)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	return map[string]any{"id": ent.ID}
}

func (e *Engine) doSendMessage(args map[string]any) map[string]any {
	customType := argString(args, "customType")
	content := argString(args, "content")
	display := argBool(args, "display", true)
	deliverAs := argString(args, "deliverAs")
	if deliverAs == "" {
		deliverAs = "steer"
	}
	trigger := argBool(args, "triggerTurn", false)
	details := args["details"]
	busy := !e.IsIdle()
	// Steer during preparation is recorded by the loop as one user message.
	// A custom_message written now would be restored again on the next History.
	if e.Opts.Session != nil && customType != "" && (!e.isRunStarting() || deliverAs != "steer") {
		_, _ = e.Opts.Session.AppendCustomMessageDetails(customType, content, display, details)
	}
	switch deliverAs {
	case "nextTurn":
		e.mu.Lock()
		e.nextTurn = append(e.nextTurn, ai.Message{Role: ai.RoleUser, Content: content})
		e.mu.Unlock()
	case "followUp":
		if busy {
			e.PushFollow(content)
		}
	default: // steer
		if busy {
			e.PushSteer(content)
		}
	}
	if trigger && !busy && deliverAs != "nextTurn" && e.hasKick() {
		e.armCustomTrigger(customRun{
			CustomType: customType, Content: content, Display: display, Details: details,
		})
		e.kick("", nil)
	}
	return map[string]any{"ok": true}
}

func (e *Engine) takeHookMessages(start map[string]any, trigger *customRun) ([]ai.Message, []string) {
	m := asMap(start["message"])
	if m == nil {
		return nil, nil
	}
	customType := asString(m["customType"])
	content := asString(m["content"])
	if customType == "" && content == "" {
		return nil, nil
	}
	// The custom event already carries its trigger under message. A handler that
	// does not return one leaves that object in place; it is not a new message.
	if trigger != nil && customType == trigger.CustomType && content == trigger.Content {
		return nil, nil
	}
	display := true
	if v, ok := m["display"].(bool); ok {
		display = v
	}
	if e.Opts.Session != nil {
		_, _ = e.Opts.Session.AppendCustomMessageDetails(customType, content, display, m["details"])
	}
	if content == "" {
		return nil, nil
	}
	return []ai.Message{{Role: ai.RoleUser, Content: content}}, []string{content}
}

func (e *Engine) doSendUserMessage(_ *ext.Host, args map[string]any) map[string]any {
	content := argString(args, "content")
	deliverAs := argString(args, "deliverAs")
	expand := argBool(args, "expandPromptTemplates", false)
	var images []ai.ImageContent
	if raw, ok := args["images"].([]any); ok {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &images)
	}
	busy := !e.IsIdle()
	if busy && deliverAs == "" {
		return map[string]any{"error": "deliverAs required while streaming"}
	}
	text := content
	if expand {
		prep, err := e.preparePrompt(context.Background(), content, images)
		if err != nil {
			return map[string]any{"error": err.Error()}
		}
		if prep.Handled {
			return map[string]any{"ok": true, "handled": true}
		}
		text, images = prep.User, prep.Images
	}
	if busy {
		if deliverAs == "followUp" {
			e.PushFollowImages(text, images)
		} else {
			e.PushSteerImages(text, images)
		}
		return map[string]any{"ok": true}
	}
	e.kick(text, images)
	return map[string]any{"ok": true}
}

func (e *Engine) kick(user string, images []ai.ImageContent) {
	e.mu.Lock()
	fn := e.kickFn
	e.mu.Unlock()
	if fn != nil {
		fn(user, images)
	}
}

// TakeNextTurn drains messages queued with deliverAs nextTurn.
func (e *Engine) TakeNextTurn() []ai.Message {
	e.mu.Lock()
	out := e.nextTurn
	e.nextTurn = nil
	e.mu.Unlock()
	return out
}

func (e *Engine) doFork(entryID, position string) map[string]any {
	if e.Opts.Session == nil {
		return map[string]any{"error": "no session"}
	}
	if !e.sessionHook("session_before_fork") {
		return map[string]any{"cancelled": true}
	}
	if position == "" {
		position = "before"
	}
	child, text, err := e.Opts.Session.ForkFrom(entryID, e.Opts.Cwd, e.Opts.AgentDir, position)
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	e.DispatchEvent(context.Background(), "session_shutdown", map[string]any{"sessionId": e.sessionID()})
	e.AdoptSession(child)
	e.finishSessionChange()
	return map[string]any{"cancelled": false, "text": text, "file": child.File(), "id": child.ID()}
}

func (e *Engine) doExec(args map[string]any) map[string]any {
	cmdName := argString(args, "command")
	if cmdName == "" {
		return map[string]any{"error": "command required"}
	}
	argv := argStringSlice(args["args"])
	timeout := 30 * time.Second
	if v, ok := args["timeout"].(float64); ok && v > 0 {
		timeout = time.Duration(v) * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdName, argv...)
	cmd.Dir = e.Opts.Cwd
	out, err := cmd.CombinedOutput()
	code := 0
	killed := false
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = -1
		}
		if ctx.Err() != nil {
			killed = true
		}
	}
	return map[string]any{"stdout": string(out), "stderr": "", "code": code, "killed": killed}
}

func (e *Engine) applyExtModel(provider, id string) bool {
	if provider == "" || id == "" {
		return false
	}
	if vm, virt := e.lookupVirtual(provider, id); virt {
		if !e.virtualSelectable(vm) {
			return false
		}
	} else {
		store := auth.Open(e.Opts.AgentDir)
		ok := false
		for _, p := range auth.AuthenticatedIDs(store) {
			if p == provider {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	e.Provider = provider
	e.Opts.Config.Provider = provider
	e.Opts.Config.Model = id
	if fn := e.bindStream(provider); fn != nil {
		e.assignBaseStream(fn)
	}
	e.wrapVirtualRoute()
	if e.Opts.Session != nil {
		_, _ = e.Opts.Session.AppendModelChange(provider, id)
	}
	e.DispatchEvent(context.Background(), "model_select", map[string]any{"provider": provider, "model": id, "source": "set"})
	return true
}

func (e *Engine) doHostModelStream(h *ext.Host, name string, args map[string]any) map[string]any {
	if e.Stream == nil {
		return map[string]any{"error": "no stream"}
	}
	var msgs []ai.Message
	if raw, ok := args["messages"]; ok {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &msgs)
	}
	provider, modelID, caller := hostSamplingArgs(e, args)
	req := ai.Context{System: argString(args, "system"), Messages: msgs}
	es, err := e.directStream()(context.Background(), req, ai.Options{
		Model:           modelID,
		Provider:        provider,
		Thinking:        e.Opts.Config.Thinking,
		ThinkingDisplay: e.Opts.Config.ThinkingDisplay,
		SamplingParams:  ai.ResolveSamplingParams(provider, modelID, e.Opts.Config.Thinking, caller),
	})
	if err != nil {
		return map[string]any{"error": err.Error()}
	}
	if name == "model.complete" {
		_, final := es.Collect()
		if final == nil {
			return map[string]any{"error": "no message"}
		}
		b, _ := json.Marshal(final)
		var payload map[string]any
		_ = json.Unmarshal(b, &payload)
		return map[string]any{"message": payload}
	}
	go func() {
		for ev := range es.Events() {
			if h == nil {
				continue
			}
			b, _ := json.Marshal(ev)
			var payload map[string]any
			_ = json.Unmarshal(b, &payload)
			h.SendHostEvent(context.Background(), "model.stream", payload, false)
		}
	}()
	return map[string]any{"ok": true}
}

func hostSamplingArgs(e *Engine, args map[string]any) (provider, modelID string, caller map[string]any) {
	provider = argString(args, "provider")
	switch m := args["model"].(type) {
	case string:
		modelID = m
	case map[string]any:
		if provider == "" {
			provider = argString(m, "provider")
		}
		modelID = argString(m, "id")
	}
	if modelID == "" {
		modelID = argString(args, "id")
	}
	caller = samplingArg(args["samplingParams"])
	if opt := asStringMap(args["options"]); opt != nil {
		if provider == "" {
			provider = argString(opt, "provider")
		}
		if modelID == "" {
			if s, ok := opt["model"].(string); ok {
				modelID = s
			}
			if modelID == "" {
				modelID = argString(opt, "id")
			}
		}
		if len(caller) == 0 {
			caller = samplingArg(opt["samplingParams"])
		}
	}
	if provider == "" && e != nil {
		provider = e.Provider
	}
	if provider == "" && e != nil {
		provider = e.Opts.Config.ResolvedProvider()
	}
	if modelID == "" && e != nil {
		modelID = e.Opts.Config.ResolvedModel()
	}
	return provider, modelID, caller
}

func samplingArg(v any) map[string]any {
	raw, ok := v.(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	return models.MergeSamplingParams(nil, raw)
}

func (e *Engine) contextUsageMap() map[string]any {
	hist := e.History()
	window := e.ContextWindowFor(hist)
	tokens := e.ContextTokens(hist)
	var pct any
	if window > 0 && tokens > 0 {
		pct = float64(tokens) * 100 / float64(window)
	}
	var tok any = tokens
	if tokens == 0 {
		tok = nil
		pct = nil
	}
	return map[string]any{"tokens": tok, "contextWindow": window, "percent": pct}
}

func (e *Engine) fanoutBus(event string, data map[string]any) {
	if event == "" {
		return
	}
	for _, h := range e.Hosts {
		if h != nil && h.WantsBus(event) {
			h.SendHostEvent(context.Background(), "bus", map[string]any{"event": event, "data": data}, false)
		}
	}
}

func (e *Engine) setRenderer(dst *map[string]*ext.Host, customType string, h *ext.Host) {
	if customType == "" || h == nil {
		return
	}
	e.mu.Lock()
	if *dst == nil {
		*dst = map[string]*ext.Host{}
	}
	(*dst)[customType] = h
	e.mu.Unlock()
}

// TransformMarkdown runs registered extension markdown transformers.
func (e *Engine) TransformMarkdown(markdown, messageType string, streaming bool) string {
	e.mu.Lock()
	hosts := append([]*ext.Host(nil), e.mdTransforms...)
	e.mu.Unlock()
	out := markdown
	for _, h := range hosts {
		if h == nil {
			continue
		}
		res := h.SendHostEvent(context.Background(), "markdown.transform", map[string]any{
			"markdown": out, "messageType": messageType, "isStreaming": streaming,
		}, true)
		if s := argString(res, "markdown"); s != "" {
			out = s
		}
	}
	return out
}

// RenderCustom asks the extension that registered a renderer for text/markdown.
func (e *Engine) RenderCustom(kind, customType string, data any) string {
	e.mu.Lock()
	var h *ext.Host
	if kind == "entry" {
		h = e.entryRender[customType]
	} else {
		h = e.msgRenderers[customType]
	}
	e.mu.Unlock()
	if h == nil {
		return ""
	}
	res := h.SendHostEvent(context.Background(), "render."+kind, map[string]any{"customType": customType, "data": data}, true)
	if s := argString(res, "text"); s != "" {
		return s
	}
	return argString(res, "markdown")
}

// AutocompleteQuery asks registered extension providers for suggestions.
func (e *Engine) AutocompleteQuery(text string) []map[string]any {
	e.mu.Lock()
	regs := append([]autoCompleteReg(nil), e.autoComplete...)
	e.mu.Unlock()
	var out []map[string]any
	for _, r := range regs {
		if r.host == nil {
			continue
		}
		if len(r.triggers) > 0 && !hasTrigger(text, r.triggers) {
			continue
		}
		res := r.host.SendHostEvent(context.Background(), "autocomplete.query", map[string]any{
			"text": text, "triggerCharacters": r.triggers,
		}, true)
		out = append(out, anyMaps(res["items"])...)
	}
	return out
}

// CommandArgCompletions asks the extension that owns a slash command for items.
func (e *Engine) CommandArgCompletions(name, prefix string) []map[string]any {
	e.mu.Lock()
	var host *ext.Host
	orig := name
	for _, c := range e.extCommands {
		if c.Name == name {
			host = c.Host
			orig = c.Orig
			break
		}
	}
	e.mu.Unlock()
	if host == nil {
		return nil
	}
	res := host.SendHostEvent(context.Background(), "command.complete", map[string]any{
		"name": orig, "prefix": prefix,
	}, true)
	return anyMaps(res["items"])
}

func hasTrigger(text string, triggers []string) bool {
	if text == "" {
		return false
	}
	for _, t := range triggers {
		if t != "" && strings.Contains(text, t) {
			return true
		}
	}
	return false
}

func anyMaps(v any) []map[string]any {
	switch t := v.(type) {
	case []map[string]any:
		return t
	case []any:
		out := make([]map[string]any, 0, len(t))
		for _, x := range t {
			if m, ok := x.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func (e *Engine) providerSnapshot(id string) map[string]any {
	if id == "" {
		id = e.Provider
	}
	spec, ok := models.LookupProvider(id)
	if !ok {
		return map[string]any{}
	}
	return map[string]any{
		"id": spec.ID, "name": spec.Name, "baseURL": spec.BaseURL,
		"defaultAPI": spec.DefaultAPI, "defaultID": spec.DefaultID, "env": spec.Env,
	}
}

func providerDisplayName(id string) string {
	if p, ok := auth.Lookup(id); ok {
		if p.APIKey != nil && p.APIKey.Name != "" {
			return p.APIKey.Name
		}
		if p.OAuth != nil {
			return p.OAuth.Name()
		}
	}
	if spec, ok := models.LookupProvider(id); ok && spec.Name != "" {
		return spec.Name
	}
	return id
}

func (e *Engine) providerAuthStatus(id string) map[string]any {
	if id == "" {
		id = e.Provider
	}
	st := auth.CheckAuth(auth.Open(e.Opts.AgentDir), id)
	if st == nil {
		return map[string]any{"ok": false}
	}
	return map[string]any{"ok": true, "type": st.Type, "source": st.Source}
}

// RenderTool asks a registered tool renderer for call/result text.
// durationMs is the recorded execution time for a finished result. Nil omits
// the field, which is the call phase and any result stored before durations
// were recorded. A pointer to 0 is a finished call under one millisecond.
func (e *Engine) RenderTool(phase, name string, args any, result string, durationMs *int) string {
	e.mu.Lock()
	h := e.toolRender[name]
	e.mu.Unlock()
	if h == nil {
		return ""
	}
	res := h.SendHostEvent(context.Background(), "render.tool", toolRenderPayload(phase, name, args, result, durationMs, e.Opts.Config.OutputPadN()), true)
	if s := argString(res, "text"); s != "" {
		return s
	}
	return argString(res, "markdown")
}

func toolRenderPayload(phase, name string, args any, result string, durationMs *int, outputPad int) map[string]any {
	payload := map[string]any{
		"phase": phase, "name": name, "args": args, "result": result,
	}
	if durationMs != nil {
		payload["durationMs"] = *durationMs
	}
	payload["outputPad"] = outputPad
	return payload
}

func modelsToAny(in []models.Model) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, m := range in {
		out = append(out, modelToAny(m))
	}
	return out
}

func modelToAny(m models.Model) map[string]any {
	b, _ := json.Marshal(m)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}
