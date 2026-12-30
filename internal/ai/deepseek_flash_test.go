package ai

import (
	"encoding/json"
	"testing"
)

func TestDeepSeekFlashSendsLaterSystemInPlace(t *testing.T) {
	body, err := buildOpenAIRequest(Context{
		System: "prompt v1",
		Messages: []Message{
			{Role: RoleUser, Content: "hi"},
			{Role: RoleAssistant, Content: "ok"},
			{Role: RoleSystem, Content: "prompt v2"},
			{Role: RoleUser, Content: "continue"},
		},
	}, Options{Provider: "deepseek", Model: "deepseek-flash"})
	if err != nil {
		t.Fatal(err)
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatal(err)
	}
	msgs, _ := req["messages"].([]any)
	if len(msgs) != 5 {
		t.Fatalf("messages = %#v", msgs)
	}
	roles := make([]string, 0, len(msgs))
	for _, raw := range msgs {
		m := raw.(map[string]any)
		roles = append(roles, m["role"].(string))
	}
	want := []string{"system", "user", "assistant", "system", "user"}
	for i := range want {
		if roles[i] != want[i] {
			t.Fatalf("roles = %v", roles)
		}
	}
	if msgs[0].(map[string]any)["content"] != "prompt v1" || msgs[3].(map[string]any)["content"] != "prompt v2" {
		t.Fatalf("systems = %#v %#v", msgs[0], msgs[3])
	}
}
