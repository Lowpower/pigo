package models

import (
	"reflect"
	"sort"
	"testing"
)

func TestQwenTokenPlanProvidersUseRegionalEndpoints(t *testing.T) {
	want := map[string]struct {
		base, def string
		env       []string
	}{
		"qwen-token-plan": {
			base: "https://token-plan.maas.qwencloudapi.com/compatible-mode/v1",
			def:  "qwen3.8-max",
			env:  []string{"QWEN_TOKEN_PLAN_TEAM_API_KEY", "QWEN_TOKEN_PLAN_API_KEY"},
		},
		"qwen-token-plan-cn": {
			base: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1",
			def:  "qwen3.8-max",
			env:  []string{"QWEN_TOKEN_PLAN_TEAM_CN_API_KEY", "QWEN_TOKEN_PLAN_CN_API_KEY"},
		},
		"qwen-token-plan-individual": {
			base: "https://token-plan.maas.qwencloudapi.com/compatible-mode/v1",
			def:  "qwen3.8-max",
			env:  []string{"QWEN_TOKEN_PLAN_INDIVIDUAL_API_KEY", "QWEN_TOKEN_PLAN_API_KEY"},
		},
		"qwen-token-plan-individual-cn": {
			base: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1",
			def:  "qwen3.8-max",
			env:  []string{"QWEN_TOKEN_PLAN_INDIVIDUAL_CN_API_KEY", "QWEN_TOKEN_PLAN_CN_API_KEY"},
		},
	}
	for id, tc := range want {
		spec, ok := LookupProvider(id)
		if !ok {
			t.Errorf("missing provider %s", id)
			continue
		}
		if spec.BaseURL != tc.base {
			t.Errorf("%s BaseURL = %q, want %q", id, spec.BaseURL, tc.base)
		}
		if spec.DefaultID != tc.def {
			t.Errorf("%s DefaultID = %q, want %q", id, spec.DefaultID, tc.def)
		}
		if !reflect.DeepEqual(spec.Env, tc.env) {
			t.Errorf("%s Env = %v, want %v", id, spec.Env, tc.env)
		}
	}
}

func TestQwenTokenPlanCatalogsMatchOnSaleLists(t *testing.T) {
	ClearOverlays()
	t.Cleanup(ClearOverlays)

	teamWant := []string{
		"deepseek-v4-flash-0731",
		"deepseek-v4-pro",
		"deepseek-v4-pro-0813",
		"deepseek-v4.1-flash",
		"deepseek-v4.1-flash-1017",
		"deepseek-v4.1-flash-1214",
		"glm-5.1",
		"glm-5.2",
		"glm-5.3",
		"glm-5.4",
		"kimi-k2.6",
		"kimi-k2.7-code",
		"kimi-k3.1-pro",
		"qwen3.6-flash",
		"qwen3.6-plus",
		"qwen3.7-max",
		"qwen3.7-plus",
		"qwen3.8-flash",
		"qwen3.8-max",
		"qwen4-35b-a3b",
		"qwen4-max",
	}
	individualWant := []string{
		"deepseek-v4-flash-0731",
		"deepseek-v4-pro",
		"deepseek-v4-pro-0813",
		"deepseek-v4.1-flash",
		"deepseek-v4.1-flash-1017",
		"glm-5.2",
		"glm-5.3",
		"qwen3.6-flash",
		"qwen3.7-max",
		"qwen3.7-plus",
		"qwen3.8-flash",
		"qwen3.8-max",
		"qwen4-max",
	}
	retired := []string{"MiniMax-M2.5", "deepseek-v3.2", "deepseek-v4-flash", "glm-5", "kimi-k2.5", "qwen3.8-max-preview", "qwen-image-2.0", "wan2.7-image"}

	for _, provider := range []string{"qwen-token-plan", "qwen-token-plan-cn"} {
		got := catalogIDs(provider)
		if !reflect.DeepEqual(got, teamWant) {
			t.Errorf("%s ids = %v, want %v", provider, got, teamWant)
		}
		for _, id := range retired {
			if _, ok := Lookup(provider, id); ok {
				t.Errorf("%s still lists %s", provider, id)
			}
		}
	}
	for _, provider := range []string{"qwen-token-plan-individual", "qwen-token-plan-individual-cn"} {
		got := catalogIDs(provider)
		if !reflect.DeepEqual(got, individualWant) {
			t.Errorf("%s ids = %v, want %v", provider, got, individualWant)
		}
	}
}

