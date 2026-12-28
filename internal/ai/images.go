package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/models"
)

const (
	defaultImagesBaseURL = "https://openrouter.ai/api/v1"

	// APIOpenRouterChatImages generates images through OpenRouter chat completions.
	APIOpenRouterChatImages = "openrouter-chat-images"
	// APIOpenRouterImages generates images through OpenRouter POST /images.
	APIOpenRouterImages = "openrouter-images"
)

// ImagesResult is what an image model returned. Usage is nil when the response
// reported none.
type ImagesResult struct {
	Images []ImageContent
	Usage  *Usage
}

// ImagesRequest is one image generation call. Prompt is required. References
// are optional source images. AspectRatio and Size are sent only when set.
type ImagesRequest struct {
	Prompt      string
	References  []ImageContent
	AspectRatio string
	Size        string
}

// GenerateImages asks an image model for pictures. The caller resolves the
// credential into cfg, the same way it does for a chat request.
func GenerateImages(ctx context.Context, model models.Model, prompt string, cfg ClientConfig) (ImagesResult, error) {
	return GenerateImagesRequest(ctx, model, ImagesRequest{Prompt: prompt}, cfg)
}

// GenerateImagesRequest asks an image model for pictures, including optional
// reference images, aspect ratio, and size. The model API selects the endpoint.
// An empty API keeps the chat-completions path.
func GenerateImagesRequest(ctx context.Context, model models.Model, req ImagesRequest, cfg ClientConfig) (ImagesResult, error) {
	req.Prompt = strings.TrimSpace(req.Prompt)
	if req.Prompt == "" {
		return ImagesResult{}, fmt.Errorf("image prompt is required")
	}
	if model.API == "pigo-image" {
		return generatePigoImages(ctx, model, req.Prompt, cfg)
	}
	base := cfg.BaseURL
	if base == "" {
		base = model.BaseURL
	}
	if base == "" {
		base = defaultImagesBaseURL
	}
	url, body, err := imageRequestBody(model, req, base)
	if err != nil {
		return ImagesResult{}, err
	}
	raw, err := postImageJSON(ctx, url, body, cfg, model)
	if err != nil {
		return ImagesResult{}, err
	}
	if usesImagesEndpoint(model) {
		return parseOpenRouterImagesEndpoint(raw, model.Cost)
	}
	return parseOpenRouterImages(raw, model.Cost)
}

func usesImagesEndpoint(model models.Model) bool {
	return strings.EqualFold(strings.TrimSpace(model.API), APIOpenRouterImages)
}

func imageRequestBody(model models.Model, req ImagesRequest, base string) (string, []byte, error) {
	if usesImagesEndpoint(model) {
		payload := map[string]any{
			"model":           model.ID,
			"prompt":          req.Prompt,
			"response_format": "b64_json",
		}
		if req.AspectRatio != "" {
			payload["aspect_ratio"] = req.AspectRatio
		}
		if req.Size != "" {
			payload["resolution"] = req.Size
		}
		if refs := imageReferenceParts(req.References); len(refs) > 0 {
			payload["input_references"] = refs
		}
		body, err := json.Marshal(payload)
		return imagesURL(base), body, err
	}
	content := []map[string]any{{"type": "text", "text": req.Prompt}}
	content = append(content, imageReferenceParts(req.References)...)
	modalities := []string{"image"}
	if modelOutputsText(model) {
		modalities = []string{"image", "text"}
	}
	payload := map[string]any{
		"model":      model.ID,
		"messages":   []map[string]any{{"role": "user", "content": content}},
		"stream":     false,
		"modalities": modalities,
		"usage":      map[string]any{"include": true},
	}
	imageConfig := map[string]any{}
	if req.AspectRatio != "" {
		imageConfig["aspect_ratio"] = req.AspectRatio
	}
	if req.Size != "" {
		imageConfig["image_size"] = req.Size
	}
	if len(imageConfig) > 0 {
		payload["image_config"] = imageConfig
	}
	body, err := json.Marshal(payload)
	return chatCompletionsURL(base), body, err
}

func modelOutputsText(model models.Model) bool {
	for _, out := range model.Output {
		if strings.EqualFold(strings.TrimSpace(out), "text") {
			return true
		}
	}
	return false
}

