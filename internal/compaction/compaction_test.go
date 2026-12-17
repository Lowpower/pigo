package compaction

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/models"
)

func TestEstimateTokens(t *testing.T) {
	if got := EstimateTokens(ai.Message{Content: "abcdefgh"}); got != 2 { // ceil(8/4)
		t.Errorf("EstimateTokens(8 chars) = %d, want 2", got)
	}
	if got := EstimateTokens(ai.Message{Content: "abcde"}); got != 2 { // ceil(5/4)
		t.Errorf("EstimateTokens(5 chars) = %d, want 2", got)
	}
	if got := EstimateTokens(ai.Message{Content: strings.Repeat("x", 3500)}); got != 875 { // ceil(3500/4)
		t.Errorf("EstimateTokens(3500 chars) = %d, want 875", got)
	}
	if got := EstimateTokens(ai.Message{Content: ""}); got != 0 {
		t.Errorf("EstimateTokens(empty) = %d, want 0", got)
	}
}

func TestEstimateTokensIncludesThinkingToolArgsAndImages(t *testing.T) {
	thinking := ai.Message{
		Role: ai.RoleAssistant,
		Assistant: &ai.AssistantMessage{
			Content: []*ai.Content{
				{Type: ai.KindThinking, Thinking: "abcd"},
				{Type: ai.KindText, Text: "abcd"},
			},
		},
	}
	if got := EstimateTokens(thinking); got != 2 { // 8 chars, ceil(8/4)
		t.Fatalf("thinking+text = %d, want 2", got)
	}

	wide := strings.Repeat("x", 4000)
	tool := ai.Message{
		Role: ai.RoleAssistant,
		Assistant: &ai.AssistantMessage{
			Content: []*ai.Content{{
				Type:      ai.KindToolCall,
				ToolName:  "write",
				Arguments: map[string]any{"content": wide},
			}},
		},
	}
	if tool.Text() != "" {
		t.Fatalf("Text() = %q, want empty", tool.Text())
	}
	// "write" + {"content":"<4000 x>"} = 5 + 4014 = 4019 chars → ceil(4019/4) = 1005.
	if got := EstimateTokens(tool); got != 1005 {
		t.Fatalf("tool args = %d, want 1005", got)
	}

	img := ai.Message{
		Content: "ab",
		Images:  []ai.ImageContent{{Type: "image", Data: "xx", MimeType: "image/png"}},
	}
	// 2 chars + 4800 image chars → ceil(4802/4) = 1201 tokens.
	if got := EstimateTokens(img); got != 1201 {
		t.Fatalf("image = %d, want 1201", got)
	}
	two := ai.Message{Images: []ai.ImageContent{{}, {}}}
	if got := EstimateTokens(two); got != 2400 { // 9600/4
		t.Fatalf("two images = %d, want 2400", got)
	}
}

func TestContextTokensUsesLastUsagePlusTrailing(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: strings.Repeat("a", 400)},
		usageMessage(ai.Usage{Input: 10, Output: 5, CacheRead: 3, CacheWrite: 2, TotalTokens: 20}, "hi"),
		{Role: ai.RoleToolResult, Content: "abcdefgh"},
	}
	tools := []ai.Tool{{Name: "read", Description: "desc", Parameters: map[string]any{}}}
	if got := ContextTokens(msgs, strings.Repeat("s", 4000), tools); got != 22 {
		t.Fatalf("ContextTokens = %d, want 22 (usage 20 + trailing 2, system/tools excluded)", got)
	}

	msgs[1] = usageMessage(ai.Usage{Input: 10, Output: 5, CacheRead: 3, CacheWrite: 2}, "hi")
	if got := ContextTokens(msgs, "", nil); got != 22 {
		t.Fatalf("summed usage = %d, want 22", got)
	}

	later := append(append([]ai.Message{}, msgs...), usageMessage(ai.Usage{TotalTokens: 30}, "next"))
	if got := ContextTokens(later, "", nil); got != 30 {
		t.Fatalf("later usage = %d, want 30", got)
	}
}

func TestContextTokensNoUsageIncludesPrompt(t *testing.T) {
	msgs := []ai.Message{
		{
			Role: ai.RoleAssistant,
			Assistant: &ai.AssistantMessage{
				Content: []*ai.Content{{Type: ai.KindThinking, Thinking: "abcd"}},
			},
		},
		{
			Role:    ai.RoleUser,
			Content: "ab",
			Images:  []ai.ImageContent{{Type: "image", Data: "xx", MimeType: "image/png"}},
		},
	}
	tools := []ai.Tool{{Name: "read", Description: "desc", Parameters: map[string]any{}}}
	// thinking 1 + image message 1201 + ceil((4 + 54 tool JSON) / 4) = 1217.
	if got := ContextTokens(msgs, "abcd", tools); got != 1217 {
		t.Fatalf("ContextTokens = %d, want 1217", got)
	}
}

func TestContextTokensRejectsInvalidUsage(t *testing.T) {
	text := ai.Message{Role: ai.RoleUser, Content: "abcdefgh"}
	zero := usageMessage(ai.Usage{}, "abcdefgh")
	if got := ContextTokens([]ai.Message{text, zero}, "abcd", nil); got != 5 {
		t.Fatalf("zero usage = %d, want 5", got)
	}
	aborted := usageMessage(ai.Usage{TotalTokens: 99999}, "abcdefgh")
	aborted.Assistant.StopReason = ai.StopAborted
	if got := ContextTokens([]ai.Message{aborted}, "", nil); got != 2 {
		t.Fatalf("aborted usage = %d, want 2", got)
	}
	errored := usageMessage(ai.Usage{TotalTokens: 99999}, "abcdefgh")
	errored.Assistant.StopReason = ai.StopError
	if got := ContextTokens([]ai.Message{errored}, "", nil); got != 2 {
		t.Fatalf("error usage = %d, want 2", got)
	}

	valid := usageMessage(ai.Usage{TotalTokens: 50}, "hi")
	zeroAfter := usageMessage(ai.Usage{}, "abcdefgh")
	trail := ai.Message{Role: ai.RoleToolResult, Content: "abcdefgh"}
	if got := ContextTokens([]ai.Message{valid, trail, zeroAfter}, strings.Repeat("s", 400), nil); got != 54 {
		t.Fatalf("usage then invalid = %d, want 54", got)
	}
}

