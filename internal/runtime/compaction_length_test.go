package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/compaction"
	"github.com/Lowpower/pigo/internal/session"
)

func lengthStopReply(text string) ai.StreamFn {
	return func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopLength,
			Content:    []*ai.Content{{Type: ai.KindText, Text: text}},
		}), nil
	}
}

func TestCompactionLengthStopDoesNotWriteSummary(t *testing.T) {
	sess := session.New(t.TempDir(), t.TempDir())
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "start"}); err != nil {
		t.Fatal(err)
	}
	appendToolAssistant(t, sess, toolUse("read", "a.go"))
	if _, err := sess.AppendMessage("toolResult", map[string]any{
		"role": "toolResult", "toolCallId": "read-a.go", "toolName": "read",
		"content": strings.Repeat("x", 4000),
	}); err != nil {
		t.Fatal(err)
	}
	appendUserText(t, sess, "tail")
	before := session.ModelMessages(session.ContextEntries(sess))
	leaf := sess.LeafID()

	e := compactionEngine(sess, lengthStopReply("partial summary"))
	_, err := e.runCompaction(context.Background(), "manual", before, compaction.Settings{KeepRecentTokens: 20}, false)
	if err == nil || err.Error() != "Summarization failed: generation hit the token cap and the summary is incomplete" {
		t.Fatalf("err = %v", err)
	}
	for _, entry := range sess.GetBranch("") {
		if entry.Type == "compaction" {
			t.Fatal("compaction entry was appended")
		}
	}
	if sess.LeafID() != leaf {
		t.Fatalf("leaf = %s, want %s", sess.LeafID(), leaf)
	}
	after := session.ModelMessages(session.ContextEntries(sess))
	if len(after) != len(before) {
		t.Fatalf("messages = %d, want %d", len(after), len(before))
	}
}

func TestBranchSummaryLengthStopDoesNotNavigate(t *testing.T) {
	sess := session.New(t.TempDir(), t.TempDir())
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "base"}); err != nil {
		t.Fatal(err)
	}
	stay, err := sess.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "stay"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sess.AppendMessage("user", map[string]any{"role": "user", "content": "side"}); err != nil {
		t.Fatal(err)
	}
	leaf, err := sess.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "leaf"})
	if err != nil {
		t.Fatal(err)
	}

	e := compactionEngine(sess, lengthStopReply("partial branch"))
	_, err = e.NavigateTree(context.Background(), stay.ID, session.NavigateOpts{Summarize: true})
	if err == nil || err.Error() != "Branch summary failed: generation hit the token cap and the summary is incomplete" {
		t.Fatalf("err = %v", err)
	}
	if sess.LeafID() != leaf.ID {
		t.Fatalf("leaf = %s, want %s", sess.LeafID(), leaf.ID)
	}
	for _, entry := range sess.Entries() {
		if entry.Type == "branch_summary" {
			t.Fatal("branch summary entry was appended")
		}
	}
}
