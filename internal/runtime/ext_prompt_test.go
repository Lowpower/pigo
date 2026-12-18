package runtime

import (
	"strings"
	"testing"
)

func TestExtensionPromptSnippetAndGuidelines(t *testing.T) {
	e := newOverrideEngine(t, nil, extModeSpec("prompt-tools"))
	info, ok := e.toolInfo("listed")
	if !ok || info.PromptSnippet != "  Line one\nline  two  " || len(info.PromptGuidelines) != 4 {
		t.Fatalf("tool info = %+v ok=%v", info, ok)
	}
	sys := e.System
	if !strings.Contains(sys, "- listed: Line one line two\n") {
		t.Fatalf("snippet was not collapsed:\n%s", sys)
	}
	if strings.Contains(sys, "full description of listed") || strings.Contains(sys, "- rules-only:") || strings.Contains(sys, "- blank:") || strings.Contains(sys, "- secret:") {
		t.Fatalf("description or snippet-less tools listed:\n%s", sys)
	}
	if strings.Contains(sys, "Hidden snippet") || strings.Contains(sys, "Hidden rule") {
		t.Fatalf("hidden tool leaked:\n%s", sys)
	}
	rules := between(sys, "<rules>", "</rules>")
	short := strings.Index(rules, "Keep it short")
	second := strings.Index(rules, "Second rule")
	only := strings.Index(rules, "Use the rules-only tool")
	blank := strings.Index(rules, "Mention the blank tool")
	if strings.Count(rules, "Keep it short") != 1 || short < 0 || second < short || only < second || blank < only {
		t.Fatalf("rules = %q", rules)
	}
}

func TestExtensionOverrideReplacesBuiltinPrompt(t *testing.T) {
	e := newOverrideEngine(t, nil, extModeSpec("override-read-prompt"))
	sys := e.System
	if !strings.Contains(sys, "- read: Extension read\n") || !strings.Contains(sys, "Use the extension read") {
		t.Fatalf("extension prompt missing:\n%s", sys)
	}
	if strings.Contains(sys, "Read file contents") || strings.Contains(sys, "Use read to examine files instead of cat or sed.") {
		t.Fatalf("builtin read prompt survived:\n%s", sys)
	}
}

func TestExtensionOverrideWithoutPromptDropsBuiltin(t *testing.T) {
	e := newOverrideEngine(t, nil, extModeSpec("override-read"))
	sys := e.System
	if strings.Contains(sys, "Read file contents") || strings.Contains(sys, "Use read to examine files instead of cat or sed.") || strings.Contains(sys, "- read:") {
		t.Fatalf("builtin read prompt survived:\n%s", sys)
	}
}

func between(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	s = s[i+len(start):]
	j := strings.Index(s, end)
	if j < 0 {
		return s
	}
	return s[:j]
}
