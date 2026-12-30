package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/cachewarm"
	"github.com/Lowpower/pigo/internal/compaction"
	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/models"
)

// contextSafetyTokens is the fixed margin pi v1.3.0 keeps below the window
// when it turns an input estimate into an output cap.
const contextSafetyTokens = 4096

// clampMaxTokensToContext fits outputCap into the context window.
// A non-positive outputCap stays unset. A non-positive window does not
// subtract the estimate. Otherwise the result is
// min(outputCap, max(1, window-estimated-margin)).
func clampMaxTokensToContext(window, estimated, outputCap int) int {
	if outputCap <= 0 {
		return 0
	}
	if window <= 0 {
		return outputCap
	}
	available := window - estimated - contextSafetyTokens
	if available < 1 {
		available = 1
	}
	if outputCap < available {
		return outputCap
	}
	return available
}

type providerBackup struct {
	id      string
	spec    models.ProviderSpec
	hadSpec bool
	auth    auth.Provider
	hadAuth bool
}

func (e *Engine) applyProviders() {
	for _, h := range e.Hosts {
		if h == nil {
			continue
		}
		h.SetProviderHook(func(id string, args map[string]any, drop bool) {
			if drop {
				e.dropProvider(id)
				return
			}
			e.installProvider(h, id, args)
		})
		for _, p := range h.Providers() {
			e.installProvider(h, p.ID, p.Args)
		}
	}
}

func (e *Engine) dropAllProviders() {
	e.mu.Lock()
	ids := make([]string, 0, len(e.extProviderIDs))
	for id := range e.extProviderIDs {
		ids = append(ids, id)
	}
	e.mu.Unlock()
	for _, id := range ids {
		e.dropProvider(id)
	}
}

func (e *Engine) installProvider(h *ext.Host, id string, args map[string]any) {
	if id == "" {
		return
	}
	if args == nil {
		args = map[string]any{}
	}
	stream, _ := args["stream"].(bool)
	api, _ := args["api"].(string)
	if !stream && api != "" {
		if _, ok := ai.LookupAPI(api); !ok {
			fmt.Fprintf(os.Stderr, "pigo: extension provider %q: unknown api %q (skipped)\n", id, api)
			return
		}
	}
	if !stream && api == "" {
		fmt.Fprintf(os.Stderr, "pigo: extension provider %q: missing api (skipped)\n", id)
		return
	}

	e.mu.Lock()
	if e.extProviderIDs == nil {
		e.extProviderIDs = map[string]bool{}
	}
	if e.providerBackup == nil {
		e.providerBackup = map[string]providerBackup{}
	}
	if e.extStreams == nil {
		e.extStreams = map[string]ai.StreamFn{}
	}
	if !e.extProviderIDs[id] {
		spec, ok := models.LookupProvider(id)
		ap, aok := auth.Lookup(id)
		e.providerBackup[id] = providerBackup{id: id, spec: spec, hadSpec: ok, auth: ap, hadAuth: aok}
		e.extProviderIDs[id] = true
	}
	e.mu.Unlock()

	spec := withBuiltinImageModels(parseProviderSpec(id, args))
	providerHeaders := stringMap(args["headers"])
	modelHeaders := extensionModelHeaders(args["models"])
	if asBool(args["refreshModels"]) {
		host := h
		spec.RefreshModels = func(store models.CatalogStore) error {
			list, err := host.RefreshModels(context.Background())
			if err != nil {
				return err
			}
			var modelsOut []models.Model
			raw := make([]any, 0, len(list))
			for _, m := range list {
				modelsOut = append(modelsOut, modelFromMap(id, m))
				raw = append(raw, m)
			}
			if store != nil {
				_ = store.Write(id, models.StoreEntry{Models: modelsOut})
			}
			models.SetExtensionHeaders(id, providerHeaders, extensionModelHeaders(raw))
			models.SetRemoteOverlay(id, modelsOut)
			return nil
		}
	}
	models.RegisterProvider(spec)
	models.SetExtensionHeaders(id, providerHeaders, modelHeaders)

	key := expandEnvRef(asString(args["apiKey"]))
	headers := providerHeaders
	baseURL := asString(args["baseUrl"])
	if stream {
		e.mu.Lock()
		e.extStreams[id] = h.Stream(id)
		e.mu.Unlock()
	} else {
		fn := ai.StreamWithAuth(id, key, baseURL, headers)
		e.mu.Lock()
		e.extStreams[id] = fn
		e.mu.Unlock()
	}

	if oauth, ok := args["oauth"].(map[string]any); ok && oauth != nil {
		auth.RegisterProvider(auth.Provider{
			ID:    id,
			OAuth: extOAuth{host: h, name: asString(oauth["name"]), sub: asBool(oauth["isSubscription"])},
		})
	} else if key != "" || asString(args["apiKey"]) != "" {
		envKey := asString(args["apiKey"])
		auth.RegisterProvider(auth.Provider{
			ID: id,
			APIKey: &auth.APIKeyHandler{
				Name: asString(args["name"]),
				Env:  envNames(envKey),
				Login: func(ix auth.Interaction) (auth.Credential, error) {
					if ix.Prompt == nil {
						return auth.Credential{}, fmt.Errorf("no prompt available")
					}
					got, err := ix.Prompt(auth.Prompt{Type: auth.PromptSecret, Message: id + " API key:"})
					if err != nil {
						return auth.Credential{}, err
					}
					return auth.Credential{Type: auth.TypeAPIKey, Key: got}, nil
				},
			},
		})
	}
}

