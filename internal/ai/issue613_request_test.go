package ai

import (
	"encoding/json"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

func TestMiniMaxEffortRequestUsesOutputConfig(t *testing.T) {
	body, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "minimax", Model: "MiniMax-M3.1-Flash", Thinking: "low"})
	if err != nil {
		t.Fatal(err)
	}
	req := decodeAnthropicRequest(t, body)
	th, _ := req["thinking"].(map[string]any)
	if th["type"] != "adaptive" {
		t.Fatalf("thinking = %#v", req["thinking"])
	}
	if _, ok := th["budget_tokens"]; ok {
		t.Fatalf("budget thinking leaked: %#v", th)
	}
	oc, _ := req["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Fatalf("output_config = %#v", req["output_config"])
	}

	offBody, err := buildAnthropicRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "minimax", Model: "MiniMax-M3.1-Flash", Thinking: "off"})
	if err != nil {
		t.Fatal(err)
	}
	off := decodeAnthropicRequest(t, offBody)
	if _, ok := off["output_config"]; ok {
		t.Fatalf("off output_config = %#v", off["output_config"])
	}
	if th, ok := off["thinking"].(map[string]any); ok && th["type"] == "disabled" {
		t.Fatalf("off should not disable MiniMax thinking: %#v", off["thinking"])
	}
}

func TestAntLingThinkingUsesDeepSeekToggle(t *testing.T) {
	on := openAICompatBody(t, Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "ant-ling", Model: "Ling-3.1-flash", Thinking: "high", MaxTokens: 16}, "")
	th, _ := on["thinking"].(map[string]any)
	if th["type"] != "enabled" {
		t.Fatalf("high thinking = %#v", on["thinking"])
	}
	if _, ok := on["reasoning_effort"]; ok {
		t.Fatalf("reasoning_effort leaked: %#v", on)
	}
	if _, ok := on["reasoning"]; ok {
		t.Fatalf("reasoning leaked: %#v", on)
	}

	off := openAICompatBody(t, Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "ant-ling", Model: "Ling-3.1-flash", Thinking: "off", MaxTokens: 16}, "")
	th, _ = off["thinking"].(map[string]any)
	if th["type"] != "disabled" {
		t.Fatalf("off thinking = %#v", off["thinking"])
	}
	if _, ok := off["reasoning_effort"]; ok {
		t.Fatalf("off reasoning_effort leaked: %#v", off)
	}
}

func TestAntLingThinkingFormatAlias(t *testing.T) {
	models.RegisterProvider(models.ProviderSpec{
		ID: "fmt-ant-ling", DefaultAPI: "openai-completions", DefaultID: "m",
		Models: []models.Model{{
			Provider:  "fmt-ant-ling",
			ID:        "m",
			Reasoning: boolPtr(true),
			Compat:    &models.Compat{ThinkingFormat: "ant-ling"},
		}},
	})
	t.Cleanup(func() { models.UnregisterProvider("fmt-ant-ling") })

	body, err := buildOpenAIRequest(Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
		Options{Provider: "fmt-ant-ling", Model: "m", Thinking: "high"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	th, _ := req["thinking"].(map[string]any)
	if th["type"] != "enabled" {
		t.Fatalf("alias thinking = %#v", req["thinking"])
	}
	if _, ok := req["reasoning"]; ok {
		t.Fatalf("alias kept old ant-ling reasoning: %#v", req)
	}
}

func boolPtr(v bool) *bool { return &v }
