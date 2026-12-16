package auth

import (
	"sync"

	"github.com/Lowpower/pigo/internal/models"
)

var (
	userJSONAuthMu  sync.Mutex
	userJSONAuthIDs = map[string]bool{}
)

// RegisterUserJSON adds API-key login for unknown models.json provider ids.
// Builtin auth entries are left unchanged. A models.json apiKey is resolved
// for every provider after auth.json and before environment variables.
func RegisterUserJSON() {
	userJSONAuthMu.Lock()
	defer userJSONAuthMu.Unlock()
	for _, p := range models.UserJSONProviders() {
		if p.OAuth == "radius" {
			name := p.Name
			if name == "" {
				name = p.ID
			}
			AttachRadius(p.ID, name, p.BaseURL)
			userJSONAuthIDs[p.ID] = true
			continue
		}
		if _, found := Lookup(p.ID); found && !userJSONAuthIDs[p.ID] {
			continue
		}
		id := p.ID
		registerProvider(Provider{
			ID: id,
			APIKey: &APIKeyHandler{
				Name:  id + " API key",
				Login: promptAPIKey(id + " API key"),
			},
		})
		userJSONAuthIDs[id] = true
	}
}
