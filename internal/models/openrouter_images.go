package models

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

const (
	// APIOpenRouterChatImages is OpenRouter image generation over chat completions.
	APIOpenRouterChatImages = "openrouter-chat-images"
	// APIOpenRouterImages is OpenRouter image generation over POST /images.
	APIOpenRouterImages = "openrouter-images"

	openRouterImagesURL = OpenRouterModelsURL + "?output_modalities=image"
)

// OpenRouterImagesURL is the public OpenRouter listing of image-output models.
const OpenRouterImagesURL = openRouterImagesURL

type openRouterImageListItem struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Endpoints    []string `json:"endpoints"`
	Architecture *struct {
		InputModalities  []string `json:"input_modalities"`
		OutputModalities []string `json:"output_modalities"`
	} `json:"architecture"`
	Pricing *struct {
		Prompt      string `json:"prompt"`
		Completion  string `json:"completion"`
		ImageOutput string `json:"image_output"`
	} `json:"pricing"`
}

// BuildOpenRouterImageModels converts an OpenRouter image-output listing into
// catalog rows. Batch-only ids are skipped. A model that lists /api/v1/images
// and not /api/v1/chat/completions uses openrouter-images; every other image
// model uses openrouter-chat-images.
func BuildOpenRouterImageModels(apiBody []byte) ([]Model, error) {
	var api struct {
		Data []openRouterImageListItem `json:"data"`
	}
	if err := json.Unmarshal(apiBody, &api); err != nil {
		return nil, fmt.Errorf("parse openrouter image models: %w", err)
	}
	seen := map[string]bool{}
	var out []Model
	for _, item := range api.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" || seen[id] || strings.HasSuffix(id, ":batch") {
			continue
		}
		output := imageModalities(nil)
		input := []string{"text"}
		if item.Architecture != nil {
			output = imageModalities(item.Architecture.OutputModalities)
			if got := imageModalities(item.Architecture.InputModalities); len(got) > 0 {
				input = got
			}
		}
		if !containsFold(output, "image") {
			continue
		}
		seen[id] = true
		apiName := APIOpenRouterChatImages
		if usesOpenRouterImagesEndpoint(item.Endpoints) {
			apiName = APIOpenRouterImages
		}
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = id
		}
		out = append(out, Model{
			Provider: "openrouter",
			ID:       id,
			Name:     name,
			Type:     "image",
			API:      apiName,
			BaseURL:  defaultOpenRouterBase,
			Input:    input,
			Output:   output,
			Cost:     openRouterImageCost(item.Pricing),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func usesOpenRouterImagesEndpoint(endpoints []string) bool {
	hasImages, hasChat := false, false
	for _, ep := range endpoints {
		switch strings.TrimSpace(ep) {
		case "/api/v1/images":
			hasImages = true
		case "/api/v1/chat/completions":
			hasChat = true
		}
	}
	return hasImages && !hasChat
}

func imageModalities(values []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if (value != "text" && value != "image") || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func containsFold(list []string, want string) bool {
	for _, item := range list {
		if strings.EqualFold(item, want) {
			return true
		}
	}
	return false
}

func openRouterImageCost(pricing *struct {
	Prompt      string `json:"prompt"`
	Completion  string `json:"completion"`
	ImageOutput string `json:"image_output"`
}) *Cost {
	if pricing == nil {
		return nil
	}
	cost := &Cost{
		Input:  openRouterPerMillion(pricing.Prompt),
		Output: openRouterPerMillion(pricing.Completion),
	}
	if strings.TrimSpace(pricing.ImageOutput) != "" {
		cost.Output = openRouterPerMillion(pricing.ImageOutput)
	}
	return cost
}

type openRouterImageFile struct {
	Source string  `json:"source"`
	Models []Model `json:"models"`
}

// EncodeOpenRouterImageSnapshot writes the embedded image-model snapshot.
func EncodeOpenRouterImageSnapshot(apiBody []byte) ([]byte, error) {
	models, err := BuildOpenRouterImageModels(apiBody)
	if err != nil {
		return nil, err
	}
	if len(models) == 0 {
		return nil, fmt.Errorf("openrouter image listing produced no models")
	}
	raw, err := json.MarshalIndent(openRouterImageFile{
		Source: OpenRouterImagesURL,
		Models: models,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(raw, '\n'), nil
}