func imageReferenceParts(refs []ImageContent) []map[string]any {
	var out []map[string]any
	for _, ref := range refs {
		data := strings.TrimSpace(ref.Data)
		if data == "" {
			continue
		}
		mime := strings.TrimSpace(ref.MimeType)
		if mime == "" {
			mime = "image/png"
		}
		out = append(out, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:" + mime + ";base64," + data},
		})
	}
	return out
}

// imagesURL joins a provider base URL with /images.
func imagesURL(base string) string {
	base = strings.TrimRight(base, "/")
	if strings.HasSuffix(base, "/v1") || strings.HasSuffix(base, "/v4") ||
		strings.HasSuffix(base, "/compat") || strings.HasSuffix(base, "/openai") {
		return base + "/images"
	}
	return base + "/v1/images"
}

func postImageJSON(ctx context.Context, url string, body []byte, cfg ClientConfig, model models.Model) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	headers, err := imageHeaders(cfg, model)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if cfg.APIKey != "" && !hasAuthHeader(headers) {
		req.Header.Set("authorization", "Bearer "+cfg.APIKey)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("openrouter images: %s: %s", resp.Status, bytes.TrimSpace(raw))
	}
	return raw, nil
}

// imageHeaders layers credential headers, models.json provider headers, and the
// model's own headers. Header values are resolved for this request.
func imageHeaders(cfg ClientConfig, model models.Model) (map[string]string, error) {
	return composeRequestHeaders(model.Provider, model.ID, model.ModelType(), cfg.Headers, model.Headers)
}

func parseOpenRouterImages(raw []byte, cost *models.Cost) (ImagesResult, error) {
	var payload struct {
		Error   any            `json:"error"`
		Usage   map[string]any `json:"usage"`
		Choices []struct {
			FinishReason       string `json:"finish_reason"`
			NativeFinishReason string `json:"native_finish_reason"`
			Error              any    `json:"error"`
			Message            struct {
				Images []struct {
					ImageURL any `json:"image_url"`
				} `json:"images"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ImagesResult{}, err
	}
	usage := parseImageUsage(payload.Usage, cost)
	if len(payload.Choices) == 0 {
		if msg := openRouterErrorMessage(payload.Error); msg != "" {
			return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: %s", msg)
		}
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: no choices")
	}
	choice := payload.Choices[0]
	if msg := openRouterErrorMessage(choice.Error); msg != "" {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: %s", msg)
	}
	if msg := openRouterErrorMessage(payload.Error); msg != "" {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: %s", msg)
	}
	if choice.FinishReason != "" && choice.FinishReason != "stop" && choice.FinishReason != "end" {
		msg := "finish_reason: " + choice.FinishReason
		if choice.NativeFinishReason != "" && choice.NativeFinishReason != choice.FinishReason {
			msg += " (native_finish_reason: " + choice.NativeFinishReason + ")"
		}
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: %s", msg)
	}
	var out []ImageContent
	for _, ch := range payload.Choices {
		for _, img := range ch.Message.Images {
			url := imageURLString(img.ImageURL)
			mime, data, ok := splitDataURL(url)
			if !ok {
				continue
			}
			out = append(out, ImageContent{Type: "image", MimeType: mime, Data: data})
		}
	}
	if len(out) == 0 {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: no image in response")
	}
	return ImagesResult{Images: out, Usage: usage}, nil
}

func parseOpenRouterImagesEndpoint(raw []byte, cost *models.Cost) (ImagesResult, error) {
	var payload struct {
		Error any            `json:"error"`
		Usage map[string]any `json:"usage"`
		Data  []struct {
			B64JSON   string `json:"b64_json"`
			MediaType string `json:"media_type"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ImagesResult{}, err
	}
	usage := parseImageUsage(payload.Usage, cost)
	if msg := openRouterErrorMessage(payload.Error); msg != "" {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: %s", msg)
	}
	if len(payload.Data) == 0 {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: no image in response")
	}
	var out []ImageContent
	for _, item := range payload.Data {
		b64 := strings.TrimSpace(item.B64JSON)
		if b64 == "" {
			continue
		}
		if mime, data, ok := splitDataURL(b64); ok {
			out = append(out, ImageContent{Type: "image", MimeType: mime, Data: data})
			continue
		}
		mime := strings.TrimSpace(item.MediaType)
		if mime == "" {
			return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: image missing media type")
		}
		out = append(out, ImageContent{Type: "image", MimeType: mime, Data: b64})
	}
	if len(out) == 0 {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: no image in response")
	}
	return ImagesResult{Images: out, Usage: usage}, nil
}

func openRouterErrorMessage(v any) string {
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t)
	case map[string]any:
		if msg, _ := t["message"].(string); strings.TrimSpace(msg) != "" {
			return strings.TrimSpace(msg)
		}
		switch code := t["code"].(type) {
		case string:
			if strings.TrimSpace(code) != "" {
				return "Provider error (" + strings.TrimSpace(code) + ")"
			}
		case float64:
			return fmt.Sprintf("Provider error (%v)", code)
		}
	}
	return ""
}