func TestQwenTokenPlanThinkingMetadata(t *testing.T) {
	qwen38, ok := Lookup("qwen-token-plan", "qwen3.8-max")
	if !ok {
		t.Fatal("missing qwen-token-plan/qwen3.8-max")
	}
	if !containsLevel(qwen38.ThinkingLevelsFor(), "off") {
		t.Fatalf("qwen3.8-max levels = %v", qwen38.ThinkingLevelsFor())
	}
	if qwen38.Compat == nil || qwen38.Compat.ThinkingFormat != "qwen" || !qwen38.Compat.SupportsReasoningEffort {
		t.Fatalf("qwen3.8-max compat = %+v", qwen38.Compat)
	}
	if qwen38.Compat.ThinkingTokenBudgetField != "" {
		t.Fatalf("qwen3.8-max should not send thinking_budget: %+v", qwen38.Compat)
	}

	glm, ok := Lookup("qwen-token-plan-individual", "glm-5.2")
	if !ok {
		t.Fatal("missing individual glm-5.2")
	}
	if containsLevel(glm.ThinkingLevelsFor(), "off") {
		t.Fatalf("glm-5.2 should keep thinking on: %v", glm.ThinkingLevelsFor())
	}

	toggle, ok := Lookup("qwen-token-plan", "qwen3.7-max")
	if !ok {
		t.Fatal("missing qwen3.7-max")
	}
	if toggle.Compat == nil || toggle.Compat.ThinkingFormat != "qwen" || toggle.Compat.SupportsReasoningEffort {
		t.Fatalf("qwen3.7-max compat = %+v", toggle.Compat)
	}
	if toggle.Compat.ThinkingTokenBudgetField != "thinking_budget" {
		t.Fatalf("qwen3.7-max budget field = %q", toggle.Compat.ThinkingTokenBudgetField)
	}

	kimi, ok := Lookup("qwen-token-plan", "kimi-k2.6")
	if !ok {
		t.Fatal("missing kimi-k2.6")
	}
	if kimi.Compat == nil || kimi.Compat.ThinkingTokenBudgetField != "" {
		t.Fatalf("kimi-k2.6 should stay uncapped: %+v", kimi.Compat)
	}

	glm51, ok := Lookup("qwen-token-plan", "glm-5.1")
	if !ok {
		t.Fatal("missing glm-5.1")
	}
	if v, send := glm51.ProviderThinkingValue("high"); !send || v != "high" {
		t.Fatalf("glm-5.1 high = %q send=%v", v, send)
	}
	if v, send := glm51.ProviderThinkingValue("max"); !send || v != "max" {
		t.Fatalf("glm-5.1 max = %q send=%v", v, send)
	}
}

