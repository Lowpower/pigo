package ai

import (
	"net/http"
	"strings"

	"github.com/Lowpower/pigo/internal/models"
)

const (
	midConvoOutputConfigBeta    = "mid-conversation-output-config-2026-07-01"
	thinkingBindingControlsBeta = "thinking-binding-controls-2026-08-01"
	inlineToolsBeta             = "inline-tools-2026-09-15"

	affinityCompletions = "completions"
	affinityResponses   = "responses"

	// openCodeSessionHeaderName is required by OpenCode Zen. A missing value is a
	// 400, so it is sent whenever a session id exists, including cacheRetention none.
	openCodeSessionHeaderName = "x-opencode-session"
)

// thinkingFormatFor resolves the completions thinking wire format.
// Empty compat uses the Ant Ling host default. The old "ant-ling" value
// remains a deprecated alias for "deepseek".
func thinkingFormatFor(opts Options, c *models.Compat) string {
	format := ""
	if c != nil {
		format = strings.ToLower(strings.TrimSpace(c.ThinkingFormat))
	}
	if format == "ant-ling" {
		return "deepseek"
	}
	if format != "" {
		return format
	}
	if antLingThinkingHost(opts) {
		return "deepseek"
	}
	return ""
}

func antLingThinkingHost(opts Options) bool {
	if strings.EqualFold(opts.Provider, "ant-ling") {
		return true
	}
	base := ""
	if m, ok := models.Lookup(opts.Provider, opts.Model); ok {
		base = m.BaseURL
	}
	if base == "" {
		if spec, ok := models.LookupProvider(opts.Provider); ok {
			base = spec.BaseURL
		}
	}
	return strings.Contains(strings.ToLower(base), "api.ant-ling.com")
}

func lookupCompat(opts Options) *models.Compat {
	if opts.Provider == "" || opts.Model == "" {
		return nil
	}
	m, ok := models.Lookup(opts.Provider, opts.Model)
	if !ok {
		return nil
	}
	return m.Compat
}

func sessionAffinityHeaders(opts Options, kind string) map[string]string {
	if opts.SessionID == "" {
		return nil
	}
	c := lookupCompat(opts)
	if c == nil {
		return nil
	}
	format := strings.ToLower(strings.TrimSpace(c.SessionAffinityFormat))
	sid := opts.SessionID
	switch format {
	case "openrouter":
		return map[string]string{"x-session-id": sid}
	case "openai":
		h := map[string]string{
			"session_id":          sid,
			"x-client-request-id": sid,
		}
		if kind == affinityCompletions {
			h["x-session-affinity"] = sid
		}
		return h
	case "openai-nosession":
		h := map[string]string{"x-client-request-id": sid}
		if kind == affinityCompletions {
			h["x-session-affinity"] = sid
		}
		return h
	default:
		return nil
	}
}

func toolStrict(t Tool) bool {
	if t.ConstrainedSampling == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(t.ConstrainedSampling.Strict)) {
	case "prefer", "required", "true", "on":
		return true
	default:
		return false
	}
}

// toolStrictPrefer reports a JSON-schema tool that may be sent strict and
// downgraded after a provider grammar rejection. required, true, and on stay
// strict.
func toolStrictPrefer(t Tool) bool {
	cs := t.ConstrainedSampling
	if cs == nil || !strings.EqualFold(strings.TrimSpace(cs.Type), "json_schema") {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(cs.Strict), "prefer")
}

// sendChatStrict reports whether Chat Completions should set function.strict.
// Unknown providers stay off. Cerebras never sends the field.
func sendChatStrict(t Tool, opts Options) bool {
	if !toolStrict(t) || isCerebras(opts) {
		return false
	}
	c := lookupCompat(opts)
	return c != nil && c.SupportsStrictMode != nil && *c.SupportsStrictMode
}

func isCerebras(opts Options) bool {
	if strings.EqualFold(strings.TrimSpace(opts.Provider), "cerebras") {
		return true
	}
	m, ok := models.Lookup(opts.Provider, opts.Model)
	if !ok {
		return false
	}
	return strings.Contains(strings.ToLower(m.BaseURL), "cerebras.ai")
}

