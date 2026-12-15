package ai

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Lowpower/pigo/internal/models"
)

// ClientConfig is the resolved auth/transport for one API factory call.
type ClientConfig struct {
	APIKey     string
	BaseURL    string
	Headers    map[string]string
	HTTPClient *http.Client
	Transport  string
}

// APIFactory builds a StreamFn from resolved client config.
type APIFactory func(ClientConfig) StreamFn

var (
	apiMu       sync.Mutex
	apiByID     = map[string]APIFactory{}
	idleTimeout = 5 * time.Minute
)

func init() {
	registerBuiltinAPIs()
}

func registerBuiltinAPIs() {
	RegisterAPI("anthropic-messages", func(cfg ClientConfig) StreamFn {
		base := strings.TrimRight(cfg.BaseURL, "/")
		if base == "" {
			base = defaultAnthropicBaseURL
		}
		return (&AnthropicClient{BaseURL: base, APIKey: cfg.APIKey, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("openai-completions", func(cfg ClientConfig) StreamFn {
		base := strings.TrimRight(cfg.BaseURL, "/")
		if base == "" {
			base = "https://api.openai.com"
		}
		return (&OpenAICompletionsClient{BaseURL: base, APIKey: cfg.APIKey, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("openai-responses", func(cfg ClientConfig) StreamFn {
		return (&OpenAIResponsesClient{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("google-generative-ai", func(cfg ClientConfig) StreamFn {
		return (&GoogleClient{APIKey: cfg.APIKey, BaseURL: cfg.BaseURL, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("bedrock-converse-stream", func(cfg ClientConfig) StreamFn {
		return (&BedrockClient{APIKey: cfg.APIKey, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("opencode", func(cfg ClientConfig) StreamFn {
		base := strings.TrimRight(cfg.BaseURL, "/")
		if base == "" {
			base = os.Getenv("OPENCODE_BASE_URL")
		}
		if base == "" {
			base = defaultOpenCodeBaseURL
		}
		cfg.BaseURL = strings.TrimRight(base, "/")
		return openCodeMux(cfg)
	})
	RegisterAPI("azure-openai-responses", func(cfg ClientConfig) StreamFn {
		base, err := resolveAzureEndpoint(cfg.BaseURL)
		headers := map[string]string{}
		for k, v := range cfg.Headers {
			headers[k] = v
		}
		if headers["api-version"] == "" {
			headers["api-version"] = azureAPIVersion()
		}
		if err != nil {
			return func(_ context.Context, _ Context, opts Options) (*EventStream, error) {
				return errorStreamProvider(opts.Model, "azure-openai-responses", err.Error()), nil
			}
		}
		return (&OpenAIResponsesClient{
			BaseURL: base, APIKey: cfg.APIKey, Headers: headers, HTTPClient: httpClient(cfg), API: "azure-openai-responses",
		}).StreamFn()
	})
	RegisterAPI("google-vertex", func(cfg ClientConfig) StreamFn {
		return (&GoogleClient{
			APIKey:     cfg.APIKey,
			BaseURL:    cfg.BaseURL,
			Project:    envKey("GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT"),
			Location:   envKey("GOOGLE_CLOUD_LOCATION", "GOOGLE_CLOUD_REGION"),
			Headers:    cfg.Headers,
			HTTPClient: httpClient(cfg),
			Vertex:     true,
		}).StreamFn()
	})
	RegisterAPI("mistral-conversations", func(cfg ClientConfig) StreamFn {
		base := strings.TrimRight(cfg.BaseURL, "/")
		if base == "" {
			base = "https://api.mistral.ai"
		}
		return (&MistralClient{BaseURL: base, APIKey: cfg.APIKey, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("pigo-messages", func(cfg ClientConfig) StreamFn {
		return (&PigoMessagesClient{BaseURL: cfg.BaseURL, APIKey: cfg.APIKey, Headers: cfg.Headers, HTTPClient: httpClient(cfg)}).StreamFn()
	})
	RegisterAPI("openai-codex-responses", func(cfg ClientConfig) StreamFn {
		base := strings.TrimRight(cfg.BaseURL, "/")
		if base == "" {
			base = defaultCodexBaseURL
		}
		return func(ctx context.Context, reqCtx Context, opts Options) (*EventStream, error) {
			c := &OpenAICodexClient{
				BaseURL: base, APIKey: cfg.APIKey, Headers: codexHeaders(cfg, opts.Provider, opts.Model),
				HTTPClient: httpClient(cfg), Transport: cfg.Transport,
			}
			return c.StreamFn()(ctx, reqCtx, opts)
		}
	})
}

// codexHeaders copies auth headers, then models.json provider headers, then the
// model's headers. A non-empty value replaces the same name, ignoring letter case.
// An empty value does not remove a header. originator falls back to pigo.
func codexHeaders(cfg ClientConfig, provider, modelID string) map[string]string {
	headers := make(map[string]string, len(cfg.Headers))
	for k, v := range cfg.Headers {
		headers[k] = v
	}
	if p, ok := models.UserJSONProviderByID(provider); ok {
		overlayHeaders(headers, p.Headers)
	}
	if m, ok := models.Lookup(provider, modelID); ok {
		overlayHeaders(headers, m.Headers)
	}
	if !nonEmptyHeader(headers, "originator") {
		for k := range headers {
			if strings.EqualFold(k, "originator") {
				delete(headers, k)
			}
		}
		headers["originator"] = "pigo"
	}
	if headers["OpenAI-Beta"] == "" {
		headers["OpenAI-Beta"] = openaiBetaSSE
	}
	if headers["chatgpt-account-id"] == "" {
		if id := extractCodexAccountID(cfg.APIKey); id != "" {
			headers["chatgpt-account-id"] = id
		}
	}
	return headers
}

// overlayHeaders merges src onto dst. Empty values are skipped.
func overlayHeaders(dst, src map[string]string) {
	for name, value := range src {
		if value == "" {
			continue
		}
		for existing := range dst {
			if strings.EqualFold(existing, name) && existing != name {
				delete(dst, existing)
			}
		}
		dst[name] = value
	}
}

func nonEmptyHeader(h map[string]string, name string) bool {
	v, ok := lookupHeader(h, name)
	return ok && v != ""
}

// RegisterAPI adds or replaces an API stream factory.
func RegisterAPI(id string, f APIFactory) {
	apiMu.Lock()
	defer apiMu.Unlock()
	apiByID[id] = f
}

// LookupAPI returns a registered API factory.
func LookupAPI(id string) (APIFactory, bool) {
	apiMu.Lock()
	defer apiMu.Unlock()
	f, ok := apiByID[id]
	return f, ok
}

// SetHTTPIdleTimeout sets how long a provider response may go without bytes.
// Zero disables the limit. It is not a cap on the total length of a stream.
func SetHTTPIdleTimeout(d time.Duration) {
	apiMu.Lock()
	defer apiMu.Unlock()
	idleTimeout = d
}

// CurrentHTTPIdleTimeout is the process-wide limit from SetHTTPIdleTimeout.
func CurrentHTTPIdleTimeout() time.Duration {
	apiMu.Lock()
	defer apiMu.Unlock()
	return idleTimeout
}

func httpClient(cfg ClientConfig) *http.Client {
	if cfg.HTTPClient != nil {
		return cfg.HTTPClient
	}
	return defaultHTTPClient()
}

// StreamFor dispatches by models.APIFor(provider, opts.Model).
func StreamFor(provider string, cfg ClientConfig) StreamFn {
	return func(ctx context.Context, reqCtx Context, opts Options) (*EventStream, error) {
		if opts.Provider == "" {
			opts.Provider = provider
		}
		opts.requestedThinking = opts.Thinking
		opts.Thinking, _ = resolvedThinking(opts)
		opts.ThinkingBudget = models.BudgetTokens(opts.Thinking)
		c := cfg
		if m, ok := models.Lookup(provider, opts.Model); ok && m.BaseURL != "" && c.BaseURL == "" {
			c.BaseURL = m.BaseURL
		}
		if c.BaseURL == "" {
			if spec, ok := models.LookupProvider(provider); ok {
				c.BaseURL = spec.BaseURL
			}
		}
		if spec, ok := models.LookupProvider(provider); ok && len(spec.Headers) > 0 {
			merged := make(map[string]string, len(spec.Headers)+len(c.Headers))
			for k, v := range spec.Headers {
				merged[k] = v
			}
			for k, v := range c.Headers {
				merged[k] = v
			}
			c.Headers = merged
		}
		c.BaseURL = expandPlaceholders(c.BaseURL)
		if provider == "github-copilot" {
			merged := make(map[string]string, len(c.Headers)+3)
			for k, v := range c.Headers {
				merged[k] = v
			}
			for k, v := range buildCopilotDynamicHeaders(reqCtx.Messages) {
				merged[k] = v
			}
			c.Headers = merged
		}
		api := resolveWireAPI(provider, opts.Model, models.APIFor(provider, opts.Model))
		if api == "" {
			api = "unknown"
		}
		if provider == "azure" {
			base, err := resolveAzureEndpoint(c.BaseURL)
			if err != nil {
				return errorStreamProvider(opts.Model, api, err.Error()), nil
			}
			c.BaseURL = base
			headers := map[string]string{}
			for k, v := range c.Headers {
				headers[k] = v
			}
			if headers["api-version"] == "" {
				headers["api-version"] = azureAPIVersion()
			}
			c.Headers = headers
		}
		if provider == "cloudflare-ai-gateway" {
			c.BaseURL = cloudflareGatewayBaseURL(api, c.BaseURL)
		}
		f, ok := LookupAPI(api)
		if !ok {
			return errorStreamProvider(opts.Model, api, fmt.Sprintf("unknown api %q", api)), nil
		}
		return f(c)(ctx, reqCtx, opts)
	}
}

func copilotStreamAPI(provider, model, api string) string {
	spec, ok := models.LookupProvider(provider)
	if !ok {
		return api
	}
	if m, found := models.Lookup(provider, model); found && m.API != "" && m.API != spec.DefaultAPI {
		return m.API
	}
	if guessed := guessCopilotAPI(model); guessed != "" {
		return guessed
	}
	return api
}

// StreamWithAuth builds a StreamFn from resolved provider auth.
func StreamWithAuth(provider, apiKey, baseURL string, headers map[string]string) StreamFn {
	return StreamFor(provider, ClientConfig{APIKey: apiKey, BaseURL: baseURL, Headers: headers})
}

var placeholderRE = regexp.MustCompile(`\{[A-Z][A-Z0-9_]*\}`)

func expandPlaceholders(s string) string {
	if s == "" || !strings.Contains(s, "{") {
		return s
	}
	return placeholderRE.ReplaceAllStringFunc(s, func(tok string) string {
		if v := os.Getenv(tok[1 : len(tok)-1]); v != "" {
			return v
		}
		return tok
	})
}

func azureResolvedBaseURL() string {
	if v := strings.TrimRight(strings.TrimSpace(os.Getenv("AZURE_OPENAI_BASE_URL")), "/"); v != "" {
		return v
	}
	if res := strings.TrimSpace(os.Getenv("AZURE_OPENAI_RESOURCE_NAME")); res != "" {
		return "https://" + res + ".openai.azure.com/openai/v1"
	}
	return ""
}

// resolveAzureEndpoint picks an Azure base URL and normalizes Azure hosts to
// /openai/v1. A non-Azure host, such as a test server, is left unchanged.
func resolveAzureEndpoint(base string) (string, error) {
	base = strings.TrimSpace(base)
	if base == "" {
		base = azureResolvedBaseURL()
	}
	base = strings.TrimSpace(base)
	if base == "" {
		return "", fmt.Errorf("azure OpenAI base URL is required. Set AZURE_OPENAI_BASE_URL or AZURE_OPENAI_RESOURCE_NAME")
	}
	return normalizeAzureBaseURL(base)
}

func normalizeAzureBaseURL(base string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid Azure OpenAI base URL: %s", base)
	}
	host := strings.ToLower(u.Hostname())
	if !strings.HasSuffix(host, ".openai.azure.com") &&
		!strings.HasSuffix(host, ".cognitiveservices.azure.com") &&
		!strings.HasSuffix(host, ".ai.azure.com") {
		return trimmed, nil
	}
	path := strings.TrimRight(u.EscapedPath(), "/")
	if path == "" || path == "/openai" || path == "/openai/v1/responses" {
		u.Path = "/openai/v1"
		u.RawQuery = ""
		u.Fragment = ""
		return strings.TrimRight(u.String(), "/"), nil
	}
	return trimmed, nil
}

func envKey(names ...string) string {
	for _, n := range names {
		if v := os.Getenv(n); v != "" {
			return v
		}
	}
	return ""
}

func bedrockAmbient() bool {
	if os.Getenv("AWS_BEARER_TOKEN_BEDROCK") != "" || os.Getenv("AWS_PROFILE") != "" {
		return true
	}
	if os.Getenv("AWS_ACCESS_KEY_ID") != "" && os.Getenv("AWS_SECRET_ACCESS_KEY") != "" {
		return true
	}
	if os.Getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI") != "" || os.Getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI") != "" {
		return true
	}
	return os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE") != ""
}
