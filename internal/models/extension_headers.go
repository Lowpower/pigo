package models

// Extension headers are registered by an extension and applied on the request
// above the models.json layer. Provider headers sit under model headers.
// Model headers are keyed by type and id so chat and image rows can share an id.

func extensionModelKey(modelType, id string) string {
	if modelType == "" {
		modelType = "chat"
	}
	return modelType + "\x00" + id
}

type extensionHeaderLayer struct {
	provider map[string]string
	models   map[string]map[string]string
}

var extHeaders = map[string]extensionHeaderLayer{}

// SetExtensionHeaders replaces the extension header layer for one provider.
// An empty layer removes it. modelHeaders keys are ExtensionHeaderKey values.
func SetExtensionHeaders(providerID string, providerHeaders map[string]string, modelHeaders map[string]map[string]string) {
	if providerID == "" {
		return
	}
	overlayMu.Lock()
	defer overlayMu.Unlock()
	if len(providerHeaders) == 0 && len(modelHeaders) == 0 {
		delete(extHeaders, providerID)
		return
	}
	extHeaders[providerID] = extensionHeaderLayer{
		provider: cloneHeaders(providerHeaders),
		models:   cloneExtensionModelHeaders(modelHeaders),
	}
}

// ClearExtensionHeaders removes one provider's extension header layer.
func ClearExtensionHeaders(providerID string) {
	overlayMu.Lock()
	defer overlayMu.Unlock()
	delete(extHeaders, providerID)
}

// ExtensionHeaderKey is the map key for one extension model's headers.
func ExtensionHeaderKey(modelType, id string) string {
	return extensionModelKey(modelType, id)
}

// ExtensionProviderHeaders returns the extension's provider header layer.
func ExtensionProviderHeaders(providerID string) map[string]string {
	overlayMu.Lock()
	defer overlayMu.Unlock()
	return cloneHeaders(extHeaders[providerID].provider)
}

// ExtensionModelHeaders returns one extension model's header layer.
func ExtensionModelHeaders(providerID, modelType, modelID string) map[string]string {
	overlayMu.Lock()
	defer overlayMu.Unlock()
	layer := extHeaders[providerID]
	if layer.models == nil {
		return nil
	}
	return cloneHeaders(layer.models[extensionModelKey(modelType, modelID)])
}

func cloneExtensionModelHeaders(in map[string]map[string]string) map[string]map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]map[string]string, len(in))
	for key, headers := range in {
		if cloned := cloneHeaders(headers); len(cloned) > 0 {
			out[key] = cloned
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
