package models

import (
	"strings"
	"testing"
)

func cliResolveCatalog() []Model {
	return []Model{
		{Provider: "zz-a", ID: "gpt-x"},
		{Provider: "zz-b", ID: "gpt-x"},
		{Provider: "zz-named", ID: "other"},
		{Provider: "zz-gate", ID: "zz-named/opus-x"},
		{Provider: "zz-gate2", ID: "zz-named/opus-x"},
		{Provider: "zz-only", ID: "solo"},
	}
}

func TestResolveCLIModelPrefersAuthenticatedProvider(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "gpt-x",
		Authenticated: []string{"zz-b"},
		Models:        cliResolveCatalog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-b" || got.Model.ID != "gpt-x" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelAmbiguousWhenSeveralAuthenticated(t *testing.T) {
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:          "gpt-x",
		Authenticated: []string{"zz-a", "zz-b"},
		Models:        cliResolveCatalog(),
	})
	if err == nil {
		t.Fatal("expected ambiguity")
	}
	want := `Model "gpt-x" is ambiguous across providers: zz-a/gpt-x, zz-b/gpt-x. More than one matching provider is authenticated. Use --provider or provider/model.`
	if err.Error() != want {
		t.Fatalf("error = %q", err.Error())
	}
}

func TestResolveCLIModelAmbiguousWhenNoneAuthenticated(t *testing.T) {
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:   "gpt-x",
		Models: cliResolveCatalog(),
	})
	if err == nil || !strings.Contains(err.Error(), "No matching provider is authenticated.") {
		t.Fatalf("error = %v", err)
	}
	if !strings.Contains(err.Error(), "zz-a/gpt-x") || !strings.Contains(err.Error(), "zz-b/gpt-x") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveCLIModelInlineAPIKeyDoesNotBreakTies(t *testing.T) {
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:          "gpt-x",
		Authenticated: []string{"zz-b"},
		InlineAPIKey:  true,
		Models:        cliResolveCatalog(),
	})
	if err == nil || !strings.Contains(err.Error(), "--api-key does not choose a provider.") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveCLIModelUniqueWithoutCredentials(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:   "solo",
		Models: cliResolveCatalog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-only" || got.Model.ID != "solo" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFullIDFallsBackToAuthenticatedProvider(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "zz-named/opus-x",
		Authenticated: []string{"zz-gate2"},
		Models:        cliResolveCatalog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-gate2" || got.Model.ID != "zz-named/opus-x" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelNamedProviderWinsWhenUsable(t *testing.T) {
	list := append(cliResolveCatalog(), Model{Provider: "zz-named", ID: "opus-x"})
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "zz-named/opus-x",
		Authenticated: []string{"zz-named", "zz-gate", "zz-gate2"},
		Models:        list,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-named" || got.Model.ID != "opus-x" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelUnusableNamedYieldsToSoleUsableRaw(t *testing.T) {
	list := append(cliResolveCatalog(), Model{Provider: "zz-named", ID: "opus-x"})
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "zz-named/opus-x",
		Authenticated: []string{"zz-gate"},
		Models:        list,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-gate" || got.Model.ID != "zz-named/opus-x" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelInlineKeyKeepsNamedProvider(t *testing.T) {
	list := append(cliResolveCatalog(), Model{Provider: "zz-named", ID: "opus-x"})
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "zz-named/opus-x",
		Authenticated: []string{"zz-gate"},
		InlineAPIKey:  true,
		Models:        list,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-named" || got.Model.ID != "opus-x" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelProviderConstraintIgnoresOtherProviders(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "gpt-x",
		Provider:      "zz-a",
		Authenticated: []string{"zz-b"},
		Models:        cliResolveCatalog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-a" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelMissingWithoutProviderErrors(t *testing.T) {
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:   "not-in-catalog",
		Models: cliResolveCatalog(),
	})
	want := `Model "not-in-catalog" not found. Use --list-models to see available models.`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v", err)
	}
}

