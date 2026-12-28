package runtime

import (
	"context"
	"fmt"
	"strings"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/models"
)

// GenerateImages runs an image model with the session credentials and records
// its usage on the session. An empty provider and id pick the default model.
func (e *Engine) GenerateImages(ctx context.Context, provider, id, prompt string) (ai.ImagesResult, models.Model, error) {
	return e.generateImages(ctx, provider, id, ai.ImagesRequest{Prompt: prompt})
}

func (e *Engine) generateImages(ctx context.Context, provider, id string, req ai.ImagesRequest) (ai.ImagesResult, models.Model, error) {
	if provider == "" && id == "" {
		provider, id = models.DefaultImageProvider, models.DefaultImageModelID
	}
	model, ok := models.ModelOfType("image", provider, id)
	if !ok {
		return ai.ImagesResult{}, models.Model{Provider: provider, ID: id}, fmt.Errorf("no image model %s/%s", provider, id)
	}
	cfg, _, err := providerClient(e.Opts.AgentDir, provider)
	if err != nil {
		return ai.ImagesResult{}, model, err
	}
	cfg = withProviderHeaders(cfg, provider)
	cfg.SessionID = e.sessionID()
	res, err := ai.GenerateImagesRequest(ctx, model, req, cfg)
	if e.Opts.Session != nil && res.Usage != nil {
		_, _ = e.Opts.Session.AppendUsage("generateImages", model.Provider, model.ID, *res.Usage, "")
	}
	return res, model, err
}

func (e *Engine) doHostGenerateImages(ctx context.Context, args map[string]any) map[string]any {
	provider, id := classifyTarget(args)
	res, model, err := e.generateImages(ctx, provider, id, imageRequest(args))
	out := map[string]any{"provider": model.Provider, "model": model.ID}
	if res.Usage != nil {
		out["usage"] = *res.Usage
	}
	if err != nil {
		out["stopReason"] = "error"
		out["errorMessage"] = err.Error()
		out["images"] = []any{}
		return out
	}
	blocks := make([]any, 0, len(res.Images))
	for _, img := range res.Images {
		blocks = append(blocks, map[string]any{"type": "image", "data": img.Data, "mimeType": img.MimeType})
	}
	out["stopReason"] = "stop"
	out["images"] = blocks
	return out
}

// imageRequest reads the prompt, reference images, aspect ratio, and size.
// The prompt comes from args.prompt, or from args.context given as a string,
// an object with prompt, input blocks, or messages whose user text is joined.
func imageRequest(args map[string]any) ai.ImagesRequest {
	req := ai.ImagesRequest{
		Prompt:      imagePrompt(args),
		AspectRatio: imageOption(args, "aspectRatio"),
		Size:        imageOption(args, "size"),
		References:  imageReferences(args),
	}
	return req
}

func imageOption(args map[string]any, key string) string {
	if v := argString(args, key); v != "" {
		return v
	}
	if c := asStringMap(args["context"]); c != nil {
		return argString(c, key)
	}
	return ""
}

func imageReferences(args map[string]any) []ai.ImageContent {
	var out []ai.ImageContent
	out = append(out, imageBlocks(args["images"])...)
	switch c := args["context"].(type) {
	case map[string]any:
		out = append(out, imageBlocks(c["images"])...)
		out = append(out, inputImages(c["input"])...)
		out = append(out, messageImages(c["messages"])...)
	}
	return out
}

func imageBlocks(raw any) []ai.ImageContent {
	list, _ := raw.([]any)
	var out []ai.ImageContent
	for _, item := range list {
		if img, ok := imageContent(item); ok {
			out = append(out, img)
		}
	}
	return out
}

func inputImages(raw any) []ai.ImageContent {
	return imageBlocks(raw)
}

func messageImages(raw any) []ai.ImageContent {
	list, _ := raw.([]any)
	var out []ai.ImageContent
	for _, item := range list {
		msg, _ := item.(map[string]any)
		if msg == nil || (msg["role"] != nil && msg["role"] != "user") {
			continue
		}
		blocks, _ := msg["content"].([]any)
		for _, block := range blocks {
			if img, ok := imageContent(block); ok {
				out = append(out, img)
			}
		}
	}
	return out
}

func imageContent(raw any) (ai.ImageContent, bool) {
	b, _ := raw.(map[string]any)
	if b == nil {
		return ai.ImageContent{}, false
	}
	if b["type"] != nil && b["type"] != "image" {
		return ai.ImageContent{}, false
	}
	data := argString(b, "data")
	mime := argString(b, "mimeType")
	if data == "" {
		return ai.ImageContent{}, false
	}
	if mime == "" {
		mime = "image/png"
	}
	return ai.ImageContent{Type: "image", Data: data, MimeType: mime}, true
}

// imagePrompt reads the prompt from args.prompt, or from args.context given as
// a string, an object with prompt, input text, or messages whose user text is joined.
func imagePrompt(args map[string]any) string {
	if p := argString(args, "prompt"); p != "" {
		return p
	}
	switch c := args["context"].(type) {
	case string:
		return c
	case map[string]any:
		if p := argString(c, "prompt"); p != "" {
			return p
		}
		if p := inputPrompt(c["input"]); p != "" {
			return p
		}
		return messagesPrompt(c["messages"])
	}
	return ""
}

func inputPrompt(raw any) string {
	list, _ := raw.([]any)
	var parts []string
	for _, item := range list {
		b, _ := item.(map[string]any)
		if b != nil && b["type"] == "text" {
			if text := argString(b, "text"); text != "" {
				parts = append(parts, text)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func messagesPrompt(raw any) string {
	list, _ := raw.([]any)
	var parts []string
	for _, item := range list {
		msg, _ := item.(map[string]any)
		if msg == nil || (msg["role"] != nil && msg["role"] != "user") {
			continue
		}
		switch c := msg["content"].(type) {
		case string:
			parts = append(parts, c)
		case []any:
			for _, block := range c {
				b, _ := block.(map[string]any)
				if b != nil && b["type"] == "text" {
					parts = append(parts, argString(b, "text"))
				}
			}
		}
	}
	return strings.Join(parts, "\n")
}