func (e *Engine) dropProvider(id string) {
	models.ClearExtensionHeaders(id)
	e.mu.Lock()
	b, ok := e.providerBackup[id]
	delete(e.extProviderIDs, id)
	delete(e.extStreams, id)
	delete(e.providerBackup, id)
	e.mu.Unlock()
	if !ok {
		models.UnregisterProvider(id)
		auth.UnregisterProvider(id)
		return
	}
	if b.hadSpec {
		models.RegisterProvider(b.spec)
	} else {
		models.UnregisterProvider(id)
	}
	if b.hadAuth {
		auth.RegisterProvider(b.auth)
	} else {
		auth.UnregisterProvider(id)
	}
}

func parseProviderSpec(id string, args map[string]any) models.ProviderSpec {
	spec := models.ProviderSpec{
		ID:         id,
		BaseURL:    asString(args["baseUrl"]),
		DefaultAPI: asString(args["api"]),
	}
	if raw, ok := args["models"].([]any); ok {
		for _, item := range raw {
			m, _ := item.(map[string]any)
			if m == nil {
				continue
			}
			md := modelFromMap(id, m)
			if md.ID == "" {
				continue
			}
			spec.Models = append(spec.Models, md)
			if spec.DefaultID == "" {
				spec.DefaultID = md.ID
			}
		}
	}
	return spec
}

// withBuiltinImageModels keeps the provider's image models when a
// registration lists no models. A listed set, typed or not, replaces every
// type the provider had.
func withBuiltinImageModels(spec models.ProviderSpec) models.ProviderSpec {
	if len(spec.Models) > 0 {
		return spec
	}
	prev, ok := models.LookupProvider(spec.ID)
	if !ok {
		return spec
	}
	for _, m := range prev.Models {
		if m.ModelType() == "image" {
			spec.Models = append(spec.Models, m)
		}
	}
	return spec
}

func extensionModelHeaders(raw any) map[string]map[string]string {
	list, _ := raw.([]any)
	if len(list) == 0 {
		return nil
	}
	out := map[string]map[string]string{}
	for _, item := range list {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		id := asString(m["id"])
		if id == "" {
			id = asString(m["name"])
		}
		headers := stringMap(m["headers"])
		if id == "" || len(headers) == 0 {
			continue
		}
		out[models.ExtensionHeaderKey(asString(m["type"]), id)] = headers
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func modelFromMap(provider string, m map[string]any) models.Model {
	md := models.Model{
		Provider: provider,
		ID:       asString(m["id"]),
		Type:     asString(m["type"]),
		API:      asString(m["api"]),
		BaseURL:  asString(m["baseUrl"]),
	}
	if md.ID == "" {
		md.ID = asString(m["name"])
	}
	if raw, ok := m["samplingParams"].(map[string]any); ok {
		md.SamplingParams = models.MergeSamplingParams(nil, raw)
	}
	md.Rank = asInt(m["rank"])
	md.Label = asString(m["label"])
	return md
}

func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	default:
		return 0
	}
}

