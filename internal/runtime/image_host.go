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
	res, err := ai.GenerateImages(ctx, model, prompt, cfg)
	if e.Opts.Session != nil && res.Usage != nil {
		_, _ = e.Opts.Session.AppendUsage("generateImages", model.Provider, model.ID, *res.Usage, "")
	}
	return res, model, err
}

func (e *Engine) doHostGenerateImages(ctx context.Context, args map[string]any) map[string]any {
	provider, id := classifyTarget(args)
	res, model, err := e.GenerateImages(ctx, provider, id, imagePrompt(args))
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

// imagePrompt reads the prompt from args.prompt, or from args.context given as
// a string, an object with prompt, or messages whose user text is joined.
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
		return messagesPrompt(c["messages"])
	}
	return ""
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