func TestShouldCompactCountsToolResultAfterUsage(t *testing.T) {
	s := Settings{ReserveTokens: 16384}
	msgs := []ai.Message{
		usageMessage(ai.Usage{TotalTokens: 1000}, "ok"),
		{Role: ai.RoleToolResult, Content: strings.Repeat("x", 40000)},
	}
	tokens := ContextTokens(msgs, "", nil)
	if !ShouldCompact(tokens, 20000, s) {
		t.Fatalf("tokens %d should compact in a 20000 window", tokens)
	}
	if ShouldCompact(ContextTokens(msgs[:1], "", nil), 20000, s) {
		t.Fatal("usage alone should stay under the threshold")
	}
}

func usageMessage(usage ai.Usage, text string) ai.Message {
	return ai.Message{
		Role:    ai.RoleAssistant,
		Content: text,
		Assistant: &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopStop,
			Usage:      usage,
			Content:    []*ai.Content{{Type: ai.KindText, Text: text}},
		},
	}
}

func TestOutputContextTokensStaysAtThreePointFive(t *testing.T) {
	msgs := []ai.Message{
		usageMessage(ai.Usage{TotalTokens: 2000}, strings.Repeat("q", 400)),
		{Role: ai.RoleUser, Content: strings.Repeat("x", 3500)},
	}
	if got := OutputContextTokens(msgs, "", nil); got != 3000 {
		t.Fatalf("output cap estimate = %d, want 3000 (usage 2000 + ceil(3500/3.5))", got)
	}
	if got := ContextTokens(msgs, "", nil); got != 2875 {
		t.Fatalf("compaction estimate = %d, want 2875 (usage 2000 + ceil(3500/4))", got)
	}
}

func TestReestimateContextTokensDropsUsageAndSystemMessages(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleSystem, Content: strings.Repeat("s", 400)},
		{Role: ai.RoleUser, Content: "abcd"},
		usageMessage(ai.Usage{TotalTokens: 99999}, "hi"),
	}
	if got := ReestimateContextTokens(msgs, "abcd", nil); got != 3 {
		t.Fatalf("reestimate = %d, want 3 (user + assistant + prompt, system message skipped)", got)
	}
	if got := ContextTokens(msgs, "abcd", nil); got != 99999 {
		t.Fatalf("usage path = %d, want 99999", got)
	}
}

func TestShouldCompact(t *testing.T) {
	s := DefaultSettings() // reserve 16384
	if !ShouldCompact(90000, 100000, s) {
		t.Error("90000 tokens in a 100000 window should trigger compaction")
	}
	if ShouldCompact(50000, 100000, s) {
		t.Error("50000 tokens in a 100000 window should not trigger compaction")
	}
}

func TestFindCutPointKeepsUserBoundary(t *testing.T) {
	// 30 messages of 4000 chars each = 1000 tokens each, alternating user/assistant.
	msgs := makeMessages(30, 4000)
	// keepRecent 20000 keeps 20 messages, so the cut is index 10.
	got, err := FindCutPoint(msgs, 20000)
	if err != nil {
		t.Fatal(err)
	}
	if got.Skip || got.Split || got.Index != 10 || got.TurnStart != -1 {
		t.Fatalf("cut = %+v, want index 10", got)
	}
	if msgs[got.Index].Role != ai.RoleUser {
		t.Fatalf("cut role = %s, want user", msgs[got.Index].Role)
	}
	// Whole conversation fits within keepRecent -> nothing to summarize.
	fit, err := FindCutPoint(msgs, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	if !fit.Skip || fit.Index != 0 || fit.Split {
		t.Fatalf("large keep = %+v, want skip", fit)
	}
}

func TestFindCutPointNeverLandsOnToolResult(t *testing.T) {
	// Issue 216: user, assistant tool call, 4000-char toolResult, user; keep 900.
	// The budget is crossed on the tool result. The next legal cut is the last user.
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "u"},
		assistantTools(toolCall("read", "a.go")),
		{Role: ai.RoleToolResult, ToolCallID: "read-a.go", ToolName: "read", Content: strings.Repeat("x", 4000)},
		{Role: ai.RoleUser, Content: "v"},
	}
	got, err := FindCutPoint(msgs, 900)
	if err != nil {
		t.Fatal(err)
	}
	if got.Index != 3 || got.Split || msgs[got.Index].Role != ai.RoleUser {
		t.Fatalf("cut = %+v role=%s, want last user", got, msgs[got.Index].Role)
	}
}

func TestFindCutPointConsecutiveToolResults(t *testing.T) {
	later := []ai.Message{
		{Role: ai.RoleUser, Content: "u"},
		assistantTools(toolCall("read", "a.go")),
		{Role: ai.RoleToolResult, Content: strings.Repeat("x", 4000)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("y", 4000)},
		{Role: ai.RoleUser, Content: "v"},
	}
	got, err := FindCutPoint(later, 900)
	if err != nil {
		t.Fatal(err)
	}
	if got.Index != 4 || got.Split || later[got.Index].Role != ai.RoleUser {
		t.Fatalf("later user cut = %+v", got)
	}

	// No message after the tool results: fall back to the assistant that called them.
	trailing := later[:4]
	got, err = FindCutPoint(trailing, 900)
	if err != nil {
		t.Fatal(err)
	}
	if got.Index != 1 || !got.Split || got.TurnStart != 0 {
		t.Fatalf("trailing cut = %+v, want assistant split", got)
	}
	if trailing[got.Index].Role != ai.RoleAssistant {
		t.Fatalf("cut role = %s", trailing[got.Index].Role)
	}
}