func expandEnvRef(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "${") && strings.HasSuffix(s, "}") {
		return os.Getenv(s[2 : len(s)-1])
	}
	if strings.HasPrefix(s, "$") && len(s) > 1 {
		return os.Getenv(s[1:])
	}
	return s
}

func envNames(ref string) []string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "${") && strings.HasSuffix(ref, "}") {
		return []string{ref[2 : len(ref)-1]}
	}
	if strings.HasPrefix(ref, "$") && len(ref) > 1 {
		return []string{ref[1:]}
	}
	return nil
}

type extOAuth struct {
	host *ext.Host
	name string
	sub  bool
}

func (o extOAuth) Name() string         { return o.name }
func (o extOAuth) LoginLabel() string   { return o.name }
func (o extOAuth) IsSubscription() bool { return o.sub }

func (o extOAuth) Login(ix auth.Interaction) (auth.Credential, error) {
	ctx := ix.Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := o.host.OAuth(ctx, "login", nil)
	if err != nil {
		return auth.Credential{}, err
	}
	return credFromOAuth(res), nil
}

func (o extOAuth) Refresh(ctx context.Context, cred auth.Credential) (auth.Credential, error) {
	res, err := o.host.OAuth(ctx, "refresh", credPayload(cred))
	if err != nil {
		return auth.Credential{}, err
	}
	out := credFromOAuth(res)
	if out.Access == "" {
		return cred, nil
	}
	return out, nil
}

func (o extOAuth) ToAuth(cred auth.Credential) (auth.ModelAuth, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if cred.Expires > 0 && time.Now().UnixMilli() >= cred.Expires {
		if next, err := o.Refresh(ctx, cred); err == nil {
			cred = next
		}
	}
	res, err := o.host.OAuth(ctx, "get_api_key", credPayload(cred))
	if err != nil {
		return auth.ModelAuth{}, err
	}
	key := asString(res["apiKey"])
	if key == "" {
		key = cred.Access
	}
	return auth.ModelAuth{APIKey: key}, nil
}

func credFromOAuth(res map[string]any) auth.Credential {
	c := auth.Credential{Type: auth.TypeOAuth, Access: asString(res["access"]), Refresh: asString(res["refresh"])}
	switch v := res["expires"].(type) {
	case float64:
		c.Expires = int64(v)
	case int64:
		c.Expires = v
	case int:
		c.Expires = int64(v)
	}
	return c
}

func credPayload(c auth.Credential) map[string]any {
	return map[string]any{
		"access":  c.Access,
		"refresh": c.Refresh,
		"expires": c.Expires,
	}
}

// withSamplingOpts fills an empty provider from the session and attaches the
// catalog samplingParams for opts.Thinking. Caller keys already on opts win per field.
func (e *Engine) withSamplingOpts(opts ai.Options) ai.Options {
	if opts.Provider == "" {
		opts.Provider = e.activeProvider()
	}
	opts.SamplingParams = ai.ResolveSamplingParams(opts.Provider, opts.Model, opts.Thinking, opts.SamplingParams)
	return opts
}

func (e *Engine) bindStream(provider string) ai.StreamFn {
	e.mu.Lock()
	fn := e.extStreams[provider]
	e.mu.Unlock()
	if fn != nil {
		return e.gatedStream(fn)
	}
	transport := e.Opts.Config.Transport
	if sf := boundStream(e.Opts.AgentDir, provider, transport); sf != nil {
		e.mu.Lock()
		e.boundTransport = transport
		e.mu.Unlock()
		return e.gatedStream(sf)
	}
	return e.gatedStream(nil)
}

// RebindStream rebuilds the current provider stream so a changed transport
// is used on the next request.
func (e *Engine) RebindStream() {
	if e == nil {
		return
	}
	if fn := e.bindStream(e.activeProvider()); fn != nil {
		e.assignBaseStream(fn)
	}
}

