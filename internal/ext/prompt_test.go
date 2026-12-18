package ext

import (
	"testing"

	"github.com/Lowpower/pigo/internal/protocol"
)

func TestServeSendsPromptFields(t *testing.T) {
	msgs, err := driveServe(t, Handler{
		Name: "prompt-ext",
		Tools: []ToolDef{{
			Name:             "listed",
			Description:      "full description",
			Schema:           map[string]any{"type": "object"},
			PromptSnippet:    "  Line one\nline two  ",
			PromptGuidelines: []string{"  Keep it short  ", "Second rule"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var reg protocol.Message
	found := false
	for _, m := range msgs {
		if m.Type == protocol.TypeRegisterTool && m.Name == "listed" {
			reg = m
			found = true
		}
	}
	if !found {
		t.Fatalf("register_tool missing: %+v", msgs)
	}
	if reg.PromptSnippet != "  Line one\nline two  " || len(reg.PromptGuidelines) != 2 || reg.PromptGuidelines[1] != "Second rule" {
		t.Fatalf("register_tool = %+v", reg)
	}
	if reg.Description != "full description" {
		t.Fatalf("description = %q", reg.Description)
	}
}