func TestFindCutPointSplitsOversizedTurn(t *testing.T) {
	// One user span. Each message is ceil(400/4) tokens. keep 250 crosses on a
	// tool result and the next legal cut is the following assistant.
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: strings.Repeat("u", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
	}
	got, err := FindCutPoint(msgs, 250)
	if err != nil {
		t.Fatal(err)
	}
	if got.Index != 6 || !got.Split || got.TurnStart != 0 {
		t.Fatalf("cut = %+v, want split at assistant 6", got)
	}
}

func TestFindCutPointNoLegalCut(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleToolResult, Content: strings.Repeat("x", 4000)},
		{Role: ai.RoleTool, Content: strings.Repeat("y", 4000)},
	}
	_, err := FindCutPoint(msgs, 1)
	if !errors.Is(err, ErrNoLegalCut) {
		t.Fatalf("err = %v, want ErrNoLegalCut", err)
	}
}

func TestCompactReplacesOldWithSummary(t *testing.T) {
	msgs := makeMessages(30, 4000)
	summarizer := ai.ScriptedStreamFn("## Goal\nFinish pigo. Done.", 0)

	before := EstimateContextTokens(msgs)
	compacted, summary, _, err := Compact(context.Background(), summarizer, "test", msgs, DefaultSettings())
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}

	if summary == "" || !strings.Contains(summary, "Goal") {
		t.Errorf("summary = %q, want the scripted summary", summary)
	}
	// summary message + last 20 kept = 21 messages.
	if len(compacted) != 21 {
		t.Fatalf("compacted len = %d, want 21", len(compacted))
	}
	if !strings.HasPrefix(compacted[0].Content, SummaryMarker) || !strings.Contains(compacted[0].Content, "Goal") {
		t.Errorf("compacted[0] = %q, want summary marker + summary", compacted[0].Content)
	}
	after := EstimateContextTokens(compacted)
	if after >= before {
		t.Errorf("compacted context (%d) not smaller than original (%d)", after, before)
	}
}

func TestCompactPassesCustomInstructions(t *testing.T) {
	msgs := makeMessages(30, 4000)
	var prompt string
	sf := func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		if len(req.Messages) > 0 {
			prompt = req.Messages[len(req.Messages)-1].Content
		}
		return ai.ScriptedStreamFn("## Goal\nFocus.", 0)(ctx, req, opts)
	}
	s := DefaultSettings()
	s.CustomInstructions = "Focus on code changes"
	if _, _, _, err := Compact(context.Background(), sf, "test", msgs, s); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Additional focus: Focus on code changes") {
		t.Fatalf("summarization prompt missing custom instructions:\n%s", prompt)
	}
}
func TestSummarizeUpdatePromptIncludesPreviousSummary(t *testing.T) {
	msgs := []ai.Message{{Role: ai.RoleUser, Content: "new work"}}
	var prompt string
	var prior []ai.Message
	sf := func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		if len(req.Messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(req.Messages))
		}
		if len(req.Tools) != 0 {
			t.Fatalf("tools = %d, want 0", len(req.Tools))
		}
		if req.System != SummarizationSystemPrompt {
			t.Fatalf("system = %q", req.System)
		}
		prompt = req.Messages[0].Content
		prior = append([]ai.Message(nil), req.Messages...)
		return ai.ScriptedStreamFn("## Goal\nUpdated.", 0)(ctx, req, opts)
	}
	summary, _, err := Summarize(context.Background(), sf, "test", msgs, "Keep the API", "prov", "OLD GOAL", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "Goal") || !strings.Contains(summary, "Updated") {
		t.Fatalf("summary = %q", summary)
	}
	if len(prior) != 1 || !strings.Contains(prior[0].Content, "<conversation>\n[User]: new work\n</conversation>") {
		t.Fatalf("conversation = %+v", prior)
	}
	if !strings.Contains(prompt, "<previous-summary>\nOLD GOAL\n</previous-summary>") {
		t.Fatalf("prompt missing previous summary:\n%s", prompt)
	}
	if !strings.Contains(prompt, "PRESERVE all existing information from the previous summary") {
		t.Fatalf("prompt missing update instructions:\n%s", prompt)
	}
	if strings.Contains(prompt, "The messages above are a conversation to summarize.") {
		t.Fatalf("update request used the initial prompt:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Additional focus: Keep the API") {
		t.Fatalf("prompt missing custom instructions:\n%s", prompt)
	}
	if strings.Index(prompt, "</previous-summary>") > strings.Index(prompt, "PRESERVE all existing information") {
		t.Fatalf("previous summary should precede the update prompt:\n%s", prompt)
	}
}

func TestSummarizeWithoutPreviousUsesInitialPrompt(t *testing.T) {
	var prompt string
	sf := func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		if len(req.Messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(req.Messages))
		}
		prompt = req.Messages[0].Content
		return ai.ScriptedStreamFn("## Goal\nFirst.", 0)(ctx, req, opts)
	}
	msgs := []ai.Message{{Role: ai.RoleUser, Content: "hello"}}
	if _, _, err := Summarize(context.Background(), sf, "test", msgs, "", "", "", 0); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, "<previous-summary>") || strings.Contains(prompt, "PRESERVE all existing information") {
		t.Fatalf("initial prompt included an update:\n%s", prompt)
	}
	if !strings.Contains(prompt, "The messages above are a conversation to summarize.") {
		t.Fatalf("prompt = %q", prompt)
	}
}

