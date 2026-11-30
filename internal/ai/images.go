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

const defaultImagesBaseURL = "https://openrouter.ai/api/v1"

// ImagesResult is what an image model returned. Usage is nil when the response
// reported none.
type ImagesResult struct {
	Images []ImageContent
	Usage  *Usage
}

// GenerateImages asks an image model for pictures. The caller resolves the
// credential into cfg, the same way it does for a chat request.
func GenerateImages(ctx context.Context, model models.Model, prompt string, cfg ClientConfig) (ImagesResult, error) {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return ImagesResult{}, fmt.Errorf("image prompt is required")
	}
	base := cfg.BaseURL
	if base == "" {
		base = model.BaseURL
	}
	if base == "" {
		base = defaultImagesBaseURL
	}
	body, err := json.Marshal(map[string]any{
		"model": model.ID,
		"messages": []map[string]any{
			{"role": "user", "content": []map[string]any{{"type": "text", "text": prompt}}},
		},
		"stream":     false,
		"modalities": []string{"image"},
		"usage":      map[string]any{"include": true},
	})
	if err != nil {
		return ImagesResult{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatCompletionsURL(base), bytes.NewReader(body))
	if err != nil {
		return ImagesResult{}, err
	}
	req.Header.Set("content-type", "application/json")
	headers := imageHeaders(cfg, model)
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
		return ImagesResult{}, fmt.Errorf("openrouter images: %s: %s", resp.Status, bytes.TrimSpace(raw))
	}
	return parseOpenRouterImages(raw, model.Cost)
}

// imageHeaders layers credential headers, then models.json provider headers,
// then the model's own headers. A non-empty value replaces the same name.
func imageHeaders(cfg ClientConfig, model models.Model) map[string]string {
	headers := make(map[string]string, len(cfg.Headers))
	for k, v := range cfg.Headers {
		headers[k] = v
	}
	if p, ok := models.UserJSONProviderByID(model.Provider); ok {
		overlayHeaders(headers, p.Headers)
	}
	overlayHeaders(headers, model.Headers)
	return headers
}

func parseOpenRouterImages(raw []byte, cost *models.Cost) (ImagesResult, error) {
	var payload struct {
		Usage   map[string]any `json:"usage"`
		Choices []struct {
			Message struct {
				Images []struct {
					ImageURL any `json:"image_url"`
				} `json:"images"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ImagesResult{}, err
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
	usage := parseImageUsage(payload.Usage, cost)
	if len(out) == 0 {
		return ImagesResult{Usage: usage}, fmt.Errorf("openrouter images: no image in response")
	}
	return ImagesResult{Images: out, Usage: usage}, nil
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