func longCacheOK(c *models.Compat) bool {
	if c == nil || c.SupportsLongCacheRetention == nil {
		return true
	}
	return *c.SupportsLongCacheRetention
}

func supportsMaxOutputTokens(opts Options) bool {
	c := lookupCompat(opts)
	if c == nil || c.SupportsMaxOutputTokens == nil {
		return true
	}
	return *c.SupportsMaxOutputTokens
}

// supportsEagerToolInputStreaming defaults to true. False omits
// eager_input_streaming and sends the legacy fine-grained tool-streaming beta
// when the request includes tools.
func supportsEagerToolInputStreaming(opts Options) bool {
	return compatDefault(lookupCompat(opts), func(c *models.Compat) *bool { return c.SupportsEagerToolInputStreaming }, true)
}

// supportsCacheControlOnTools defaults to true. False keeps cache_control off
// tool definitions. System and user breakpoints are unchanged.
func supportsCacheControlOnTools(opts Options) bool {
	return compatDefault(lookupCompat(opts), func(c *models.Compat) *bool { return c.SupportsCacheControlOnTools }, true)
}

// supportsTemperature defaults to true. False omits temperature.
func supportsTemperature(opts Options) bool {
	return compatDefault(lookupCompat(opts), func(c *models.Compat) *bool { return c.SupportsTemperature }, true)
}

// allowEmptySignature defaults to false. True replays an empty thinking
// signature as signature: "" instead of downgrading the block to text.
func allowEmptySignature(opts Options) bool {
	return compatDefault(lookupCompat(opts), func(c *models.Compat) *bool { return c.AllowEmptySignature }, false)
}

// supportsStrictTools defaults to false. True allows Anthropic strict tool schemas.
func supportsStrictTools(opts Options) bool {
	return compatDefault(lookupCompat(opts), func(c *models.Compat) *bool { return c.SupportsStrictTools }, false)
}

func compatDefault(c *models.Compat, field func(*models.Compat) *bool, whenUnset bool) bool {
	if c == nil || field == nil {
		return whenUnset
	}
	v := field(c)
	if v == nil {
		return whenUnset
	}
	return *v
}

func isOpenCodeProvider(provider string) bool {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "opencode", "opencode-go":
		return true
	default:
		return false
	}
}

func headerValue(h map[string]string, name string) (string, bool) {
	want := strings.ToLower(name)
	for k, v := range h {
		if strings.ToLower(k) == want {
			return v, true
		}
	}
	return "", false
}

func headerOwned(clientHeaders, extra map[string]string, name string) bool {
	if _, ok := headerValue(clientHeaders, name); ok {
		return true
	}
	_, ok := headerValue(extra, name)
	return ok
}

// applyOpenCodeSessionHeader sets x-opencode-session from SessionID.
// Client headers and ExtraHeaders already naming it are left alone; doHTTP
// and Google apply ExtraHeaders afterwards, including an empty value that deletes.
func applyOpenCodeSessionHeader(h http.Header, clientHeaders map[string]string, opts Options) {
	if !isOpenCodeProvider(opts.Provider) || opts.SessionID == "" {
		return
	}
	if headerOwned(clientHeaders, opts.ExtraHeaders, openCodeSessionHeaderName) {
		return
	}
	h.Set(openCodeSessionHeaderName, opts.SessionID)
}

// responsesOpenCodeHeader is the Responses-API form of applyOpenCodeSessionHeader.
// That client does not run doHTTP, so a caller header is returned here and a
// same-named client header is dropped when ExtraHeaders owns the name.
func responsesOpenCodeHeader(clientHeaders map[string]string, opts Options) (value string, set, dropClient bool) {
	if !isOpenCodeProvider(opts.Provider) || opts.SessionID == "" {
		return "", false, false
	}
	if v, ok := headerValue(opts.ExtraHeaders, openCodeSessionHeaderName); ok {
		return v, v != "", true
	}
	if _, ok := headerValue(clientHeaders, openCodeSessionHeaderName); ok {
		return "", false, false
	}
	return opts.SessionID, true, false
}