func TestCollectFileLists(t *testing.T) {
	msgs := []ai.Message{assistantTools(
		toolCall("read", "a.go"),
		toolCall("read", "b.go"),
		toolCall("edit", "b.go"),
		toolCall("write", "c.go"),
		toolCall("grep", "d.go"),
		toolCall("bash", "e.go"),
		toolCall("read", ""),
		toolCall("read", 12),
	)}
	got := CollectFileLists(msgs, []string{"z.go", "c.go"}, []string{"m.go"}, true)
	if strings.Join(got.ReadFiles, ",") != "a.go,z.go" {
		t.Fatalf("readFiles = %v", got.ReadFiles)
	}
	if strings.Join(got.ModifiedFiles, ",") != "b.go,c.go,m.go" {
		t.Fatalf("modifiedFiles = %v", got.ModifiedFiles)
	}

	skipped := CollectFileLists(msgs, []string{"secret.go"}, []string{"hidden.go"}, false)
	if strings.Join(skipped.ReadFiles, ",") != "a.go" {
		t.Fatalf("readFiles without prior = %v", skipped.ReadFiles)
	}
	if strings.Join(skipped.ModifiedFiles, ",") != "b.go,c.go" {
		t.Fatalf("modifiedFiles without prior = %v", skipped.ModifiedFiles)
	}
}

func TestCollectFileListsNestedCalls(t *testing.T) {
	msgs := []ai.Message{
		assistantTools(toolCall("read", "direct.go")),
		{
			Role:     ai.RoleToolResult,
			ToolName: "codemode",
			NestedCalls: &ai.NestedToolCalls{Calls: []ai.NestedToolCall{
				{Name: "read", Status: "ok", Arguments: map[string]any{"path": "nested-read.go"}},
				{Name: "edit", Status: "error", Arguments: map[string]any{"path": "nested-edit.go"}},
				{Name: "write", Status: "unfinished", Arguments: map[string]any{"path": "direct.go"}},
				{Name: "read", Arguments: map[string]any{"path": ""}},
				{Name: "read", Arguments: map[string]any{"path": 12}},
				{Name: "read"},
				{Name: "grep", Arguments: map[string]any{"path": "skip.go"}},
				{Name: "read", Status: "ok", Arguments: map[string]any{"path": "nested-edit.go"}},
			}, Complete: true},
		},
	}
	got := CollectFileLists(msgs, []string{"prior.go"}, []string{"nested-read.go"}, true)
	if strings.Join(got.ReadFiles, ",") != "prior.go" {
		t.Fatalf("readFiles = %v", got.ReadFiles)
	}
	if strings.Join(got.ModifiedFiles, ",") != "direct.go,nested-edit.go,nested-read.go" {
		t.Fatalf("modifiedFiles = %v", got.ModifiedFiles)
	}
}

func TestAppendFileSectionsOmitsEmpty(t *testing.T) {
	if got := AppendFileSections("summary", FileLists{}); got != "summary" {
		t.Fatalf("empty lists = %q", got)
	}
	got := AppendFileSections("summary", FileLists{ReadFiles: []string{"a.go"}, ModifiedFiles: []string{"b.go"}})
	want := "summary\n\n<read-files>\na.go\n</read-files>\n\n<modified-files>\nb.go\n</modified-files>"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestCompactAppendsFileSections(t *testing.T) {
	msgs := []ai.Message{
		assistantTools(toolCall("read", "only.go")),
		{Role: ai.RoleUser, Content: strings.Repeat("z", 80)},
	}
	s := Settings{KeepRecentTokens: 20, PreviousSummary: "OLD"}
	compacted, summary, _, err := Compact(context.Background(), ai.ScriptedStreamFn("## Goal\nNext.", 0), "test", msgs, s)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "Goal") || !strings.Contains(summary, "<read-files>\nonly.go\n</read-files>") {
		t.Fatalf("summary = %q", summary)
	}
	if !strings.Contains(compacted[0].Content, "<read-files>\nonly.go\n</read-files>") {
		t.Fatalf("context summary = %q", compacted[0].Content)
	}
}

func assistantTools(calls ...*ai.Content) ai.Message {
	blocks := append([]*ai.Content{{Type: ai.KindText, Text: "did"}}, calls...)
	return ai.Message{
		Role:    ai.RoleAssistant,
		Content: "did",
		Assistant: &ai.AssistantMessage{
			Role:    ai.RoleAssistant,
			Content: blocks,
		},
	}
}

func toolCall(name string, path any) *ai.Content {
	args := map[string]any{}
	if path != nil {
		args["path"] = path
	}
	return &ai.Content{Type: ai.KindToolCall, ToolID: name, ToolName: name, Arguments: args}
}

