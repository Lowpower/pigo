package models

type extraProvider struct {
	ID         string
	Name       string
	DefaultAPI string
	DefaultID  string
	BaseURL    string
	Env        []string
	Headers    map[string]string
}

// Offline fallback ids (one model each).
// PrepareCatalog overlays the remote list when network is allowed.
var extraProviders = []extraProvider{
	{ID: "ant-ling", Name: "Ant Ling API key", DefaultAPI: "openai-completions", DefaultID: "Ling-3.1-flash", BaseURL: "https://api.ant-ling.com/v1", Env: []string{"ANT_LING_API_KEY"}},
	{ID: "baseten", Name: "Baseten API key", DefaultAPI: "openai-completions", DefaultID: "zai-org/GLM-5.2", BaseURL: "https://inference.baseten.co/v1", Env: []string{"BASETEN_API_KEY"}},
	{ID: "cerebras", Name: "Cerebras API key", DefaultAPI: "openai-completions", DefaultID: "gpt-oss-120b", BaseURL: "https://api.cerebras.ai/v1", Env: []string{"CEREBRAS_API_KEY"}},
	{ID: "deepseek", Name: "DeepSeek API key", DefaultAPI: "openai-completions", DefaultID: "deepseek-v4-pro", BaseURL: "https://api.deepseek.com", Env: []string{"DEEPSEEK_API_KEY"}},
	{ID: "groq", Name: "Groq API key", DefaultAPI: "openai-completions", DefaultID: "openai/gpt-oss-120b", BaseURL: "https://api.groq.com/openai/v1", Env: []string{"GROQ_API_KEY"}},
	{ID: "huggingface", Name: "Hugging Face token", DefaultAPI: "openai-completions", DefaultID: "moonshotai/Kimi-K2.6", BaseURL: "https://router.huggingface.co/v1", Env: []string{"HF_TOKEN"}},
	{ID: "kimi-coding", Name: "Kimi API key", DefaultAPI: "openai-completions", DefaultID: "kimi-for-coding", BaseURL: "https://api.kimi.com/coding/v1", Env: []string{"KIMI_API_KEY"}},
	{ID: "meta", Name: "Meta Model API key", DefaultAPI: "openai-responses", DefaultID: "muse-spark-1.3", BaseURL: "https://api.meta.ai/v1", Env: []string{"META_API_KEY"}},
	{ID: "minimax", Name: "MiniMax API key", DefaultAPI: "anthropic-messages", DefaultID: "MiniMax-M2.7", BaseURL: "https://api.minimax.io/anthropic", Env: []string{"MINIMAX_API_KEY"}},
	{ID: "minimax-cn", Name: "MiniMax CN API key", DefaultAPI: "anthropic-messages", DefaultID: "MiniMax-M2.7", BaseURL: "https://api.minimaxi.com/anthropic", Env: []string{"MINIMAX_CN_API_KEY"}},
	{ID: "moonshotai", Name: "Moonshot AI API key", DefaultAPI: "openai-completions", DefaultID: "kimi-k2.6", BaseURL: "https://api.moonshot.ai/v1", Env: []string{"MOONSHOT_API_KEY"}},
	{ID: "moonshotai-cn", Name: "Moonshot AI API key", DefaultAPI: "openai-completions", DefaultID: "kimi-k2.6", BaseURL: "https://api.moonshot.cn/v1", Env: []string{"MOONSHOT_API_KEY"}},
	{ID: "nvidia", Name: "NVIDIA API key", DefaultAPI: "openai-completions", DefaultID: "nvidia/nemotron-3-ultra-550b-a55b", BaseURL: "https://integrate.api.nvidia.com/v1", Env: []string{"NVIDIA_API_KEY"}, Headers: map[string]string{"NVCF-POLL-SECONDS": "3600"}},
	{ID: "openrouter", Name: "OpenRouter API key", DefaultAPI: "openai-completions", DefaultID: "moonshotai/kimi-k2.6", BaseURL: "https://openrouter.ai/api/v1", Env: []string{"OPENROUTER_API_KEY"}},
	{ID: "qwen-token-plan", Name: "Qwen Token Plan Team API key", DefaultAPI: "openai-completions", DefaultID: "qwen3.8-max", BaseURL: "https://token-plan.maas.qwencloudapi.com/compatible-mode/v1", Env: []string{"QWEN_TOKEN_PLAN_TEAM_API_KEY", "QWEN_TOKEN_PLAN_API_KEY"}},
	{ID: "qwen-token-plan-cn", Name: "Qwen Token Plan Team CN API key", DefaultAPI: "openai-completions", DefaultID: "qwen3.8-max", BaseURL: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1", Env: []string{"QWEN_TOKEN_PLAN_TEAM_CN_API_KEY", "QWEN_TOKEN_PLAN_CN_API_KEY"}},
	{ID: "qwen-token-plan-individual", Name: "Qwen Token Plan Individual API key", DefaultAPI: "openai-completions", DefaultID: "qwen3.8-max", BaseURL: "https://token-plan.maas.qwencloudapi.com/compatible-mode/v1", Env: []string{"QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY", "QWEN_TOKEN_PLAN_API_KEY"}},
	{ID: "qwen-token-plan-individual-cn", Name: "Qwen Token Plan Individual CN API key", DefaultAPI: "openai-completions", DefaultID: "qwen3.8-max", BaseURL: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1", Env: []string{"QWEN_TOKEN_PLAN_INDIVIDUAL_CN_API_KEY", "QWEN_TOKEN_PLAN_CN_API_KEY"}},
	{ID: "together", Name: "Together API key", DefaultAPI: "openai-completions", DefaultID: "moonshotai/Kimi-K3", BaseURL: "https://api.together.ai/v1", Env: []string{"TOGETHER_API_KEY"}},
	{ID: "vercel-ai-gateway", Name: "Vercel AI Gateway API key", DefaultAPI: "anthropic-messages", DefaultID: "zai/glm-5.1", BaseURL: "https://ai-gateway.vercel.sh", Env: []string{"AI_GATEWAY_API_KEY"}},
	{ID: "xiaomi", Name: "Xiaomi API key", DefaultAPI: "openai-completions", DefaultID: "mimo-v2.6-pro", BaseURL: "https://api.xiaomimimo.com/v1", Env: []string{"XIAOMI_API_KEY"}},
	{ID: "xiaomi-token-plan-cn", Name: "Xiaomi Token Plan CN API key", DefaultAPI: "openai-completions", DefaultID: "mimo-v2.6-pro", BaseURL: "https://token-plan-cn.xiaomimimo.com/v1", Env: []string{"XIAOMI_TOKEN_PLAN_CN_API_KEY"}},
	{ID: "xiaomi-token-plan-ams", Name: "Xiaomi Token Plan AMS API key", DefaultAPI: "openai-completions", DefaultID: "mimo-v2.6-pro", BaseURL: "https://token-plan-ams.xiaomimimo.com/v1", Env: []string{"XIAOMI_TOKEN_PLAN_AMS_API_KEY"}},
	{ID: "xiaomi-token-plan-sgp", Name: "Xiaomi Token Plan SGP API key", DefaultAPI: "openai-completions", DefaultID: "mimo-v2.6-pro", BaseURL: "https://token-plan-sgp.xiaomimimo.com/v1", Env: []string{"XIAOMI_TOKEN_PLAN_SGP_API_KEY"}},
	{ID: "zai", Name: "Z.AI API key", DefaultAPI: "openai-completions", DefaultID: "glm-5.3", BaseURL: "https://api.z.ai/api/coding/paas/v4", Env: []string{"ZAI_API_KEY"}},
	{ID: "zai-coding-cn", Name: "Z.AI Coding CN API key", DefaultAPI: "openai-completions", DefaultID: "glm-5.3", BaseURL: "https://open.bigmodel.cn/api/coding/paas/v4", Env: []string{"ZAI_CODING_CN_API_KEY"}},
	{ID: "xai", Name: "xAI API key", DefaultAPI: "openai-responses", DefaultID: "grok-4.7", BaseURL: "https://api.x.ai/v1", Env: []string{"XAI_API_KEY", "GROK_API_KEY"}},
	{ID: "fireworks", Name: "Fireworks API key", DefaultAPI: "anthropic-messages", DefaultID: "accounts/fireworks/models/kimi-k3", BaseURL: "https://api.fireworks.ai/inference", Env: []string{"FIREWORKS_API_KEY"}},
	{ID: "opencode-go", Name: "OpenCode API key", DefaultAPI: "openai-completions", DefaultID: "kimi-k3", BaseURL: "https://opencode.ai/inference/go", Env: []string{"OPENCODE_API_KEY"}},
	{ID: "github-copilot", Name: "GitHub Copilot token", DefaultAPI: "openai-completions", DefaultID: "gpt-6.1-sol", BaseURL: "https://api.individual.githubcopilot.com", Env: []string{"COPILOT_GITHUB_TOKEN"}, Headers: map[string]string{
		"User-Agent":             "GitHubCopilotChat/0.35.0",
		"Editor-Version":         "vscode/1.107.0",
		"Editor-Plugin-Version":  "copilot-chat/0.35.0",
		"Copilot-Integration-Id": "vscode-chat",
	}},
	{ID: "cloudflare-workers-ai", Name: "Cloudflare API key", DefaultAPI: "openai-completions", DefaultID: "@cf/zai-org/glm-5.3", BaseURL: "https://api.cloudflare.com/client/v4/accounts/{CLOUDFLARE_ACCOUNT_ID}/ai/v1"},
	{ID: "cloudflare-ai-gateway", Name: "Cloudflare API key", DefaultAPI: "anthropic-messages", DefaultID: "workers-ai/@cf/zai-org/glm-5.3", BaseURL: "https://gateway.ai.cloudflare.com/v1/{CLOUDFLARE_ACCOUNT_ID}/{CLOUDFLARE_GATEWAY_ID}/anthropic"},
	{ID: "azure", Name: "Azure OpenAI API key", DefaultAPI: "azure-openai-responses", DefaultID: "gpt-5.4"},
	{ID: "google-vertex", Name: "Google Cloud credentials", DefaultAPI: "google-vertex", DefaultID: "gemini-3.1-pro-preview", BaseURL: "https://{location}-aiplatform.googleapis.com", Env: []string{"GOOGLE_CLOUD_API_KEY", "GOOGLE_CLOUD_PROJECT", "GCLOUD_PROJECT", "GOOGLE_CLOUD_LOCATION", "GOOGLE_APPLICATION_CREDENTIALS"}},
	{ID: "mistral", Name: "Mistral API key", DefaultAPI: "mistral-conversations", DefaultID: "mistral-medium-latest", BaseURL: "https://api.mistral.ai", Env: []string{"MISTRAL_API_KEY"}},
	{ID: "openai-codex", Name: "OpenAI Codex (legacy)", DefaultAPI: "openai-codex-responses", DefaultID: "gpt-6.1-sol", BaseURL: "https://chatgpt.com/backend-api"},
}

func kimiCodingPlaceholderCompat() *Compat {
	store := false
	developer := false
	reasoning := true
	return &Compat{
		DeferredToolsMode:     "kimi",
		SupportsStore:         &store,
		SupportsDeveloperRole: &developer,
		MaxTokensField:        "max_tokens",
		RequiresReasoningContentOnAssistantMessages: &reasoning,
		SupportsReasoningEffort:                     true,
	}
}

func registerExtraProviders() {
	for _, p := range extraProviders {
		model := Model{Provider: p.ID, ID: p.DefaultID, API: p.DefaultAPI}
		// pi v1.3.0 keeps this Codex row at 500K. models.dev does not list the provider.
		if p.ID == "openai-codex" && p.DefaultID == "gpt-6.1-sol" {
			model.ContextWindow = 500000
			model.MaxTokens = 128000
		}
		spec := ProviderSpec{
			ID:         p.ID,
			Name:       p.Name,
			Env:        p.Env,
			BaseURL:    p.BaseURL,
			DefaultAPI: p.DefaultAPI,
			DefaultID:  p.DefaultID,
			Headers:    p.Headers,
			Models:     []Model{model},
		}
		if p.ID == "github-copilot" {
			spec.FilterModels = filterByAvailableIDs(p.ID)
		}
		if p.ID == "kimi-coding" {
			spec.Models[0].Compat = kimiCodingPlaceholderCompat()
		}
		RegisterProvider(spec)
	}
}