// parseImageUsage reads OpenRouter usage. A cost the response reports replaces
// the catalog price, since image output is billed per image.
func parseImageUsage(raw map[string]any, cost *models.Cost) *Usage {
	if raw == nil {
		return nil
	}
	_, inOK := raw["prompt_tokens"]
	_, outOK := raw["completion_tokens"]
	billed, hasCost := raw["cost"].(float64)
	if !inOK && !outOK && !hasCost {
		return nil
	}
	usage := &Usage{
		Input:  tokenCount(raw["prompt_tokens"]),
		Output: tokenCount(raw["completion_tokens"]),
	}
	usage.TotalTokens = usage.Input + usage.Output
	if hasCost && billed >= 0 {
		usage.Cost = UsageCost{Total: billed}
		return usage
	}
	calculateCost(cost, usage)
	return usage
}

func imageURLString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case map[string]any:
		s, _ := t["url"].(string)
		return s
	default:
		return ""
	}
}

func generatePigoImages(ctx context.Context, model models.Model, prompt string, cfg ClientConfig) (ImagesResult, error) {
	if cfg.APIKey == "" && !hasAuthHeader(cfg.Headers) {
		return ImagesResult{}, fmt.Errorf("no API key for %s", model.Provider)
	}
	base := cfg.BaseURL
	if base == "" {
		base = model.BaseURL
	}
	if base == "" {
		return ImagesResult{}, fmt.Errorf("pigo-image requires a base URL")
	}
	endpoint, err := classifierEndpoint(base, "image")
	if err != nil {
		return ImagesResult{}, err
	}
	payload := map[string]any{
		"model": model.ID,
		"context": map[string]any{
			"input": []map[string]any{{"type": "text", "text": prompt}},
		},
	}
	if cfg.SessionID != "" {
		payload["options"] = map[string]any{"sessionId": cfg.SessionID}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return ImagesResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return ImagesResult{}, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "application/json")
	headers, err := imageHeaders(cfg, model)
	if err != nil {
		return ImagesResult{}, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if cfg.APIKey != "" && !hasAuthHeader(headers) {
		req.Header.Set("authorization", "Bearer "+cfg.APIKey)
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	resp, err := client.Do(req)
	if err != nil {
		return ImagesResult{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return ImagesResult{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return ImagesResult{}, fmt.Errorf("pigo images: %d: %s", resp.StatusCode, providerErrorMessage(raw, resp.Status))
	}
	return parsePigoImages(raw, model.Cost)
}

func parsePigoImages(raw []byte, cost *models.Cost) (ImagesResult, error) {
	var payload struct {
		Output []map[string]any `json:"output"`
		Usage  any              `json:"usage"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ImagesResult{}, err
	}
	usage := parsePiUsage(payload.Usage, cost)
	var out []ImageContent
	for _, item := range payload.Output {
		kind, _ := item["type"].(string)
		if kind != "image" {
			continue
		}
		data, _ := item["data"].(string)
		mime, _ := item["mimeType"].(string)
		if data == "" || mime == "" {
			return ImagesResult{Usage: usage}, fmt.Errorf("pigo images: invalid image block")
		}
		out = append(out, ImageContent{Type: "image", Data: data, MimeType: mime})
	}
	if len(out) == 0 {
		return ImagesResult{Usage: usage}, fmt.Errorf("pigo images: no image in response")
	}
	return ImagesResult{Images: out, Usage: usage}, nil
}

func splitDataURL(url string) (mime, data string, ok bool) {
	if !strings.HasPrefix(url, "data:") {
		return "", "", false
	}
	rest := strings.TrimPrefix(url, "data:")
	mime, b64, found := strings.Cut(rest, ";base64,")
	if !found || mime == "" || b64 == "" {
		return "", "", false
	}
	return mime, b64, true
}