func TestCompactMergesSplitTurnSummaries(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "OLD-USER " + strings.Repeat("h", 400)},
		assistantTools(toolCall("read", "old.go")),
		{Role: ai.RoleUser, Content: "TURN-USER " + strings.Repeat("u", 400)},
		assistantTools(toolCall("edit", "new.go")),
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
	}
	// 400 chars is ceil(400/4) tokens, plus a few for the prefixes and tool-call args.
	// The tail assistant+tool is under 250; including the previous tool crosses it.
	var prompts []string
	sf := func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		prompts = append(prompts, req.Messages[0].Content)
		reply := "PREFIX"
		if len(prompts) == 1 {
			reply = "HIST"
		}
		return ai.ScriptedStreamFn(reply, 0)(ctx, req, opts)
	}
	s := Settings{KeepRecentTokens: 250, PreviousSummary: "PREV", CustomInstructions: "Focus on files"}
	compacted, summary, usage, err := Compact(context.Background(), sf, "test", msgs, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(prompts) != 2 {
		t.Fatalf("summary calls = %d, want history then turn prefix", len(prompts))
	}
	if !strings.Contains(prompts[0], "OLD-USER") || !strings.Contains(prompts[0], "<previous-summary>") || !strings.Contains(prompts[0], "PREV") {
		t.Fatalf("history prompt = %s", prompts[0])
	}
	if !strings.Contains(prompts[0], "Additional focus: Focus on files") {
		t.Fatalf("history prompt missing custom instructions:\n%s", prompts[0])
	}
	if strings.Contains(prompts[0], "TURN-USER") {
		t.Fatalf("history prompt included the split turn:\n%s", prompts[0])
	}
	if !strings.Contains(prompts[1], TurnPrefixSummarizationPrompt) || !strings.Contains(prompts[1], "TURN-USER") {
		t.Fatalf("turn prefix prompt = %s", prompts[1])
	}
	if strings.Contains(prompts[1], "<previous-summary>") || strings.Contains(prompts[1], "Additional focus:") || strings.Contains(prompts[1], "OLD-USER") {
		t.Fatalf("turn prefix prompt leaked history:\n%s", prompts[1])
	}
	wantMerge := "HIST\n\n---\n\n**Turn Context (split turn):**\n\nPREFIX"
	if !strings.Contains(summary, wantMerge) {
		t.Fatalf("summary = %q, want merged checkpoints", summary)
	}
	if !strings.Contains(summary, "<read-files>\nold.go\n</read-files>") || !strings.Contains(summary, "<modified-files>\nnew.go\n</modified-files>") {
		t.Fatalf("summary files = %q", summary)
	}
	if len(compacted) != 3 || !strings.Contains(compacted[0].Content, wantMerge) {
		t.Fatalf("compacted len=%d first=%q", len(compacted), compacted[0].Content)
	}
	if compacted[1].Role != ai.RoleAssistant {
		t.Fatalf("kept tail starts at %s", compacted[1].Role)
	}
	// ScriptedStreamFn counts one output token per word. HIST and PREFIX are one each.
	if usage.Output != 2 || usage.TotalTokens != 2 {
		t.Fatalf("split usage = %+v, want both summary requests", usage)
	}
}

func TestCompactSplitTurnUsesPreviousSummaryWhenHistoryEmpty(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: strings.Repeat("u", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
		{Role: ai.RoleAssistant, Content: strings.Repeat("a", 400)},
		{Role: ai.RoleToolResult, Content: strings.Repeat("t", 400)},
	}
	var calls int
	sf := func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
		calls++
		if strings.Contains(req.Messages[0].Content, "<previous-summary>") || strings.Contains(req.Messages[0].Content, "Additional focus:") {
			t.Fatalf("empty history should not be resummarized:\n%s", req.Messages[0].Content)
		}
		return ai.ScriptedStreamFn("PREFIX", 0)(ctx, req, opts)
	}
	s := Settings{KeepRecentTokens: 250, PreviousSummary: "PREV-ONLY", CustomInstructions: "ignore"}
	_, summary, usage, err := Compact(context.Background(), sf, "test", msgs, s)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want only the turn prefix", calls)
	}
	if !strings.Contains(summary, "PREV-ONLY\n\n---\n\n**Turn Context (split turn):**\n\nPREFIX") {
		t.Fatalf("summary = %q", summary)
	}
	if usage.Output != 1 || usage.TotalTokens != 1 {
		t.Fatalf("usage = %+v, want only the turn-prefix request", usage)
	}
}

func TestCompactRefusesToolResultOnlySpan(t *testing.T) {
	msgs := []ai.Message{{Role: ai.RoleToolResult, Content: strings.Repeat("x", 4000)}}
	got, summary, usage, err := Compact(context.Background(), ai.ScriptedStreamFn("NO", 0), "test", msgs, Settings{KeepRecentTokens: 1})
	if !errors.Is(err, ErrNoLegalCut) {
		t.Fatalf("err = %v", err)
	}
	if summary != "" || len(got) != 1 || usage != (ai.Usage{}) {
		t.Fatalf("summary=%q len=%d usage=%+v", summary, len(got), usage)
	}
}

func TestCompactNoopWhenSmall(t *testing.T) {
	msgs := makeMessages(3, 100)
	compacted, summary, usage, err := Compact(context.Background(), ai.ScriptedStreamFn("x", 0), "test", msgs, DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if summary != "" || len(compacted) != len(msgs) {
		t.Errorf("small conversation should be unchanged; summary=%q len=%d", summary, len(compacted))
	}
	if usage != (ai.Usage{}) {
		t.Errorf("skipped summary usage = %+v, want zero", usage)
	}
}

func makeMessages(n, chars int) []ai.Message {
	msgs := make([]ai.Message, n)
	for i := range msgs {
		role := ai.RoleUser
		if i%2 == 1 {
			role = ai.RoleAssistant
		}
		msgs[i] = ai.Message{Role: role, Content: strings.Repeat("x", chars)}
	}
	return msgs
}

func TestGenerateBranchSummaryPrependsPreamble(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "try something"},
		{Role: ai.RoleAssistant, Content: "did it"},
	}
	got, _, _, err := GenerateBranchSummary(context.Background(), ai.ScriptedStreamFn("## Goal\nExplore.", 0), "test", msgs, BranchSummaryOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got, BranchSummaryPreamble) || !strings.Contains(got, "Goal") {
		t.Fatalf("summary = %q", got)
	}
}