// BoundTransport is the transport string captured by the current provider stream.
func (e *Engine) BoundTransport() string {
	if e == nil {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.boundTransport
}

func (e *Engine) gatedStream(fn ai.StreamFn) ai.StreamFn {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		opts = e.withSamplingOpts(opts)
		req = e.withToolTimeline(req, opts)
		req = e.withMidConvoSystem(req, opts)
		if cachewarm.IsRefresh(ctx) {
			// A refresh asks for one token. That replaces the context clamp.
			opts.MaxTokens = 1
			return fn(ctx, req, opts)
		}
		e.mu.Lock()
		stop := e.stopAfterTools
		e.stopAfterTools = false
		e.mu.Unlock()
		if stop {
			return ai.EmitMessage(ctx, &ai.AssistantMessage{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopStop,
				Content:    []*ai.Content{},
			}), nil
		}
		next, err := e.emitContext(ctx, req)
		if err != nil {
			return nil, err
		}
		req = e.withToolTimeline(next, opts)
		req = e.withMidConvoSystem(req, opts)
		if e.hasEvent("before_provider_headers") {
			res := e.DispatchEvent(ctx, "before_provider_headers", map[string]any{"headers": map[string]any{}})
			opts.ExtraHeaders = stringMap(res["headers"])
		}
		if e.hasEvent("before_provider_request") {
			opts.TransformBody = func(body []byte) []byte {
				var payload any
				if err := json.Unmarshal(body, &payload); err != nil {
					return body
				}
				res := e.DispatchEvent(ctx, "before_provider_request", map[string]any{"payload": payload})
				if p, ok := res["payload"]; ok {
					b, err := json.Marshal(p)
					if err == nil {
						return b
					}
				}
				return body
			}
		}
		if e.hasEvent("after_provider_response") {
			opts.OnHTTPResponse = func(status int, header http.Header) {
				e.DispatchEvent(ctx, "after_provider_response", map[string]any{
					"status": status, "headers": headerMap(header),
				})
			}
		}
		if e.hasEvent("provider_stream_event") {
			provider := opts.Provider
			if provider == "" {
				provider = e.Provider
			}
			modelID := opts.Model
			api := models.APIFor(provider, modelID)
			opts.OnProviderStreamEvent = func(data []byte) {
				var payload any
				if json.Unmarshal(data, &payload) != nil {
					return
				}
				e.DispatchEvent(ctx, "provider_stream_event", map[string]any{
					"provider": provider,
					"api":      api,
					"model":    modelID,
					"data":     payload,
				})
			}
		}
		opts.MaxTokens = e.clampRequestMaxTokens(req, opts)
		stream, err := fn(ctx, req, opts)
		if err != nil || stream == nil {
			return stream, err
		}
		return e.observeCacheWarm(ctx, stream, req, opts), nil
	}
}

// clampRequestMaxTokens limits this request's output to the room left in the
// window. The estimate counts provider usage first, then unmetered text at
// 3.5 characters per token. Compaction occupancy uses ceil(chars/4) instead.
// A caller MaxTokens is the cap; otherwise the catalog output limit is.
// Neither means the field stays unset.
func (e *Engine) clampRequestMaxTokens(req ai.Context, opts ai.Options) int {
	return clampMaxTokensToContext(
		e.requestContextWindow(opts),
		compaction.OutputContextTokens(req.Messages, req.System, req.Tools),
		e.requestOutputCap(opts),
	)
}

func (e *Engine) requestContextWindow(opts ai.Options) int {
	provider, id := e.streamTarget(opts)
	if vm, ok := e.lookupVirtual(provider, id); ok && vm.ContextWindow > 0 {
		return vm.ContextWindow
	}
	if m, ok := models.Lookup(provider, id); ok && m.ContextWindow > 0 {
		return m.ContextWindow
	}
	return e.ContextWindow()
}

func (e *Engine) requestOutputCap(opts ai.Options) int {
	if opts.MaxTokens > 0 {
		return opts.MaxTokens
	}
	provider, id := e.streamTarget(opts)
	if vm, ok := e.lookupVirtual(provider, id); ok && vm.MaxTokens > 0 {
		return vm.MaxTokens
	}
	return models.MaxTokens(provider, id)
}

func (e *Engine) streamTarget(opts ai.Options) (provider, id string) {
	provider = opts.Provider
	if provider == "" {
		provider = e.activeProvider()
	}
	id = opts.Model
	if id == "" {
		id = e.Opts.Config.ResolvedModel()
	}
	return provider, id
}