// basetenAffinityHeaders matches Fireworks Chat Completions affinity:
// session_id, x-client-request-id, and x-session-affinity. cacheRetention none
// suppresses them. The sessionAffinityFormat path is unchanged.
func basetenAffinityHeaders(opts Options) map[string]string {
	if !strings.EqualFold(strings.TrimSpace(opts.Provider), "baseten") {
		return nil
	}
	if opts.SessionID == "" || strings.EqualFold(strings.TrimSpace(opts.CacheRetention), "none") {
		return nil
	}
	sid := opts.SessionID
	return map[string]string{
		"session_id":          sid,
		"x-client-request-id": sid,
		"x-session-affinity":  sid,
	}
}

func applyBasetenAffinityHeaders(h http.Header, clientHeaders map[string]string, opts Options) {
	for k, v := range basetenAffinityHeaders(opts) {
		if headerOwned(clientHeaders, opts.ExtraHeaders, k) {
			continue
		}
		h.Set(k, v)
	}
}

func sendAnthropicSessionAffinity(opts Options) bool {
	if strings.EqualFold(strings.TrimSpace(opts.CacheRetention), "none") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(opts.Provider), "fireworks") {
		return true
	}
	c := lookupCompat(opts)
	return c != nil && c.SendSessionAffinityHeaders
}

func midConvoEffort(opts Options) bool {
	c := lookupCompat(opts)
	return c != nil && c.SupportsMidConvoEffort
}

func supportsMidConvoSystemMessages(opts Options) bool {
	c := lookupCompat(opts)
	return c != nil && c.SupportsMidConvoSystemMessages
}

func supportsMidConvoToolChanges(opts Options) bool {
	c := lookupCompat(opts)
	return c != nil && c.SupportsMidConvoToolChanges
}

// midConvoEffortTurn is a managed-effort request that actually sends adaptive thinking.
func midConvoEffortTurn(opts Options) bool {
	if !midConvoEffort(opts) {
		return false
	}
	canonical, _ := resolvedThinking(opts)
	return canonical != "" && canonical != "off"
}

// activeMidConvoEffort is the effort written on this turn's message marker.
func activeMidConvoEffort(opts Options) string {
	effort := strings.ToLower(strings.TrimSpace(anthropicEffort(opts)))
	switch effort {
	case "low", "medium", "high", "xhigh", "max":
		return effort
	default:
		return "high"
	}
}

func replayMidConvoEffort(msg *AssistantMessage, provider string) (string, bool) {
	if msg == nil || msg.API != "anthropic-messages" || msg.Provider != provider {
		return "", false
	}
	switch strings.ToLower(strings.TrimSpace(msg.ProviderThinkingLevel)) {
	case "low", "medium", "high", "xhigh", "max":
		return strings.ToLower(strings.TrimSpace(msg.ProviderThinkingLevel)), true
	default:
		return "", false
	}
}

func midConvoBetas(opts Options) []string {
	if !midConvoEffort(opts) {
		return nil
	}
	return []string{midConvoOutputConfigBeta, thinkingBindingControlsBeta}
}