func TestGenerateBranchSummaryPromptBoundary(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "try something"},
		{Role: ai.RoleAssistant, Content: "did it"},
	}
	prompt := captureBranchSummaryPrompt(t, msgs, BranchSummaryOpts{})

	const boundary = "# Conversation\n[User]: try something\n\n[Assistant]: did it\n\n# Instructions\n"
	if !strings.HasPrefix(prompt, boundary) {
		t.Fatalf("prompt = %q, want prefix %q", prompt, boundary)
	}
	if strings.Contains(prompt, "<conversation>") || strings.Contains(prompt, "</conversation>") {
		t.Fatalf("prompt still wraps the conversation in XML:\n%s", prompt)
	}
	instr := strings.TrimPrefix(prompt, boundary)
	for _, sentence := range []string{
		"The messages above are earlier context from an ongoing conversation. Later messages are stored separately and do not need to be reconstructed.",
		"Only summarize information explicitly present above. Do not infer or recreate later messages.",
		"## Goal",
	} {
		if !strings.Contains(instr, sentence) {
			t.Fatalf("instructions missing %q:\n%s", sentence, instr)
		}
	}
	if strings.Index(instr, "Later messages are stored separately") > strings.Index(instr, "## Goal") {
		t.Fatalf("stored-separately wording should introduce the instructions:\n%s", instr)
	}
	if strings.Index(instr, "## Next Steps") > strings.Index(instr, "Do not infer or recreate later messages.") {
		t.Fatalf("do-not-recreate wording should close the instructions:\n%s", instr)
	}
}

func TestGenerateBranchSummaryCustomInstructions(t *testing.T) {
	msgs := []ai.Message{{Role: ai.RoleUser, Content: "try something"}}
	prompt := captureBranchSummaryPrompt(t, msgs, BranchSummaryOpts{CustomInstructions: "Focus on file paths"})
	if !strings.Contains(prompt, "# Instructions\n") || !strings.Contains(prompt, "## Goal") {
		t.Fatalf("custom focus should keep the default instructions:\n%s", prompt)
	}
	if !strings.Contains(prompt, "Additional focus: Focus on file paths") {
		t.Fatalf("prompt missing custom instructions:\n%s", prompt)
	}
	if strings.Contains(prompt, "<conversation>") {
		t.Fatalf("prompt still wraps the conversation in XML:\n%s", prompt)
	}
}

func TestGenerateBranchSummaryReplaceInstructions(t *testing.T) {
	msgs := []ai.Message{{Role: ai.RoleUser, Content: "try something"}}
	prompt := captureBranchSummaryPrompt(t, msgs, BranchSummaryOpts{
		CustomInstructions:  "Just the decisions.",
		ReplaceInstructions: true,
	})
	const boundary = "# Conversation\n[User]: try something\n\n# Instructions\n"
	if !strings.HasPrefix(prompt, boundary) {
		t.Fatalf("prompt = %q, want prefix %q", prompt, boundary)
	}
	instr := strings.TrimPrefix(prompt, boundary)
	if instr != "Just the decisions." {
		t.Fatalf("instructions = %q, want custom text only", instr)
	}
	if strings.Contains(prompt, "## Goal") || strings.Contains(prompt, "<conversation>") {
		t.Fatalf("replaced prompt kept default sections or XML:\n%s", prompt)
	}
}

func captureBranchSummaryPrompt(t *testing.T, msgs []ai.Message, opts BranchSummaryOpts) string {
	t.Helper()
	var prompt string
	sf := func(ctx context.Context, req ai.Context, streamOpts ai.Options) (*ai.EventStream, error) {
		if len(req.Messages) != 1 {
			t.Fatalf("messages = %d, want 1", len(req.Messages))
		}
		prompt = req.Messages[0].Content
		return ai.ScriptedStreamFn("## Goal\nExplore.", 0)(ctx, req, streamOpts)
	}
	if _, _, _, err := GenerateBranchSummary(context.Background(), sf, "test", msgs, opts); err != nil {
		t.Fatal(err)
	}
	if prompt == "" {
		t.Fatal("summarizer was not called")
	}
	return prompt
}

func TestGenerateBranchSummaryFiles(t *testing.T) {
	msgs := []ai.Message{
		assistantTools(toolCall("read", "too-big.go")),
		{Role: ai.RoleUser, Content: "new"},
	}
	msgs[0].Content = strings.Repeat("q", 400)
	msgs[0].Assistant.Content[0].Text = msgs[0].Content
	opts := BranchSummaryOpts{
		ContextWindow: 20,
		ReserveTokens: 10,
		PriorRead:     []string{"kept.go"},
		PriorModified: []string{"old.go"},
	}
	got, files, _, err := GenerateBranchSummary(context.Background(), ai.ScriptedStreamFn("## Goal\nExplore.", 0), "test", msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files.ReadFiles, ",") != "kept.go" {
		t.Fatalf("readFiles = %v", files.ReadFiles)
	}
	if strings.Join(files.ModifiedFiles, ",") != "old.go" {
		t.Fatalf("modifiedFiles = %v", files.ModifiedFiles)
	}
	if !strings.HasPrefix(got, BranchSummaryPreamble) || !strings.Contains(got, "<read-files>\nkept.go\n</read-files>") {
		t.Fatalf("summary = %q", got)
	}
	if strings.Contains(got, "too-big.go") {
		t.Fatalf("summary included a file from a message outside the budget: %q", got)
	}
}

func TestGenerateBranchSummaryNestedFiles(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: strings.Repeat("q", 400)},
		{Role: ai.RoleToolResult, ToolName: "codemode", NestedCalls: &ai.NestedToolCalls{
			Calls: []ai.NestedToolCall{{Name: "read", Status: "ok", Arguments: map[string]any{"path": "outside.go"}}},
		}},
		{Role: ai.RoleUser, Content: "new"},
		{Role: ai.RoleToolResult, ToolName: "codemode", NestedCalls: &ai.NestedToolCalls{
			Calls: []ai.NestedToolCall{{Name: "read", Status: "ok", Arguments: map[string]any{"path": "inside.go"}}},
		}},
	}
	opts := BranchSummaryOpts{ContextWindow: 20, ReserveTokens: 10}
	got, files, _, err := GenerateBranchSummary(context.Background(), ai.ScriptedStreamFn("## Goal\nExplore.", 0), "test", msgs, opts)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files.ReadFiles, ",") != "inside.go" {
		t.Fatalf("readFiles = %v", files.ReadFiles)
	}
	if len(files.ModifiedFiles) != 0 {
		t.Fatalf("modifiedFiles = %v", files.ModifiedFiles)
	}
	if !strings.Contains(got, "<read-files>\ninside.go\n</read-files>") || strings.Contains(got, "outside.go") {
		t.Fatalf("summary = %q", got)
	}
}