func TestAmbiguousExactPatterns(t *testing.T) {
	list := cliResolveCatalog()
	got := AmbiguousExactPatterns([]string{"gpt-x", "gpt-x:high", "solo", "zz-*", "zz-a/gpt-x"}, list)
	if len(got) != 2 {
		t.Fatalf("%v", got)
	}
	if got[0] != `Pattern "gpt-x" matches several providers: zz-a, zz-b. Use provider/id to choose one.` {
		t.Fatalf("bare = %q", got[0])
	}
	if got[1] != `Pattern "gpt-x:high" matches several providers: zz-a, zz-b. Use provider/id to choose one.` {
		t.Fatalf("thinking = %q", got[1])
	}
}

func TestAmbiguousExactPatternsIgnoresSubstringExtras(t *testing.T) {
	list := []Model{
		{Provider: "openai", ID: "gpt-4o"},
		{Provider: "openai", ID: "gpt-4o-mini"},
		{Provider: "openrouter", ID: "openai/gpt-4o"},
	}
	if got := AmbiguousExactPatterns([]string{"gpt-4o"}, list); len(got) != 0 {
		t.Fatalf("substring should not warn: %v", got)
	}
}

func TestResolveCLIModelThinkingSuffixAndCase(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "GPT-X:high",
		Authenticated: []string{"zz-b"},
		Models:        cliResolveCatalog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "zz-b" || got.Model.ID != "gpt-x" || got.Thinking != "high" {
		t.Fatalf("%+v", got)
	}
}

func sonnetCatalog() []Model {
	return []Model{
		{Provider: "anthropic", ID: "claude-sonnet-4-5", Name: "Claude Sonnet 4.5"},
		{Provider: "anthropic", ID: "claude-sonnet-4-5-20250929", Name: "Claude Sonnet 4.5"},
		{Provider: "anthropic", ID: "claude-sonnet-4-6", Name: "Claude Sonnet 4.6"},
	}
}

