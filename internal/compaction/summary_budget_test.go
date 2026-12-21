package compaction

import (
	"context"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/models"
)

func registerSummaryCapModel(t *testing.T, provider, id string, maxTokens int) {
	t.Helper()
	models.RegisterProvider(models.ProviderSpec{
		ID: provider, DefaultAPI: "anthropic-messages", DefaultID: id,
		Models: []models.Model{{
			Provider: provider, ID: id, API: "anthropic-messages", MaxTokens: maxTokens,
		}},
	})
	t.Cleanup(func() { models.UnregisterProvider(provider) })
}

func captureSummaryMaxTokens(dst *[]int, reply string) ai.StreamFn {
	return func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		*dst = append(*dst, opts.MaxTokens)
		return ai.ScriptedStreamFn(reply, 0)(ctx, req, opts)
	}
}

func splitTurnMessages() []ai.Message {
	return []ai.Message{
		{Role: ai.RoleUser, Content: "OLD-USER " + strings.Repeat("h", 400)},
		assistantTools(toolCall("read", "old.go")),
		{Role: ai.RoleUser, Content: "TURN-USER " + strings.Repeat("u", 400)},
		assistantTools(toolCall("edit", "new.go")),
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
	}
}

func TestSummaryBudgetUsesModelCap(t *testing.T) {
	const modelCap = 50000
	registerSummaryCapModel(t, "sum-budget", "wide", modelCap)

	t.Run("regular", func(t *testing.T) {
		var got []int
		msgs := makeMessages(30, 4000)
		s := DefaultSettings()
		s.Provider = "sum-budget"
		if _, _, _, err := Compact(context.Background(), captureSummaryMaxTokens(&got, "## Goal\nDone."), "wide", msgs, s); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != modelCap {
			t.Fatalf("maxTokens = %v, want [%d]", got, modelCap)
		}
	})

	t.Run("split", func(t *testing.T) {
		var got []int
		s := Settings{KeepRecentTokens: 250, Provider: "sum-budget", PreviousSummary: "PREV"}
		if _, _, _, err := Compact(context.Background(), captureSummaryMaxTokens(&got, "PART"), "wide", splitTurnMessages(), s); err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("summary calls = %d, want history then turn prefix", len(got))
		}
		for i, n := range got {
			if n != modelCap {
				t.Fatalf("call %d maxTokens = %d, want model cap %d", i, n, modelCap)
			}
		}
	})

	t.Run("branch", func(t *testing.T) {
		var got []int
		msgs := []ai.Message{
			{Role: ai.RoleUser, Content: "try something"},
			{Role: ai.RoleAssistant, Content: "did it"},
		}
		opts := BranchSummaryOpts{Provider: "sum-budget", ReserveTokens: 100}
		if _, _, _, err := GenerateBranchSummary(context.Background(), captureSummaryMaxTokens(&got, "## Goal\nExplore."), "wide", msgs, opts); err != nil {
			t.Fatal(err)
		}
		if len(got) != 1 || got[0] != modelCap {
			t.Fatalf("maxTokens = %v, want [%d]", got, modelCap)
		}
	})
}

func TestReserveTokensDoesNotLowerSummaryBudget(t *testing.T) {
	const modelCap = 50000
	registerSummaryCapModel(t, "sum-reserve", "wide", modelCap)

	low := Settings{ReserveTokens: 100, KeepRecentTokens: 20000, Provider: "sum-reserve"}
	high := Settings{ReserveTokens: 16384, KeepRecentTokens: 20000, Provider: "sum-reserve"}
	if ShouldCompact(90000, 100000, low) {
		t.Fatal("reserve 100 should leave 90000 under a 100000 window")
	}
	if !ShouldCompact(90000, 100000, high) {
		t.Fatal("reserve 16384 should compact 90000 in a 100000 window")
	}

	msgs := makeMessages(30, 4000)
	var lowCap, highCap []int
	if _, _, _, err := Compact(context.Background(), captureSummaryMaxTokens(&lowCap, "## Goal\nDone."), "wide", msgs, low); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := Compact(context.Background(), captureSummaryMaxTokens(&highCap, "## Goal\nDone."), "wide", msgs, high); err != nil {
		t.Fatal(err)
	}
	if len(lowCap) != 1 || lowCap[0] != modelCap {
		t.Fatalf("low reserve maxTokens = %v, want [%d]", lowCap, modelCap)
	}
	if len(highCap) != 1 || highCap[0] != modelCap {
		t.Fatalf("high reserve maxTokens = %v, want [%d]", highCap, modelCap)
	}

	branchMsgs := []ai.Message{{Role: ai.RoleUser, Content: "x"}, {Role: ai.RoleAssistant, Content: "y"}}
	var branchLow, branchHigh []int
	if _, _, _, err := GenerateBranchSummary(context.Background(), captureSummaryMaxTokens(&branchLow, "## Goal\nExplore."), "wide", branchMsgs, BranchSummaryOpts{Provider: "sum-reserve", ReserveTokens: 100, ContextWindow: 128000}); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := GenerateBranchSummary(context.Background(), captureSummaryMaxTokens(&branchHigh, "## Goal\nExplore."), "wide", branchMsgs, BranchSummaryOpts{Provider: "sum-reserve", ReserveTokens: 16384, ContextWindow: 128000}); err != nil {
		t.Fatal(err)
	}
	if len(branchLow) != 1 || branchLow[0] != modelCap {
		t.Fatalf("branch low reserve maxTokens = %v, want [%d]", branchLow, modelCap)
	}
	if len(branchHigh) != 1 || branchHigh[0] != modelCap {
		t.Fatalf("branch high reserve maxTokens = %v, want [%d]", branchHigh, modelCap)
	}
}

func TestUnknownModelLeavesSummaryMaxTokensUnset(t *testing.T) {
	var got []int
	if _, _, err := Summarize(context.Background(), captureSummaryMaxTokens(&got, "done"), "missing", []ai.Message{{Role: ai.RoleUser, Content: "hello"}}, "", "no-such-provider", ""); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != 0 {
		t.Fatalf("maxTokens = %v, want unset", got)
	}
}
