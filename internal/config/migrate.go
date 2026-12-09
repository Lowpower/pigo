package config

import (
	"bytes"
	"encoding/json"

	"github.com/Lowpower/pigo/internal/bom"
)

// migrateSettings rewrites legacy settings keys in doc.
// queueMode becomes steeringMode when steeringMode is absent.
// A boolean websockets becomes transport when transport is absent.
// An object skills moves enableSkillCommands up and customDirectories
// into a skills array. retry.maxDelayMs becomes retry.provider.maxRetryDelayMs
// when that field is absent or null.
// The caller decides whether to persist the result.
func migrateSettings(doc map[string]any) {
	if _, has := doc["steeringMode"]; !has {
		if q, ok := doc["queueMode"]; ok {
			doc["steeringMode"] = q
			delete(doc, "queueMode")
		}
	}
	if _, has := doc["transport"]; !has {
		if on, ok := doc["websockets"].(bool); ok {
			if on {
				doc["transport"] = "websocket"
			} else {
				doc["transport"] = "sse"
			}
			delete(doc, "websockets")
		}
	}
	if skills, ok := doc["skills"].(map[string]any); ok {
		if _, exists := doc["enableSkillCommands"]; !exists {
			if v, ok := skills["enableSkillCommands"]; ok {
				doc["enableSkillCommands"] = v
			}
		}
		if dirs, ok := skillDirectories(skills["customDirectories"]); ok {
			doc["skills"] = dirs
		} else {
			delete(doc, "skills")
		}
	}
	if retry, ok := doc["retry"].(map[string]any); ok {
		if n, ok := jsonNumber(retry["maxDelayMs"]); ok {
			provider, isObj := retry["provider"].(map[string]any)
			var cur any
			var has bool
			if isObj {
				cur, has = provider["maxRetryDelayMs"]
			}
			if !isObj || !has || cur == nil {
				if !isObj {
					provider = map[string]any{}
				}
				provider["maxRetryDelayMs"] = n
				retry["provider"] = provider
			}
		}
		delete(retry, "maxDelayMs")
	}
}

// skillDirectories returns customDirectories when it is a non-empty array of strings.
func skillDirectories(v any) ([]string, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil, false
	}
	out := make([]string, len(arr))
	for i, el := range arr {
		s, ok := el.(string)
		if !ok {
			return nil, false
		}
		out[i] = s
	}
	return out, true
}

func jsonNumber(v any) (float64, bool) {
	n, ok := v.(float64)
	return n, ok
}

// migrateSettingsBytes returns b with legacy keys rewritten.
// Invalid JSON and non-objects return an error. Empty input is unchanged.
func migrateSettingsBytes(b []byte) ([]byte, error) {
	raw := bom.Strip(b)
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		return raw, nil
	}
	migrateSettings(doc)
	return json.Marshal(doc)
}
