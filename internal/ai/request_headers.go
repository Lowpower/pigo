package ai

import (
	"fmt"

	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/models"
)

// composeRequestHeaders layers builtin provider headers, caller auth headers,
// models.json provider headers, extension provider headers, model headers,
// then extension model headers. A non-empty value replaces the same name,
// ignoring letter case. An empty value does not remove a header. models.json
// and extension values are resolved on this call. modelHeaders nil loads the
// catalog entry for modelID; a non-nil map is that model's header layer.
// modelType selects the extension model row. Empty means chat.
func composeRequestHeaders(provider, modelID, modelType string, authHeaders, modelHeaders map[string]string) (map[string]string, error) {
	headers := map[string]string{}
	if spec, ok := models.LookupProvider(provider); ok {
		overlayHeaders(headers, spec.Headers)
	}
	overlayHeaders(headers, authHeaders)
	if p, ok := models.UserJSONProviderByID(provider); ok {
		resolved, err := resolveHeaderValues(p.Headers)
		if err != nil {
			return nil, err
		}
		overlayHeaders(headers, resolved)
	}
	resolved, err := resolveHeaderValues(models.ExtensionProviderHeaders(provider))
	if err != nil {
		return nil, err
	}
	overlayHeaders(headers, resolved)
	layer := modelHeaders
	if layer == nil {
		if m, ok := models.Lookup(provider, modelID); ok {
			layer = m.Headers
			if modelType == "" {
				modelType = m.ModelType()
			}
		}
	}
	resolved, err = resolveHeaderValues(layer)
	if err != nil {
		return nil, err
	}
	overlayHeaders(headers, resolved)
	resolved, err = resolveHeaderValues(models.ExtensionModelHeaders(provider, modelType, modelID))
	if err != nil {
		return nil, err
	}
	overlayHeaders(headers, resolved)
	if len(headers) == 0 {
		return nil, nil
	}
	return headers, nil
}

func resolveHeaderValues(in map[string]string) (map[string]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(in))
	for name, value := range in {
		if value == "" {
			out[name] = ""
			continue
		}
		resolved, err := auth.ResolveConfigValueUncached(value, nil)
		if err != nil {
			return nil, fmt.Errorf("header %q: %s", name, err.Error())
		}
		out[name] = resolved
	}
	return out, nil
}