func TestResolveCLIModelFuzzySonnetPicksHighestAlias(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{Text: "sonnet", Models: sonnetCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "anthropic" || got.Model.ID != "claude-sonnet-4-6" || got.Thinking != "" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyPrefersAliasOverDated(t *testing.T) {
	list := []Model{
		{Provider: "anthropic", ID: "claude-sonnet-4-5-20250929"},
		{Provider: "anthropic", ID: "claude-sonnet-4-5"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "SONNET", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "claude-sonnet-4-5" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyDatedWhenNoAlias(t *testing.T) {
	list := []Model{
		{Provider: "anthropic", ID: "claude-sonnet-4-5-20240101"},
		{Provider: "anthropic", ID: "claude-sonnet-4-5-20250929"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "sonnet", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "claude-sonnet-4-5-20250929" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyMatchesName(t *testing.T) {
	list := []Model{{Provider: "anthropic", ID: "abc", Name: "Claude Sonnet"}}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "sonnet", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "abc" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelExactBeatsFuzzy(t *testing.T) {
	list := []Model{
		{Provider: "anthropic", ID: "sonnet"},
		{Provider: "anthropic", ID: "zzz-sonnet"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "sonnet", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "sonnet" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyAmbiguousSameWinningID(t *testing.T) {
	list := []Model{
		{Provider: "zz-a", ID: "aaa-sonnet"},
		{Provider: "zz-a", ID: "shared-sonnet"},
		{Provider: "zz-b", ID: "bbb-sonnet"},
		{Provider: "zz-b", ID: "shared-sonnet"},
	}
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:          "sonnet",
		Authenticated: []string{"zz-a", "zz-b"},
		Models:        list,
	})
	want := `Model "sonnet" is ambiguous across providers: zz-a/shared-sonnet, zz-b/shared-sonnet. More than one matching provider is authenticated. Use --provider or provider/model.`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveCLIModelFuzzyInlineKeyDoesNotBreakTies(t *testing.T) {
	list := []Model{
		{Provider: "zz-a", ID: "shared-sonnet"},
		{Provider: "zz-b", ID: "shared-sonnet"},
	}
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:          "sonnet",
		Authenticated: []string{"zz-b"},
		InlineAPIKey:  true,
		Models:        list,
	})
	if err == nil || !strings.Contains(err.Error(), "--api-key does not choose a provider.") {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveCLIModelFuzzyUniqueWinnerWithoutCredentials(t *testing.T) {
	list := []Model{
		{Provider: "anthropic", ID: "z-sonnet"},
		{Provider: "openrouter", ID: "a-sonnet"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "sonnet", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "anthropic" || got.Model.ID != "z-sonnet" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyCredentialsNarrowProviders(t *testing.T) {
	list := []Model{
		{Provider: "anthropic", ID: "z-sonnet"},
		{Provider: "openrouter", ID: "a-sonnet"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:          "sonnet",
		Authenticated: []string{"openrouter"},
		Models:        list,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "openrouter" || got.Model.ID != "a-sonnet" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelLiteralIDBeatsFuzzy(t *testing.T) {
	list := []Model{
		{Provider: "openrouter", ID: "openrouter/free"},
		{Provider: "openrouter", ID: "free-ultra"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "openrouter/free", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "openrouter/free" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelProviderPrefixFuzzyStaysOnProvider(t *testing.T) {
	list := []Model{
		{Provider: "anthropic", ID: "claude-sonnet-4-5"},
		{Provider: "other", ID: "zzz-sonnet"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "anthropic/sonnet", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.Provider != "anthropic" || got.Model.ID != "claude-sonnet-4-5" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelUnknownProvider(t *testing.T) {
	_, err := ResolveCLIModel(CLIModelRequest{
		Text:     "sonnet",
		Provider: "nope",
		Models:   sonnetCatalog(),
	})
	want := `Unknown provider "nope". Use --list-models to see available providers/models.`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveCLIModelCustomTargetKeepsThinkingSuffix(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{
		Text:   "anthropic/custom:high",
		Models: sonnetCatalog(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Found || got.Custom == nil {
		t.Fatalf("%+v", got)
	}
	if got.Custom.Provider != "anthropic" || got.Custom.ModelID != "custom" || got.Custom.ModelText != "custom:high" || got.Custom.Thinking != "high" {
		t.Fatalf("%+v", got.Custom)
	}
}

func TestResolveCLIModelLiteralColonIDIsNotThinking(t *testing.T) {
	list := []Model{{Provider: "qwen", ID: "coder:high"}}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "coder:high", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "coder:high" || got.Thinking != "" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyThinkingSuffix(t *testing.T) {
	got, err := ResolveCLIModel(CLIModelRequest{Text: "sonnet:HIGH", Models: sonnetCatalog()})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "claude-sonnet-4-6" || got.Thinking != "high" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyPrefersLowerRank(t *testing.T) {
	list := []Model{
		{Provider: "llama.cpp", ID: "qwen3.8-draft", Rank: 3, Label: "hf cache · draft for qwen3.8"},
		{Provider: "llama.cpp", ID: "qwen3.8", Rank: 0, Label: "preset"},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "qwen3.8", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "qwen3.8" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelExactIDBeatsLowerRankFuzzy(t *testing.T) {
	list := []Model{
		{Provider: "llama.cpp", ID: "qwen3.8", Rank: 3},
		{Provider: "llama.cpp", ID: "qwen3.8-draft", Rank: 0},
	}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "qwen3.8", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "qwen3.8" {
		t.Fatalf("%+v", got)
	}
}

func TestResolveCLIModelFuzzyIgnoresLabelText(t *testing.T) {
	list := []Model{{Provider: "llama.cpp", ID: "abc", Label: "hf cache"}}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "hf cache", Models: list})
	if err == nil && got.Found {
		t.Fatalf("label should not fuzzy-match --model: %+v", got)
	}
}

func TestResolveCLIModelColonStaysInID(t *testing.T) {
	list := []Model{{Provider: "qwen", ID: "qwen3-coder:exacto"}}
	got, err := ResolveCLIModel(CLIModelRequest{Text: "qwen3-coder:exacto", Models: list})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Found || got.Model.ID != "qwen3-coder:exacto" || got.Thinking != "" {
		t.Fatalf("%+v", got)
	}
}