func applyThinkingFormat(req map[string]any, opts Options) {
	c := lookupCompat(opts)
	format := thinkingFormatFor(opts, c)
	canonical, effort := resolvedThinking(opts)
	on := thinkingOn(canonical)
	switch format {
	case "zai":
		delete(req, "reasoning_effort")
		if on {
			req["thinking"] = map[string]any{"type": "enabled", "clear_thinking": false}
			if c != nil && c.SupportsReasoningEffort && effort != "" {
				req["reasoning_effort"] = effort
			}
		} else {
			req["thinking"] = map[string]any{"type": "disabled"}
			if effort != "" && c != nil && c.SupportsReasoningEffort {
				req["reasoning_effort"] = effort
			}
		}
	case "qwen":
		delete(req, "reasoning_effort")
		req["enable_thinking"] = on
		if effort != "" && c != nil && c.SupportsReasoningEffort {
			req["reasoning_effort"] = effort
		}
	case "qwen-chat-template":
		delete(req, "reasoning_effort")
		req["chat_template_kwargs"] = map[string]any{"enable_thinking": on, "preserve_thinking": true}
	case "chat-template":
		delete(req, "reasoning_effort")
		if c != nil {
			if kwargs := resolveTemplateVars(c.ChatTemplateKwargs, on, effort); kwargs != nil {
				req["chat_template_kwargs"] = kwargs
			}
		}
	case "baseten":
		delete(req, "reasoning_effort")
		if c != nil {
			if args := resolveTemplateVars(c.ChatTemplateArgs, on, effort); args != nil {
				req["chat_template_args"] = args
			}
			if c.SupportsReasoningEffort && effort != "" {
				req["reasoning_effort"] = effort
			}
		}
	case "deepseek":
		delete(req, "reasoning_effort")
		if on {
			req["thinking"] = map[string]any{"type": "enabled"}
			if c != nil && c.SupportsReasoningEffort && effort != "" {
				req["reasoning_effort"] = effort
			}
		} else {
			req["thinking"] = map[string]any{"type": "disabled"}
			if effort != "" && c != nil && c.SupportsReasoningEffort {
				req["reasoning_effort"] = effort
			}
		}
	case "openrouter":
		delete(req, "reasoning_effort")
		if effort != "" {
			req["reasoning"] = map[string]any{"effort": effort}
		} else if !on && !offExplicitlyUnsupported(opts) {
			req["reasoning"] = map[string]any{"effort": "none"}
		}
	case "ant-ling":
		// Deprecated alias for deepseek. thinkingFormatFor already rewrites it,
		// but a direct caller may still pass the old name through compat.
		delete(req, "reasoning_effort")
		if on {
			req["thinking"] = map[string]any{"type": "enabled"}
		} else {
			req["thinking"] = map[string]any{"type": "disabled"}
		}
	case "together":
		delete(req, "reasoning_effort")
		req["reasoning"] = map[string]any{"enabled": on}
		if effort != "" && c != nil && c.SupportsReasoningEffort {
			req["reasoning_effort"] = effort
		}
	case "string-thinking":
		delete(req, "reasoning_effort")
		if effort != "" {
			req["thinking"] = effort
		} else if !on && !offExplicitlyUnsupported(opts) {
			req["thinking"] = "none"
		}
	}
	if c != nil && c.VLLMPriority != nil {
		req["priority"] = c.VLLMPriority
	}
	if strings.EqualFold(opts.CacheRetention, "long") && longCacheOK(c) {
		req["prompt_cache_retention"] = "24h"
	}
}

func resolveTemplateVars(raw any, thinkingOn bool, effort string) map[string]any {
	m, ok := raw.(map[string]any)
	if !ok || len(m) == 0 {
		return nil
	}
	return substTemplateMap(m, thinkingOn, effort)
}

func substTemplateMap(m map[string]any, thinkingOn bool, effort string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		resolved, omit := substTemplateValue(v, thinkingOn, effort)
		if omit {
			continue
		}
		out[k] = resolved
	}
	return out
}

func substTemplateValue(v any, thinkingOn bool, effort string) (any, bool) {
	switch t := v.(type) {
	case map[string]any:
		if ref, ok := t["$var"].(string); ok && len(t) == 1 {
			switch ref {
			case "thinking.enabled":
				return thinkingOn, false
			case "thinking.effort":
				if effort == "" {
					return nil, true
				}
				return effort, false
			default:
				return v, false
			}
		}
		return substTemplateMap(t, thinkingOn, effort), false
	default:
		return v, false
	}
}

func promptCacheOptions(opts Options) map[string]any {
	c := lookupCompat(opts)
	if c == nil || !c.SupportsExplicitPromptCacheMode {
		return nil
	}
	ret := strings.ToLower(strings.TrimSpace(opts.CacheRetention))
	if ret == "none" {
		return map[string]any{"mode": "explicit"}
	}
	if ret == "long" && longCacheOK(c) {
		return map[string]any{"ttl": "30m"}
	}
	return nil
}

func promptCacheRetention24h(opts Options) bool {
	c := lookupCompat(opts)
	if c != nil && c.SupportsExplicitPromptCacheMode {
		return false
	}
	return strings.EqualFold(opts.CacheRetention, "long") && longCacheOK(c)
}
