package models

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// openRouterImagesJSON is the OpenRouter image-model snapshot. Regenerate with:
//
//	go run ./internal/models/cataloggen -openrouter-images
//
//go:embed openrouter_images.json
var openRouterImagesJSON []byte

func loadOpenRouterImageModels() ([]Model, error) {
	var file openRouterImageFile
	if err := json.Unmarshal(openRouterImagesJSON, &file); err != nil {
		return nil, fmt.Errorf("parse openrouter image snapshot: %w", err)
	}
	if len(file.Models) == 0 {
		return nil, fmt.Errorf("openrouter image snapshot is empty")
	}
	return file.Models, nil
}
