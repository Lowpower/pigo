package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

func TestQwenTokenPlanThinkingRequests(t *testing.T) {
	cases := []struct {
		provider, model, thinking string
		wantEnable                bool
		wantEffort                string
		wantBudget                bool
	}{
		{provider: "qwen-token-plan", model: "qwen3.8-max", thinking: "off", wantEnable: false},
		{provider: "qwen-token-plan", model: "qwen3.8-max", thinking: "medium", wantEnable: true, wantEffort: "medium"},
		{provider: "qwen-token-plan", model: "qwen3.7-max", thinking: "medium", wantEnable: true, wantBudget: true},
		{provider: "qwen-token-plan-cn", model: "qwen3.8-max", thinking: "off", wantEnable: false},
		{provider: "qwen-token-plan-individual", model: "qwen3.8-max", thinking: "medium", wantEnable: true, wantEffort: "medium"},
		{provider: "qwen-token-plan-individual-cn", model: "qwen3.7-max", thinking: "medium", wantEnable: true, wantBudget: true},
	}
	for _, tc := range cases {
		t.Run(tc.provider+"/"+tc.model+"/"+tc.thinking, func(t *testing.T) {
			var payload map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &payload)
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n"))
			}))
			defer srv.Close()

			stream, err := StreamFor(tc.provider, ClientConfig{APIKey: "k", BaseURL: srv.URL, HTTPClient: srv.Client()})(
				context.Background(),
				Context{Messages: []Message{{Role: RoleUser, Content: "hi"}}},
				Options{Provider: tc.provider, Model: tc.model, Thinking: tc.thinking},
			)
			if err != nil {
				t.Fatal(err)
			}
			stream.Collect()
			if payload["enable_thinking"] != tc.wantEnable {
				t.Fatalf("enable_thinking = %#v payload=%#v", payload["enable_thinking"], payload)
			}
			if tc.wantEffort == "" {
				if _, ok := payload["reasoning_effort"]; ok {
					t.Fatalf("reasoning_effort leaked: %#v", payload)
				}
			} else if payload["reasoning_effort"] != tc.wantEffort {
				t.Fatalf("reasoning_effort = %#v", payload["reasoning_effort"])
			}
			if tc.wantBudget {
				if payload["thinking_budget"] != float64(models.BudgetTokens(tc.thinking)) {
					t.Fatalf("thinking_budget = %#v", payload["thinking_budget"])
				}
				if _, ok := payload["reasoning_effort"]; ok {
					t.Fatalf("toggle-only sent reasoning_effort: %#v", payload)
				}
			} else if _, ok := payload["thinking_budget"]; ok {
				t.Fatalf("thinking_budget leaked: %#v", payload)
			}
		})
	}
}
