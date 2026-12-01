package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/models"
)

func registerIssue350Provider(t *testing.T, id, modelID, env, key string) {
	t.Helper()
	models.RegisterProvider(models.ProviderSpec{
		ID:         id,
		Env:        []string{env},
		DefaultAPI: "openai-completions",
		Models:     []models.Model{{ID: modelID}},
	})
	auth.RegisterProvider(auth.Provider{
		ID:     id,
		APIKey: &auth.APIKeyHandler{Env: []string{env}},
	})
	t.Setenv(env, key)
	t.Cleanup(func() {
		models.UnregisterProvider(id)
		auth.UnregisterProvider(id)
		auth.ClearProcessAPIKey(id)
	})
}

func TestProviderRequiresModel(t *testing.T) {
	cmd := newRootCmd()
	var stderr bytes.Buffer
	cmd.SetOut(&bytes.Buffer{})
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--provider", "openai"})
	err := cmd.Execute()
	if err == nil {
		t.Fatal("expected non-zero exit")
	}
	if !strings.Contains(err.Error(), "--provider requires --model (for example: --provider openai --model <model>)") {
		t.Fatalf("error = %q", err.Error())
	}
	if !strings.Contains(stderr.String(), "--provider openai --model <model>") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestCLIModelPrefersAuthenticatedProvider(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue350Provider(t, "zz-issue350-a", "gpt-x", "PIGO_ISSUE350_A", "")
	registerIssue350Provider(t, "zz-issue350-b", "gpt-x", "PIGO_ISSUE350_B", "sk-b")
	out, errOut, err := runModelPrint(t, "--model", "gpt-x")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, errOut)
	}
	if !strings.Contains(out, "provider=zz-issue350-b model=gpt-x ") {
		t.Fatalf("out=%q stderr=%s", out, errOut)
	}
}

func TestCLIModelAmbiguousListsProviders(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue350Provider(t, "zz-issue350-a", "gpt-x", "PIGO_ISSUE350_A", "sk-a")
	registerIssue350Provider(t, "zz-issue350-b", "gpt-x", "PIGO_ISSUE350_B", "sk-b")
	_, stderr, err := runModelPrint(t, "--model", "gpt-x")
	if err == nil {
		t.Fatal("expected ambiguity")
	}
	for _, id := range []string{"zz-issue350-a/gpt-x", "zz-issue350-b/gpt-x"} {
		if !strings.Contains(err.Error(), id) || !strings.Contains(stderr, id) {
			t.Fatalf("err=%v stderr=%s", err, stderr)
		}
	}
}

func TestCLIModelFullIDUsesAuthenticatedProvider(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue350Provider(t, "zz-issue350-named", "other", "PIGO_ISSUE350_NAMED", "")
	registerIssue350Provider(t, "zz-issue350-gate", "zz-issue350-named/opus-x", "PIGO_ISSUE350_GATE", "")
	registerIssue350Provider(t, "zz-issue350-gate2", "zz-issue350-named/opus-x", "PIGO_ISSUE350_GATE2", "sk-g2")
	out, errOut, err := runModelPrint(t, "--model", "zz-issue350-named/opus-x")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, errOut)
	}
	if !strings.Contains(out, "provider=zz-issue350-gate2 model=zz-issue350-named/opus-x ") {
		t.Fatalf("out=%q stderr=%s", out, errOut)
	}
}

func TestProviderWithModelStaysOnThatProvider(t *testing.T) {
	clearCatalogEnvs(t)
	out, stderr, err := runModelPrint(t, "--provider", "openai", "--model", "gpt-4o")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
	if !strings.Contains(out, "provider=openai model=gpt-4o ") {
		t.Fatalf("out=%q stderr=%s", out, stderr)
	}
}

func TestCLIModelsWarnsDuplicateExactID(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue350Provider(t, "zz-issue350-a", "gpt-x", "PIGO_ISSUE350_A", "sk-a")
	registerIssue350Provider(t, "zz-issue350-b", "gpt-x", "PIGO_ISSUE350_B", "sk-b")
	_, stderr, err := runModelPrint(t, "--models", "gpt-x")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
	want := `Warning: Pattern "gpt-x" matches several providers: zz-issue350-a, zz-issue350-b. Use provider/id to choose one.`
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr=%s", stderr)
	}
}

func registerIssue505Provider(t *testing.T, id, env, key string, modelIDs ...string) {
	t.Helper()
	modelsList := make([]models.Model, 0, len(modelIDs))
	for _, modelID := range modelIDs {
		modelsList = append(modelsList, models.Model{ID: modelID})
	}
	models.RegisterProvider(models.ProviderSpec{
		ID:         id,
		Env:        []string{env},
		DefaultAPI: "openai-completions",
		Models:     modelsList,
	})
	auth.RegisterProvider(auth.Provider{
		ID:     id,
		APIKey: &auth.APIKeyHandler{Env: []string{env}},
	})
	t.Setenv(env, key)
	t.Cleanup(func() {
		models.UnregisterProvider(id)
		auth.UnregisterProvider(id)
		auth.ClearProcessAPIKey(id)
	})
}

