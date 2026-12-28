package models

import "testing"

func TestAnnotateClaudeMidConvoEffortAndSystem(t *testing.T) {
	effortAndSystem := []string{
		"claude-opus-5",
		"claude-opus-5-5",
		"claude-opus-5.5",
		"claude-sonnet-5-5",
		"claude-haiku-5-5",
		"claude-fable-5-1",
		"claude-fable-5.1",
		"claude-fable-5-2",
		"claude-fable-5.2",
		"claude-mythos-5-2",
		"claude-mythos-5.2",
		"claude-fable-5-2-20261109",
	}
	for _, id := range effortAndSystem {
		got := annotateBuiltin(Model{Provider: "anthropic", ID: id})
		if got.Compat == nil || !got.Compat.SupportsMidConvoEffort || !got.Compat.SupportsMidConvoSystemMessages {
			t.Fatalf("%s flags = %+v", id, got.Compat)
		}
	}

	fable5 := annotateBuiltin(Model{Provider: "anthropic", ID: "claude-fable-5"})
	if fable5.Compat == nil || !fable5.Compat.SupportsMidConvoSystemMessages || fable5.Compat.SupportsMidConvoEffort {
		t.Fatalf("fable 5 flags = %+v", fable5.Compat)
	}

	vertex := annotateBuiltin(Model{Provider: "anthropic", ID: "claude-fable-5-2@default"})
	if vertex.Compat != nil && (vertex.Compat.SupportsMidConvoEffort || vertex.Compat.SupportsMidConvoSystemMessages) {
		t.Fatalf("vertex snapshot = %+v", vertex.Compat)
	}

	copilot := annotateBuiltin(Model{Provider: "github-copilot", ID: "claude-fable-5.2"})
	if copilot.Compat == nil || !copilot.Compat.SupportsMidConvoEffort || !copilot.Compat.SupportsMidConvoSystemMessages || copilot.Compat.SupportsMidConvoToolChanges {
		t.Fatalf("copilot = %+v", copilot.Compat)
	}

	router := annotateBuiltin(Model{Provider: "openrouter", ID: "anthropic/claude-fable-5.2"})
	if router.Compat != nil && router.Compat.SupportsMidConvoEffort {
		t.Fatalf("openrouter = %+v", router.Compat)
	}
}

func TestCatalogFable52Capabilities(t *testing.T) {
	m, ok := Lookup("anthropic", "claude-fable-5-2")
	if !ok {
		t.Fatal("missing anthropic/claude-fable-5-2")
	}
	if m.Cost == nil || m.Cost.Input != 8 || m.Cost.Output != 40 || m.Cost.CacheRead != 0.2 || m.Cost.CacheWrite != 10 {
		t.Fatalf("cost = %+v", m.Cost)
	}
	if m.ContextWindow != 1000000 || m.MaxTokens != 128000 {
		t.Fatalf("limits context=%d max=%d", m.ContextWindow, m.MaxTokens)
	}
	if m.Compat == nil || !m.Compat.SupportsMidConvoEffort || !m.Compat.SupportsMidConvoSystemMessages || !m.Compat.SupportsMidConvoToolChanges {
		t.Fatalf("flags = %+v", m.Compat)
	}
	if len(m.Compat.AllowedFallbackModels) != 1 || m.Compat.AllowedFallbackModels[0].Model != "claude-opus-5" {
		t.Fatalf("fallbacks = %+v", m.Compat.AllowedFallbackModels)
	}
	opus, ok := Lookup("anthropic", "claude-opus-5")
	if !ok || opus.Cost == nil || m.Compat.AllowedFallbackModels[0].Cost == nil {
		t.Fatal("missing opus 5 fallback cost")
	}
	gotCost, wantCost := m.Compat.AllowedFallbackModels[0].Cost, opus.Cost
	if gotCost.Input != wantCost.Input || gotCost.Output != wantCost.Output || gotCost.CacheRead != wantCost.CacheRead || gotCost.CacheWrite != wantCost.CacheWrite {
		t.Fatalf("fallback cost = %+v, want %+v", gotCost, wantCost)
	}

	for _, tc := range []struct {
		provider, id string
	}{
		{"github-copilot", "claude-fable-5.2"},
		{"openrouter", "anthropic/claude-fable-5.2"},
		{"cloudflare-ai-gateway", "anthropic/claude-fable-5-2"},
		{"vercel-ai-gateway", "anthropic/claude-fable-5.2"},
		{"opencode", "claude-fable-5-2"},
		{"amazon-bedrock", "us.anthropic.claude-fable-5-2"},
		{"google-vertex", "claude-fable-5-2@default"},
		{"azure", "claude-fable-5-2"},
	} {
		if _, ok := Lookup(tc.provider, tc.id); !ok {
			t.Fatalf("missing %s/%s", tc.provider, tc.id)
		}
	}
	if _, ok := Lookup("cloudflare-ai-gateway", "anthropic/claude-fable-5.2"); ok {
		t.Fatal("dotted cloudflare fable 5.2 still registered")
	}

	fable51, ok := Lookup("anthropic", "claude-fable-5-1")
	if !ok || fable51.Compat == nil || !fable51.Compat.SupportsMidConvoEffort {
		t.Fatalf("fable 5.1 effort = %+v ok=%v", fable51.Compat, ok)
	}
	opus55, ok := Lookup("anthropic", "claude-opus-5-5")
	if !ok || opus55.Compat == nil || !opus55.Compat.SupportsMidConvoEffort {
		t.Fatalf("opus 5.5 effort = %+v ok=%v", opus55.Compat, ok)
	}
}

func TestMergeOverlayAnnotatesFable52Effort(t *testing.T) {
	out := mergeOverlay("anthropic", nil, []Model{{ID: "claude-fable-5-2"}})
	if len(out) != 1 || out[0].Compat == nil || !out[0].Compat.SupportsMidConvoEffort {
		t.Fatalf("overlay = %+v", out)
	}
}
