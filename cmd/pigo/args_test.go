package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/version"
)

func clearCatalogEnvs(t *testing.T) {
	t.Helper()
	for _, id := range models.ProviderIDs() {
		spec, ok := models.LookupProvider(id)
		if !ok {
			continue
		}
		for _, name := range spec.Env {
			t.Setenv(name, "")
		}
	}
	t.Setenv("AWS_SECRET_ACCESS_KEY", "")
}

func TestVersionFlag(t *testing.T) {
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs([]string{"--version"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	want := "pigo " + version.Version + "\n"
	if out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

func TestExpandShortFlags(t *testing.T) {
	tests := []struct{ in, want []string }{
		{
			[]string{"-nt", "-ns", "-nc", "-np", "-p", "hi", "--", "-nt"},
			[]string{"--no-tools", "--no-skills", "--no-context-files", "--no-prompt-templates", "-p", "hi", "--", "-nt"},
		},
		{
			[]string{"install", "npm:x", "-na", "-l"},
			[]string{"install", "npm:x", "--no-approve", "-l"},
		},
	}
	for _, tt := range tests {
		if got := expandShortFlags(tt.in); strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Fatalf("got %v want %v", got, tt.want)
		}
	}
}

func TestSplitPromptArgsAtFiles(t *testing.T) {
	msgs, files := splitPromptArgs([]string{"@notes.md", "what is this", "@more.txt"})
	if len(files) != 2 || files[0] != "notes.md" || files[1] != "more.txt" {
		t.Fatalf("files=%v", files)
	}
	if len(msgs) != 1 || msgs[0] != "what is this" {
		t.Fatalf("msgs=%v", msgs)
	}
}

func TestInlineFiles(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(p, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, images, err := inlineFiles(dir, []string{"a.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "<file name=") || !strings.Contains(got, "hello") {
		t.Fatalf("%s", got)
	}
	if len(images) != 0 {
		t.Fatalf("images = %+v", images)
	}
}

func TestInlineFilesImageTextEmptyAndBinary(t *testing.T) {
	dir := t.TempDir()
	pngPath := filepath.Join(dir, "t.png")
	pngBytes := onePixelPNG(t)
	if err := os.WriteFile(pngPath, pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	textPath := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(textPath, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	emptyPath := filepath.Join(dir, "empty.txt")
	if err := os.WriteFile(emptyPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	bmpPath := filepath.Join(dir, "t.bmp")
	if err := os.WriteFile(bmpPath, []byte{'B', 'M', 0, 1}, 0o644); err != nil {
		t.Fatal(err)
	}

	got, images, err := inlineFiles(dir, []string{"t.png", "a.txt", "empty.txt", "t.bmp"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "t.png") || strings.Contains(got, "t.bmp") || strings.Contains(got, "empty.txt") {
		t.Fatalf("non-text leaked into prompt: %s", got)
	}
	if !strings.Contains(got, "<file name=") || !strings.Contains(got, "hello") {
		t.Fatalf("text = %s", got)
	}
	if len(images) != 2 {
		t.Fatalf("images = %+v", images)
	}
	if images[0].Type != "image" || images[0].MimeType != "image/png" || images[0].Data != base64.StdEncoding.EncodeToString(pngBytes) {
		t.Fatalf("png = %+v", images[0])
	}
	if images[1].Type != "image" || images[1].MimeType != "image/bmp" {
		t.Fatalf("bmp = %+v", images[1])
	}

	binPath := filepath.Join(dir, "blob.bin")
	if err := os.WriteFile(binPath, []byte{'B', 0, 'Z'}, 0o644); err != nil {
		t.Fatal(err)
	}
	got, images, err = inlineFiles(dir, []string{"blob.bin"})
	if err == nil || !strings.Contains(err.Error(), "binary file not supported") {
		t.Fatalf("err = %v", err)
	}
	if got != "" || len(images) != 0 || strings.Contains(got, "BZ") {
		t.Fatalf("binary leaked: %q %+v", got, images)
	}
}

func TestInlineFilesKeepsNonUTF8Text(t *testing.T) {
	dir := t.TempDir()
	body := []byte{0xd6, 0xd0, 'A'}
	if err := os.WriteFile(filepath.Join(dir, "g.txt"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	got, images, err := inlineFiles(dir, []string{"g.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, string(body)) || len(images) != 0 {
		t.Fatalf("got %q images %+v", got, images)
	}
}

func TestRejectRPCAtFiles(t *testing.T) {
	if err := rejectRPCAtFiles("rpc", []string{"a.png"}); err == nil || !strings.Contains(err.Error(), "not supported in RPC mode") {
		t.Fatalf("err = %v", err)
	}
	if err := rejectRPCAtFiles("RPC", []string{"a.png"}); err == nil {
		t.Fatal("expected case-insensitive rejection")
	}
	if err := rejectRPCAtFiles("text", []string{"a.png"}); err != nil {
		t.Fatal(err)
	}
	if err := rejectRPCAtFiles("rpc", nil); err != nil {
		t.Fatal(err)
	}
}

func TestPrintPromptsIncludesImageOnly(t *testing.T) {
	got := printPrompts("", []string{"next"}, true)
	if len(got) != 2 || got[0] != "" || got[1] != "next" {
		t.Fatalf("%q", got)
	}
	imgs := []ai.ImageContent{{Type: "image"}}
	if attached := promptImagesFor(0, imgs); len(attached) != 1 {
		t.Fatalf("first = %+v", attached)
	}
	if attached := promptImagesFor(1, imgs); attached != nil {
		t.Fatalf("later = %+v", attached)
	}
	if only := printPrompts("hi", nil, false); len(only) != 1 || only[0] != "hi" {
		t.Fatalf("%q", only)
	}
}

func onePixelPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestRootHelpDocumentsFlags(t *testing.T) {
	cmd := newRootCmd()
	cmd.SetArgs([]string{"--help"})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	_ = cmd.Execute()
	s := out.String()
	for _, want := range []string{
		"--approve", "--no-approve", "--tui-mode", "--no-sandbox",
		"--theme", "--no-themes", "--use-theme",
		"--session-dir", "--verbose", "PIGO_TELEMETRY", "PIGO_TELEMETRY_JSONL",
		"OTEL_EXPORTER_OTLP_ENDPOINT", "PIGO_CODING_AGENT_SESSION_DIR",
		"server", "client",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("help missing %s:\n%s", want, s)
		}
	}
	for _, drop := range []string{"PI_EXPERIMENTAL", "PI_TELEMETRY"} {
		if strings.Contains(s, drop) {
			t.Fatalf("help still mentions %s:\n%s", drop, s)
		}
	}
}

func TestListModelsFiltersByAuth(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    []string
		notWant []string
	}{
		{"openai", map[string]string{"OPENAI_API_KEY": "sk-test"}, []string{"openai/gpt-4o"}, []string{"anthropic/"}},
		{"groq", map[string]string{"GROQ_API_KEY": "g"}, []string{"groq/", "openai-completions"}, []string{"openai/gpt-4o"}},
		{"none", nil, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearCatalogEnvs(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			cmd := newRootCmd()
			var out bytes.Buffer
			cmd.SetOut(&out)
			cmd.SetArgs([]string{"--list-models", "--offline", "--config-dir", t.TempDir()})
			if err := cmd.Execute(); err != nil {
				t.Fatal(err)
			}
			s := out.String()
			for _, w := range tt.want {
				if !strings.Contains(s, w) {
					t.Fatalf("missing %q: %s", w, s)
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(s, w) {
					t.Fatalf("unauthenticated %q leaked: %s", w, s)
				}
			}
			if tt.want == nil && strings.TrimSpace(s) != "" {
				t.Fatalf("want empty list, got %q", s)
			}
		})
	}
}

func TestListModelsIncludesModelsJSONCustomProvider(t *testing.T) {
	clearCatalogEnvs(t)
	dir := t.TempDir()
	t.Cleanup(func() {
		auth.UnregisterProvider("co-list")
		models.ClearOverlays()
		models.UnregisterProvider("co-list")
	})
	body := `{
  "providers": {
    "co-list": {
      "baseUrl": "https://example.invalid/v1",
      "api": "openai-completions",
      "apiKey": "sk-test",
      "models": [{"id": "GLM-5.3", "name": "GLM-5.3"}]
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--list-models", "--offline", "--config-dir", dir})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	if !strings.Contains(s, "co-list/GLM-5.3") {
		t.Fatalf("missing custom provider: %s", s)
	}
	if !strings.Contains(s, "openai-completions") {
		t.Fatalf("missing api: %s", s)
	}
}

func TestListModelsSearchesLabelAndSortsByRank(t *testing.T) {
	clearCatalogEnvs(t)
	dir := t.TempDir()
	t.Cleanup(func() {
		auth.UnregisterProvider("rank-list")
		models.ClearOverlays()
		models.UnregisterProvider("rank-list")
	})
	body := `{
  "providers": {
    "rank-list": {
      "baseUrl": "https://example.invalid/v1",
      "api": "openai-completions",
      "apiKey": "sk-test",
      "models": [
        {"id": "qwen-draft", "rank": 3, "label": "hf cache"},
        {"id": "qwen-preset", "rank": 0, "label": "preset"}
      ]
    }
  }
}`
	if err := os.WriteFile(filepath.Join(dir, "models.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := newRootCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--list-models", "--offline", "--config-dir", dir})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	preset := strings.Index(s, "rank-list/qwen-preset")
	draft := strings.Index(s, "rank-list/qwen-draft")
	if preset < 0 || draft < 0 || preset > draft {
		t.Fatalf("rank order =\n%s", s)
	}
	if !strings.Contains(s, "rank-list/qwen-preset\topenai-completions") {
		t.Fatalf("tsv format changed:\n%s", s)
	}

	cmd = newRootCmd()
	out.Reset()
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"--list-models", "--list-models-query", "hf cache", "--offline", "--config-dir", dir})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	s = out.String()
	if !strings.Contains(s, "rank-list/qwen-draft") {
		t.Fatalf("label query missed draft:\n%s", s)
	}
	if strings.Contains(s, "rank-list/qwen-preset") {
		t.Fatalf("label query kept preset:\n%s", s)
	}
}

func TestResolvePromptInputFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "extra.md")
	if err := os.WriteFile(p, []byte("from-file"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := resolvePromptInput(p); got != "from-file" {
		t.Fatalf("got %q", got)
	}
	if got := resolvePromptInput("literal text"); got != "literal text" {
		t.Fatalf("literal %q", got)
	}
}

func TestBuildInitialMessageJoinsStdin(t *testing.T) {
	got, rest := buildInitialMessage("stdin-bit", "file-bit", []string{"one", "two"})
	if got != "stdin-bitfile-bitone" {
		t.Fatalf("initial=%q", got)
	}
	if len(rest) != 1 || rest[0] != "two" {
		t.Fatalf("rest=%v", rest)
	}
}

func TestResolveSessionDirOrder(t *testing.T) {
	t.Setenv("PIGO_CODING_AGENT_SESSION_DIR", "/from-env")
	if got := resolveSessionDir("/flag", "/from-settings", ""); got != "/flag" {
		t.Fatalf("flag should win, got %q", got)
	}
	if got := resolveSessionDir("", "/from-settings", ""); got != "/from-settings" {
		t.Fatalf("settings=%q", got)
	}
	if got := resolveSessionDir("", "", ""); got != "/from-env" {
		t.Fatalf("env=%q", got)
	}
}

func TestInvalidThinkingWarns(t *testing.T) {
	clearCatalogEnvs(t)
	cmd := newRootCmd()
	var out, errBuf bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errBuf)
	cmd.SetArgs([]string{"--thinking", "nope", "--list-models", "--offline", "--config-dir", t.TempDir()})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(errBuf.String(), "Invalid thinking level") {
		t.Fatalf("stderr=%q stdout=%q", errBuf.String(), out.String())
	}
}
