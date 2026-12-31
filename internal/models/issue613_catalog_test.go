package models

import (
	"reflect"
	"testing"
)

func TestMiniMaxEffortModelsForceAdaptiveThinking(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)

	for _, provider := range []string{"minimax", "minimax-cn"} {
		for _, id := range []string{"MiniMax-M3.1-Flash", "MiniMax-M4", "MiniMax-M4-Highspeed", "DeepSeek-Flash"} {
			m, ok := Lookup(provider, id)
			if !ok {
				t.Fatalf("missing %s/%s", provider, id)
			}
			if m.Compat == nil || m.Compat.ForceAdaptiveThinking == nil || !*m.Compat.ForceAdaptiveThinking {
				t.Fatalf("%s/%s forceAdaptiveThinking = %+v", provider, id, m.Compat)
			}
			if mapped, present := m.ThinkingLevelMap["off"]; !present || mapped != nil {
				t.Fatalf("%s/%s off = %v present=%v", provider, id, mapped, present)
			}
			if got := m.ThinkingLevelsFor(); !reflect.DeepEqual(got, []string{"low", "medium", "high", "xhigh", "max"}) && id != "DeepSeek-Flash" {
				t.Fatalf("%s/%s levels = %v", provider, id, got)
			}
		}
		if _, ok := Lookup(provider, "MiniMax-M2.7"); !ok {
			t.Fatalf("%s default MiniMax-M2.7 missing", provider)
		}
		if DefaultID(provider) != "MiniMax-M2.7" {
			t.Fatalf("%s DefaultID = %q", provider, DefaultID(provider))
		}
	}

	m3, ok := Lookup("minimax", "MiniMax-M3")
	if !ok {
		t.Fatal("missing MiniMax-M3")
	}
	if m3.Compat != nil && m3.Compat.ForceAdaptiveThinking != nil && *m3.Compat.ForceAdaptiveThinking {
		t.Fatal("MiniMax-M3 should stay on budget thinking")
	}
}

func TestMiniMaxHidesLegacyBuiltinModels(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)

	hidden := []string{"MiniMax-M2", "MiniMax-M2.1", "MiniMax-M2.5", "MiniMax-M2.5-highspeed"}
	for _, provider := range []string{"minimax", "minimax-cn"} {
		for _, id := range hidden {
			if _, ok := Lookup(provider, id); ok {
				t.Fatalf("builtin %s/%s should stay hidden", provider, id)
			}
		}
		SetUserOverlay(provider, []Model{{
			Provider: provider,
			ID:       "MiniMax-M2",
			API:      "anthropic-messages",
		}})
		got, ok := Lookup(provider, "MiniMax-M2")
		if !ok || got.ID != "MiniMax-M2" {
			t.Fatalf("user overlay %s/MiniMax-M2 = %+v ok=%v", provider, got, ok)
		}
		ClearOverlays()
	}
}

func TestAntLingCatalogUsesLing3Toggle(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)

	id, ok := DevProviderID("ant-ling")
	if !ok || id != "bailing" {
		t.Fatalf("ant-ling models.dev id = %q ok=%v", id, ok)
	}

	want := []string{
		"Ling-3.0-flash",
		"Ling-3.0-flash-VL",
		"Ling-3.0-tiny",
		"Ling-3.1-flash",
		"Ling-3.2-flash",
	}
	for _, modelID := range want {
		m, ok := Lookup("ant-ling", modelID)
		if !ok {
			t.Fatalf("missing ant-ling/%s", modelID)
		}
		if m.API != "openai-completions" {
			t.Fatalf("%s api = %q", modelID, m.API)
		}
		if got := m.ThinkingLevelsFor(); !reflect.DeepEqual(got, []string{"off", "high"}) {
			t.Fatalf("%s levels = %v", modelID, got)
		}
		if m.Compat == nil || m.Compat.ThinkingFormat != "deepseek" || m.Compat.SupportsReasoningEffort {
			t.Fatalf("%s compat = %+v", modelID, m.Compat)
		}
	}

	if DefaultID("ant-ling") != "Ling-3.1-flash" {
		t.Fatalf("ant-ling DefaultID = %q", DefaultID("ant-ling"))
	}
	if _, ok := Lookup("ant-ling", DefaultID("ant-ling")); !ok {
		t.Fatal("ant-ling default id should still resolve")
	}
	if _, ok := Lookup("ant-ling", "Ring-2.6-1T"); ok {
		t.Fatal("retired builtin ant-ling/Ring-2.6-1T should stay off the catalog")
	}
	SetUserOverlay("ant-ling", []Model{{
		Provider: "ant-ling",
		ID:       "Ring-2.6-1T",
		API:      "openai-completions",
	}})
	got, ok := Lookup("ant-ling", "Ring-2.6-1T")
	if !ok || got.ID != "Ring-2.6-1T" {
		t.Fatalf("user overlay ant-ling/Ring-2.6-1T = %+v ok=%v", got, ok)
	}
}

func TestGroqRetiredModelsStayOffBuiltinCatalog(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)

	retired := []string{"llama-3.1-8b-instant", "llama-3.3-70b-versatile", "qwen/qwen3.6-27b"}
	for _, id := range retired {
		if _, ok := Lookup("groq", id); ok {
			t.Fatalf("builtin groq/%s should stay retired", id)
		}
	}
	if _, ok := Lookup("groq", DefaultID("groq")); !ok {
		t.Fatalf("groq default %q missing", DefaultID("groq"))
	}

	SetUserOverlay("groq", []Model{{
		Provider: "groq",
		ID:       "llama-3.3-70b-versatile",
		API:      "openai-completions",
	}})
	got, ok := Lookup("groq", "llama-3.3-70b-versatile")
	if !ok || got.ID != "llama-3.3-70b-versatile" {
		t.Fatalf("user groq overlay = %+v ok=%v", got, ok)
	}
}

func TestFromDevSkipsDeprecatedGroqAndAntLing(t *testing.T) {
	raw := []byte(`{
		"keep": {
			"id": "keep",
			"name": "Keep",
			"limit": {"context": 8, "output": 4},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"gone": {
			"id": "gone",
			"name": "Gone",
			"status": "deprecated",
			"limit": {"context": 8, "output": 4},
			"modalities": {"input": ["text"], "output": ["text"]}
		}
	}`)
	for _, provider := range []string{"groq", "ant-ling"} {
		got, err := FromDev(provider, "openai-completions", raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0].ID != "keep" {
			t.Fatalf("%s FromDev = %+v", provider, got)
		}
	}

	kept, err := FromDev("minimax", "anthropic-messages", raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(kept) != 2 {
		t.Fatalf("minimax should keep deprecated rows, got %+v", kept)
	}
}