func TestSerializeConversation(t *testing.T) {
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "do it"},
		{
			Role: ai.RoleAssistant,
			Assistant: &ai.AssistantMessage{Content: []*ai.Content{
				{Type: ai.KindThinking, Thinking: "plan"},
				{Type: ai.KindThinking, Redacted: true, Thinking: "[Reasoning redacted]"},
				{Type: ai.KindText, Text: "running"},
				{Type: ai.KindToolCall, ToolName: "read", Arguments: map[string]any{"path": "foo.ts"}},
				{Type: ai.KindToolCall, ToolName: "bash", Arguments: map[string]any{"command": "ls", "block": false}},
			}},
		},
		{Role: ai.RoleToolResult, Content: "file contents"},
		{Role: ai.RoleUser, Content: ""},
		{Role: ai.RoleToolResult, Content: ""},
	}
	got := SerializeConversation(msgs)
	want := strings.Join([]string{
		"[User]: do it",
		"[Assistant]: running",
		`[Assistant tool calls]: read(path="foo.ts"); bash(block=false, command="ls")`,
		"[Tool result]: file contents",
	}, "\n\n")
	if got != want {
		t.Fatalf("serialized =\n%s\nwant\n%s", got, want)
	}
	if strings.Contains(got, "plan") || strings.Contains(got, "[Reasoning redacted]") || strings.Contains(got, "[Assistant thinking]") {
		t.Fatalf("thinking leaked into transcript:\n%s", got)
	}
}

func TestSerializeConversationTruncatesToolResults(t *testing.T) {
	exact := strings.Repeat("b", toolResultMaxChars)
	got := SerializeConversation([]ai.Message{{Role: ai.RoleToolResult, Content: exact}})
	if got != "[Tool result]: "+exact {
		t.Fatalf("exact result was truncated: len=%d", len(got))
	}
	if strings.Contains(got, "truncated") {
		t.Fatalf("exact result included a truncation marker: %q", got[len(got)-40:])
	}

	body := strings.Repeat("a", toolResultMaxChars+1)
	got = SerializeConversation([]ai.Message{{Role: ai.RoleToolResult, Content: body}})
	prefix := "[Tool result]: " + strings.Repeat("a", toolResultMaxChars)
	if !strings.HasPrefix(got, prefix) {
		t.Fatalf("truncated result does not keep the first %d characters", toolResultMaxChars)
	}
	if !strings.HasSuffix(got, "\n\n[... 1 more characters truncated]") {
		t.Fatalf("marker = %q", got[len(prefix):])
	}
}

func TestSummarizeRequestShape(t *testing.T) {
	models.RegisterProvider(models.ProviderSpec{
		ID: "sum-cap", DefaultAPI: "anthropic-messages", DefaultID: "small",
		Models: []models.Model{{
			Provider: "sum-cap", ID: "small", API: "anthropic-messages", MaxTokens: 4096,
		}},
	})
	t.Cleanup(func() { models.UnregisterProvider("sum-cap") })

	var req ai.Context
	var opts ai.Options
	sf := func(ctx context.Context, gotReq ai.Context, gotOpts ai.Options) (*ai.EventStream, error) {
		req = gotReq
		opts = gotOpts
		return ai.ScriptedStreamFn("## Goal\nDone.", 0)(ctx, gotReq, gotOpts)
	}
	msgs := []ai.Message{{Role: ai.RoleUser, Content: "hello"}}
	if _, _, err := Summarize(context.Background(), sf, "small", msgs, "", "sum-cap", "", 16384); err != nil {
		t.Fatal(err)
	}
	if req.System != SummarizationSystemPrompt {
		t.Fatalf("system = %q", req.System)
	}
	if len(req.Messages) != 1 || len(req.Tools) != 0 {
		t.Fatalf("messages=%d tools=%d", len(req.Messages), len(req.Tools))
	}
	if !strings.Contains(req.Messages[0].Content, "<conversation>\n[User]: hello\n</conversation>") {
		t.Fatalf("user = %q", req.Messages[0].Content)
	}
	if opts.CacheRetention != "none" {
		t.Fatalf("cacheRetention = %q", opts.CacheRetention)
	}
	if opts.MaxTokens != 4096 {
		t.Fatalf("maxTokens = %d, want model cap 4096", opts.MaxTokens)
	}

	if _, _, err := Summarize(context.Background(), sf, "missing", msgs, "", "sum-cap", "", 16384); err != nil {
		t.Fatal(err)
	}
	if opts.MaxTokens != 13107 {
		t.Fatalf("maxTokens = %d, want floor(0.8*16384)=13107", opts.MaxTokens)
	}
}