func TestCLIModelFuzzyPicksHighestAlias(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue505Provider(t, "zz-issue505", "PIGO_ISSUE505", "sk",
		"zz-issue505-sonnet-z-20200101",
		"zz-issue505-sonnet",
		"zz-issue505-sonnet-z",
	)
	out, stderr, err := runModelPrint(t, "--model", "issue505-sonnet")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
	if !strings.Contains(out, "provider=zz-issue505 model=zz-issue505-sonnet-z ") {
		t.Fatalf("out=%q stderr=%s", out, stderr)
	}
}

func TestCLIModelFuzzyAmbiguousSameID(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue505Provider(t, "zz-issue505-a", "PIGO_ISSUE505_A", "sk-a", "zz-issue505-shared", "zz-issue505-aaa")
	registerIssue505Provider(t, "zz-issue505-b", "PIGO_ISSUE505_B", "sk-b", "zz-issue505-shared", "zz-issue505-bbb")
	_, stderr, err := runModelPrint(t, "--model", "zz-issue505")
	if err == nil {
		t.Fatal("expected ambiguity")
	}
	want := `Model "zz-issue505" is ambiguous across providers: zz-issue505-a/zz-issue505-shared, zz-issue505-b/zz-issue505-shared. More than one matching provider is authenticated. Use --provider or provider/model.`
	if err.Error() != want || !strings.Contains(stderr, want) {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
}

func TestCLIModelCustomIDWarns(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue505Provider(t, "zz-issue505", "PIGO_ISSUE505", "sk", "known")
	out, stderr, err := runModelPrint(t, "--provider", "zz-issue505", "--model", "custom-id")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
	if !strings.Contains(out, "provider=zz-issue505 model=custom-id ") {
		t.Fatalf("out=%q stderr=%s", out, stderr)
	}
	want := `Warning: Model "custom-id" not found for provider "zz-issue505". Using custom model id.`
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr=%s", stderr)
	}
}

func TestCLIModelUnknownProvider(t *testing.T) {
	clearCatalogEnvs(t)
	_, stderr, err := runModelPrint(t, "--provider", "nope-issue505", "--model", "x")
	if err == nil {
		t.Fatal("expected unknown provider")
	}
	want := `Unknown provider "nope-issue505". Use --list-models to see available providers/models.`
	if err.Error() != want || !strings.Contains(stderr, want) {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
}

func TestCLIModelMissingWithoutProvider(t *testing.T) {
	clearCatalogEnvs(t)
	_, stderr, err := runModelPrint(t, "--model", "zz-issue505-missing-completely")
	if err == nil {
		t.Fatal("expected model not found")
	}
	want := `Model "zz-issue505-missing-completely" not found. Use --list-models to see available models.`
	if err.Error() != want || !strings.Contains(stderr, want) {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
}

func TestCLIModelCustomSuffixBecomesThinking(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue505Provider(t, "zz-issue505", "PIGO_ISSUE505", "sk", "known")
	out, stderr, err := runModelPrint(t, "--model", "zz-issue505/custom:high")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
	if !strings.Contains(out, "provider=zz-issue505 model=custom ") {
		t.Fatalf("out=%q stderr=%s", out, stderr)
	}
	want := `Warning: Model "custom" not found for provider "zz-issue505". Using custom model id.`
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr=%s", stderr)
	}
}

func TestCLIModelThinkingFlagKeepsSuffixOnCustomID(t *testing.T) {
	clearCatalogEnvs(t)
	registerIssue505Provider(t, "zz-issue505", "PIGO_ISSUE505", "sk", "known")
	out, stderr, err := runModelPrint(t, "--thinking", "low", "--model", "zz-issue505/custom:high")
	if err != nil {
		t.Fatalf("err=%v stderr=%s", err, stderr)
	}
	if !strings.Contains(out, "provider=zz-issue505 model=custom:high ") {
		t.Fatalf("out=%q stderr=%s", out, stderr)
	}
	want := `Warning: Model "custom:high" not found for provider "zz-issue505". Using custom model id.`
	if !strings.Contains(stderr, want) {
		t.Fatalf("stderr=%s", stderr)
	}
}

func runModelPrint(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	cmd := newRootCmd()
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	base := []string{
		"--print",
		"--offline",
		"--no-session",
		"--no-extensions",
		"--no-skills",
		"--no-tools",
		"--no-context-files",
		"--no-prompt-templates",
		"--no-themes",
		"--config-dir", t.TempDir(),
	}
	cmd.SetArgs(append(base, args...))
	err = cmd.Execute()
	return out.String(), errOut.String(), err
}
