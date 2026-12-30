package runtime

import (
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/prompt"
	"github.com/Lowpower/pigo/internal/session"
)

func TestMidConvoSystemRewritesFlashRequest(t *testing.T) {
	cwd := t.TempDir()
	sess := session.New(cwd, t.TempDir())
	if _, err := sess.AppendMessage("system", session.DeclareSystem(map[string]string{prompt.SectionPreamble: "prompt v1"}, nil)); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "ok"}); err != nil {
		t.Fatal(err)
	}
	patch := session.DiffSystem(session.ReplaySystem(sess.GetBranch("")), map[string]string{prompt.SectionPreamble: "prompt v2"}, nil)
	if patch == nil {
		t.Fatal("expected prompt patch")
	}
	if _, err := sess.AppendMessage("system", *patch); err != nil {
		t.Fatal(err)
	}
	live := []ai.Message{
		{Role: ai.RoleUser, Content: "hi"},
		{Role: ai.RoleAssistant, Content: "ok"},
		{Role: ai.RoleUser, Content: "continue"},
	}
	e := &Engine{Provider: "deepseek", Opts: Options{Session: sess}}
	got := e.withMidConvoSystem(ai.Context{System: "prompt v2", Messages: live}, ai.Options{Provider: "deepseek", Model: "deepseek-flash"})
	if got.System != "prompt v1" {
		t.Fatalf("system = %q", got.System)
	}
	if len(got.Messages) != 4 || got.Messages[2].Role != ai.RoleSystem || got.Messages[2].Content != "prompt v2" {
		t.Fatalf("messages = %+v", got.Messages)
	}

	pro := e.withMidConvoSystem(ai.Context{System: "prompt v2", Messages: live}, ai.Options{Provider: "deepseek", Model: "deepseek-v4-pro"})
	if pro.System != "prompt v2" || len(pro.Messages) != 3 {
		t.Fatalf("pro = %+v", pro)
	}
}
