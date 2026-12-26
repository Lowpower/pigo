package models

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
)

// radiusPublicJSON is the public Radius catalog.
// Chat rows stay on the pi-ai 0.87.1 pi-messages snapshot. Classifier and
// image rows are the public /v1/config decision and images lists.
//
//go:embed radius_public.json
var radiusPublicJSON []byte

type radiusPublicFile struct {
	PiMessages map[string]radiusPublicModel           `json:"pi-messages"`
	PiDecision map[string]radiusPublicClassifierModel `json:"pi-decision"`
	PiImage    map[string]radiusPublicImageModel      `json:"pi-image"`
}

type radiusPublicModel struct {
	ID               string             `json:"id"`
	Name             string             `json:"name"`
	Reasoning        bool               `json:"reasoning"`
	ThinkingLevelMap map[string]*string `json:"thinkingLevelMap"`
	Input            []string           `json:"input"`
	Cost             *Cost              `json:"cost"`
	ContextWindow    int                `json:"contextWindow"`
	MaxTokens        int                `json:"maxTokens"`
	BaseURL          string             `json:"baseUrl"`
}

type radiusPublicClassifierModel struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Input         []string `json:"input"`
	Cost          *Cost    `json:"cost"`
	ContextWindow int      `json:"contextWindow"`
	BaseURL       string   `json:"baseUrl"`
}

type radiusPublicImageModel struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Input   []string `json:"input"`
	Output  []string `json:"output"`
	Cost    *Cost    `json:"cost"`
	BaseURL string   `json:"baseUrl"`
}

var (
	radiusPublicOnce sync.Once
	radiusPublicList []Model
	radiusPublicErr  error
)

func publicRadiusModels() []Model {
	radiusPublicOnce.Do(loadPublicRadius)
	if radiusPublicErr != nil {
		return nil
	}
	out := make([]Model, len(radiusPublicList))
	copy(out, radiusPublicList)
	return out
}

func loadPublicRadius() {
	var file radiusPublicFile
	if err := json.Unmarshal(radiusPublicJSON, &file); err != nil {
		radiusPublicErr = fmt.Errorf("parse radius public catalog: %w", err)
		return
	}
	ids := make([]string, 0, len(file.PiMessages))
	for id := range file.PiMessages {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		src := file.PiMessages[id]
		if src.ID == "" {
			src.ID = id
		}
		reasoning := src.Reasoning
		radiusPublicList = append(radiusPublicList, Model{
			Provider:         "radius",
			ID:               src.ID,
			Name:             src.Name,
			API:              "pigo-messages",
			BaseURL:          src.BaseURL,
			Cost:             src.Cost,
			MaxTokens:        src.MaxTokens,
			ContextWindow:    src.ContextWindow,
			Reasoning:        &reasoning,
			Input:            src.Input,
			ThinkingLevelMap: src.ThinkingLevelMap,
		})
	}
	if len(radiusPublicList) == 0 {
		radiusPublicErr = fmt.Errorf("radius public catalog is empty")
		return
	}
	radiusPublicList = append(radiusPublicList, publicRadiusClassifiers(file.PiDecision)...)
	radiusPublicList = append(radiusPublicList, publicRadiusImages(file.PiImage)...)
}

func publicRadiusClassifiers(src map[string]radiusPublicClassifierModel) []Model {
	ids := make([]string, 0, len(src))
	for id := range src {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Model, 0, len(ids))
	for _, id := range ids {
		m := src[id]
		if m.ID == "" {
			m.ID = id
		}
		if m.ID == "" {
			continue
		}
		out = append(out, Model{
			Provider:      "radius",
			ID:            m.ID,
			Name:          m.Name,
			Type:          "classifier",
			API:           "pigo-decision",
			BaseURL:       m.BaseURL,
			Cost:          m.Cost,
			ContextWindow: m.ContextWindow,
			Input:         sanitizeRadiusModalities(m.Input),
		})
	}
	return out
}

func publicRadiusImages(src map[string]radiusPublicImageModel) []Model {
	ids := make([]string, 0, len(src))
	for id := range src {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]Model, 0, len(ids))
	for _, id := range ids {
		m := src[id]
		if m.ID == "" {
			m.ID = id
		}
		if m.ID == "" || !radiusOutputHasImage(m.Output) {
			continue
		}
		out = append(out, Model{
			Provider: "radius",
			ID:       m.ID,
			Name:     m.Name,
			Type:     "image",
			API:      "pigo-image",
			BaseURL:  m.BaseURL,
			Cost:     m.Cost,
			Input:    sanitizeRadiusModalities(m.Input),
		})
	}
	return out
}