func TestSummarizeStopLengthIsFailure(t *testing.T) {
	sf := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopLength,
			Content:    []*ai.Content{{Type: ai.KindText, Text: "partial summary"}},
		}), nil
	}
	text, _, err := Summarize(context.Background(), sf, "test", []ai.Message{{Role: ai.RoleUser, Content: "hello"}}, "", "", "", 0)
	if text != "" {
		t.Fatalf("text = %q, want empty", text)
	}
	if err == nil || err.Error() != "Summarization failed: generation hit the token cap and the summary is incomplete" {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateBranchSummarySerializesToolResults(t *testing.T) {
	var req ai.Context
	var opts ai.Options
	sf := func(ctx context.Context, gotReq ai.Context, gotOpts ai.Options) (*ai.EventStream, error) {
		req = gotReq
		opts = gotOpts
		return ai.ScriptedStreamFn("## Goal\nExplore.", 0)(ctx, gotReq, gotOpts)
	}
	msgs := []ai.Message{
		{Role: ai.RoleUser, Content: "run it"},
		assistantTools(toolCall("bash", "script.sh")),
		{Role: ai.RoleToolResult, Content: strings.Repeat("z", toolResultMaxChars+25)},
	}
	if _, _, _, err := GenerateBranchSummary(context.Background(), sf, "test", msgs, BranchSummaryOpts{ReserveTokens: 100}); err != nil {
		t.Fatal(err)
	}
	prompt := req.Messages[0].Content
	if strings.Contains(prompt, "<conversation>") {
		t.Fatalf("branch prompt restored conversation XML:\n%s", prompt)
	}
	if !strings.Contains(prompt, "[User]: run it") || !strings.Contains(prompt, `[Assistant tool calls]: bash(path="script.sh")`) {
		t.Fatalf("prompt = %q", prompt)
	}
	if !strings.Contains(prompt, "[... 25 more characters truncated]") {
		t.Fatalf("prompt missing truncation marker:\n%s", prompt)
	}
	if !strings.HasPrefix(prompt, "# Conversation\n") || !strings.Contains(prompt, "\n\n# Instructions\n") {
		t.Fatalf("prompt boundary = %q", prompt)
	}
	if req.System != SummarizationSystemPrompt {
		t.Fatalf("system = %q", req.System)
	}
	if opts.CacheRetention != "none" || opts.MaxTokens != 80 {
		t.Fatalf("opts max=%d cache=%q", opts.MaxTokens, opts.CacheRetention)
	}
}

func TestGenerateBranchSummaryStopLengthIsFailure(t *testing.T) {
	sf := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopLength,
			Content:    []*ai.Content{{Type: ai.KindText, Text: "partial branch"}},
		}), nil
	}
	text, files, _, err := GenerateBranchSummary(context.Background(), sf, "test", []ai.Message{{Role: ai.RoleUser, Content: "x"}}, BranchSummaryOpts{})
	if text != "" || len(files.ReadFiles) != 0 || len(files.ModifiedFiles) != 0 {
		t.Fatalf("text=%q files=%+v", text, files)
	}
	if err == nil || err.Error() != "Branch summary failed: generation hit the token cap and the summary is incomplete" {
		t.Fatalf("err = %v", err)
	}
}

func TestGenerateBranchSummaryAbort(t *testing.T) {
	sf := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{Role: ai.RoleAssistant, StopReason: ai.StopAborted}), nil
	}
	_, _, _, err := GenerateBranchSummary(context.Background(), sf, "test", []ai.Message{{Role: ai.RoleUser, Content: "x"}}, BranchSummaryOpts{})
	if !errors.Is(err, ErrSummaryAborted) {
		t.Fatalf("err = %v", err)
	}
}

func TestSummarizeReturnsRequestUsage(t *testing.T) {
	want := ai.Usage{
		Input: 9, Output: 4, CacheRead: 2, CacheWrite: 1, TotalTokens: 16,
		Cost: ai.UsageCost{Input: 0.1, Output: 0.2, Total: 0.3},
	}
	sf := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopStop,
			Usage:      want,
			Content:    []*ai.Content{{Type: ai.KindText, Text: "summary text"}},
		}), nil
	}
	text, got, err := Summarize(context.Background(), sf, "test", []ai.Message{{Role: ai.RoleUser, Content: "hello"}}, "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if text != "summary text" || got != want {
		t.Fatalf("text=%q usage=%+v", text, got)
	}

	// ScriptedStreamFn records one output token per word.
	scripted, usage, err := Summarize(context.Background(), ai.ScriptedStreamFn("two words", 0), "test", []ai.Message{{Role: ai.RoleUser, Content: "hello"}}, "", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if scripted != "two words" || usage.Output != 2 || usage.TotalTokens != 2 {
		t.Fatalf("scripted=%q usage=%+v", scripted, usage)
	}
}

func TestCompactReturnsSummarizerUsage(t *testing.T) {
	want := ai.Usage{Input: 20, Output: 6, TotalTokens: 26, Cost: ai.UsageCost{Total: 1.25}}
	sf := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopStop,
			Usage:      want,
			Content:    []*ai.Content{{Type: ai.KindText, Text: "## Goal\nDone."}},
		}), nil
	}
	msgs := makeMessages(30, 4000)
	_, summary, got, err := Compact(context.Background(), sf, "test", msgs, DefaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "Goal") || got != want {
		t.Fatalf("summary=%q usage=%+v", summary, got)
	}
}

func TestGenerateBranchSummaryReturnsRequestUsage(t *testing.T) {
	want := ai.Usage{Input: 15, Output: 3, TotalTokens: 18, Cost: ai.UsageCost{Total: 0.5}}
	sf := func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
		return ai.EmitMessage(ctx, &ai.AssistantMessage{
			Role:       ai.RoleAssistant,
			StopReason: ai.StopStop,
			Usage:      want,
			Content:    []*ai.Content{{Type: ai.KindText, Text: "## Goal\nExplore."}},
		}), nil
	}
	text, _, got, err := GenerateBranchSummary(context.Background(), sf, "test", []ai.Message{{Role: ai.RoleUser, Content: "hello"}}, BranchSummaryOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Explore") || got != want {
		t.Fatalf("text=%q usage=%+v", text, got)
	}
}

func TestGenerateBranchSummaryNoContentHasZeroUsage(t *testing.T) {
	msgs := []ai.Message{{Role: ai.RoleToolResult, Content: "only a tool result"}}
	text, files, got, err := GenerateBranchSummary(context.Background(), ai.ScriptedStreamFn("should not run", 0), "test", msgs, BranchSummaryOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if text != NoContentSummary || got != (ai.Usage{}) || len(files.ReadFiles) != 0 {
		t.Fatalf("text=%q usage=%+v files=%+v", text, got, files)
	}
}