func TestFromDevQwenTokenPlanMapsToggleAndBudget(t *testing.T) {
	raw := []byte(`{
		"qwen3.8-max": {
			"id": "qwen3.8-max",
			"name": "Qwen3.8 Max",
			"reasoning": true,
			"reasoning_options": [
				{"type": "toggle"},
				{"type": "effort", "values": ["low", "medium", "xhigh"]},
				{"type": "budget_tokens", "max": 262144}
			],
			"limit": {"context": 1000000, "output": 131072},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"qwen3.7-max": {
			"id": "qwen3.7-max",
			"name": "Qwen3.7 Max",
			"reasoning": true,
			"reasoning_options": [
				{"type": "toggle"},
				{"type": "budget_tokens", "max": 262144}
			],
			"limit": {"context": 1000000, "output": 131072},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"glm-5.2": {
			"id": "glm-5.2",
			"name": "GLM-5.2",
			"reasoning": true,
			"reasoning_options": [{"type": "effort", "values": ["high", "max"]}],
			"limit": {"context": 1000000, "output": 131072},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"glm-5.1": {
			"id": "glm-5.1",
			"name": "GLM-5.1",
			"reasoning": true,
			"reasoning_options": [{"type": "toggle"}],
			"limit": {"context": 202752, "output": 128000},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"kimi-k2.6": {
			"id": "kimi-k2.6",
			"name": "Kimi K2.6",
			"reasoning": true,
			"reasoning_options": [{"type": "toggle"}, {"type": "budget_tokens"}],
			"limit": {"context": 262144, "output": 262144},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"MiniMax-M2.5": {
			"id": "MiniMax-M2.5",
			"name": "MiniMax-M2.5",
			"status": "deprecated",
			"reasoning": true,
			"limit": {"context": 196608, "output": 32768},
			"modalities": {"input": ["text"], "output": ["text"]}
		},
		"qwen-image-2.0": {
			"id": "qwen-image-2.0",
			"name": "Qwen Image",
			"modalities": {"input": ["text"], "output": ["image"]}
		}
	}`)
	got, err := FromDevQwenTokenPlan("qwen-token-plan", "openai-completions", raw)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]Model{}
	for _, m := range got {
		byID[m.ID] = m
	}
	if _, ok := byID["MiniMax-M2.5"]; ok {
		t.Fatal("deprecated model kept")
	}
	if _, ok := byID["qwen-image-2.0"]; ok {
		t.Fatal("image model kept")
	}
	qwen38 := byID["qwen3.8-max"]
	if _, present := qwen38.ThinkingLevelMap["off"]; present {
		t.Fatalf("toggle+effort should leave off available, map=%v", qwen38.ThinkingLevelMap)
	}
	if qwen38.Compat == nil || qwen38.Compat.ThinkingTokenBudgetField != "" || !qwen38.Compat.SupportsReasoningEffort {
		t.Fatalf("qwen3.8-max compat = %+v", qwen38.Compat)
	}
	toggle := byID["qwen3.7-max"]
	if toggle.Compat == nil || toggle.Compat.SupportsReasoningEffort || toggle.Compat.ThinkingTokenBudgetField != "thinking_budget" {
		t.Fatalf("qwen3.7-max compat = %+v", toggle.Compat)
	}
	glm := byID["glm-5.2"]
	if mapped, ok := glm.ThinkingLevelMap["off"]; !ok || mapped != nil {
		t.Fatalf("glm-5.2 off = %v present=%v", mapped, ok)
	}
	kimi := byID["kimi-k2.6"]
	if kimi.Compat == nil || kimi.Compat.ThinkingTokenBudgetField != "" {
		t.Fatalf("kimi compat = %+v", kimi.Compat)
	}

	individual, err := FromDevQwenTokenPlan("qwen-token-plan-individual", "openai-completions", raw)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, len(individual))
	for _, m := range individual {
		ids = append(ids, m.ID)
	}
	if !reflect.DeepEqual(ids, []string{"glm-5.2", "qwen3.7-max", "qwen3.8-max"}) {
		t.Fatalf("individual ids = %v", ids)
	}
}

func catalogIDs(provider string) []string {
	spec, ok := LookupProvider(provider)
	if !ok {
		return nil
	}
	var ids []string
	for _, m := range spec.Models {
		if m.ModelType() != "chat" {
			continue
		}
		ids = append(ids, m.ID)
	}
	sort.Strings(ids)
	return ids
}

func containsLevel(levels []string, want string) bool {
	for _, level := range levels {
		if level == want {
			return true
		}
	}
	return false
}
