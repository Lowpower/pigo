package runtime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/compaction"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/session"
)

func TestContextTokensReestimatesWhenUsagePrecedesContextEdit(t *testing.T) {
	sess := session.New(t.TempDir(), t.TempDir())
	user, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "secret-text"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{TotalTokens: 50000},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "hi"}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendContextEdit(user.ID, json.RawMessage(`"x"`)); err != nil {
		t.Fatal(err)
	}

	e := &Engine{System: "abcd", Opts: Options{Session: sess}}
	msgs := session.ModelMessages(session.ContextEntries(sess))
	if got := compaction.ContextTokens(msgs, e.System, nil); got != 50000 {
		t.Fatalf("raw usage = %d, want 50000", got)
	}
	// "x" + "hi" + system "abcd", each ceil(n/4). The 400-token-scale usage is stale.
	if got := e.ContextTokens(msgs); got != 3 {
		t.Fatalf("projected = %d, want 3", got)
	}

	pending := append(append([]ai.Message{}, msgs...), usageMessage(ai.Usage{TotalTokens: 80}, "yo"))
	if got := e.ContextTokens(pending); got != 80 {
		t.Fatalf("unpersisted usage = %d, want 80", got)
	}

	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{TotalTokens: 80},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "yo"}},
	}); err != nil {
		t.Fatal(err)
	}
	later := session.ModelMessages(session.ContextEntries(sess))
	if got := e.ContextTokens(later); got != 80 {
		t.Fatalf("usage after edit = %d, want 80", got)
	}
}

func TestContextTokensReestimatesWhenUsagePrecedesCompaction(t *testing.T) {
	sess := session.New(t.TempDir(), t.TempDir())
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "old"}); err != nil {
		t.Fatal(err)
	}
	kept, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{TotalTokens: 50000},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "hi"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendCompaction("sum", kept.ID, 50000); err != nil {
		t.Fatal(err)
	}

	e := &Engine{Opts: Options{Session: sess}}
	msgs := session.ModelMessages(session.ContextEntries(sess))
	got := e.ContextTokens(msgs)
	want := compaction.ReestimateContextTokens(msgs, "", nil)
	if got != want || got >= 1000 {
		t.Fatalf("projected = %d, want reestimate %d under 1000", got, want)
	}

	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{TotalTokens: 70},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "next"}},
	}); err != nil {
		t.Fatal(err)
	}
	later := session.ModelMessages(session.ContextEntries(sess))
	if got := e.ContextTokens(later); got != 70 {
		t.Fatalf("usage after compaction = %d, want 70", got)
	}
}

func TestEstimatedTokensAfterDropsPreCompactionUsage(t *testing.T) {
	sess := session.New(t.TempDir(), t.TempDir())
	for _, text := range []string{strings.Repeat("a", 4000), strings.Repeat("b", 4000)} {
		if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": text}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sess.AppendMessage("assistant", &ai.AssistantMessage{
		Role:       ai.RoleAssistant,
		StopReason: ai.StopStop,
		Usage:      ai.Usage{TotalTokens: 90000},
		Content:    []*ai.Content{{Type: ai.KindText, Text: "hi"}},
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		Stream: ai.ScriptedStreamFn("## Goal\nDone.", 0),
		Opts: Options{
			Session: sess,
			Config:  config.Config{KeepRecentTokens: 100, Model: "test"},
		},
	}
	msgs := session.ModelMessages(session.ContextEntries(sess))
	out, err := e.CompactNowResult(context.Background(), msgs, "")
	if err != nil {
		t.Fatal(err)
	}
	if out.TokensBefore != 90000 {
		t.Fatalf("tokensBefore = %d, want 90000", out.TokensBefore)
	}
	want := compaction.ReestimateContextTokens(out.Messages, "", nil)
	if out.EstimatedTokensAfter != want || out.EstimatedTokensAfter >= out.TokensBefore {
		t.Fatalf("tokensAfter = %d, want reestimate %d below tokensBefore", out.EstimatedTokensAfter, want)
	}
}
