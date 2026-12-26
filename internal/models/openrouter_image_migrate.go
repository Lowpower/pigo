package models

// migrateOpenRouterChatImageAPI rewrites a saved OpenRouter list from before
// the API rename, when openrouter-images meant chat completions. A list saved
// after the rename already contains openrouter-chat-images, so it is left alone.
func migrateOpenRouterChatImageAPI(list []Model) ([]Model, bool) {
	hasOld, hasNew := false, false
	for _, m := range list {
		switch m.API {
		case APIOpenRouterImages:
			hasOld = true
		case APIOpenRouterChatImages:
			hasNew = true
		}
	}
	if !hasOld || hasNew {
		return list, false
	}
	out := append([]Model(nil), list...)
	for i, m := range out {
		if m.API == APIOpenRouterImages {
			out[i].API = APIOpenRouterChatImages
		}
	}
	return out, true
}
