package tui

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/runtime"
	"github.com/Lowpower/pigo/internal/slash"
)

func TestFormatDebugLog(t *testing.T) {
	when := time.Date(2026, 12, 11, 3, 4, 5, 123000000, time.UTC)
	lines := []string{"hi", "\x1b[31m红\x1b[0m"}
	msgs := []ai.Message{{
		Role:    ai.RoleUser,
		Content: "hello <world>",
		Images:  []ai.ImageContent{{Type: "image", Data: "abcd", MimeType: "image/png"}},
	}}
	got := formatDebugLog(when, 80, 24, lines, msgs)
	wantHead := "Debug output at 2026-12-11T03:04:05.123Z\nTerminal: 80x24\nTotal lines: 2\n\n=== All rendered lines with visible widths ===\n"
	if !strings.HasPrefix(got, wantHead) {
		t.Fatalf("head:\n%s", got)
	}
	local := when.In(time.FixedZone("CST", 8*3600))
	if shifted := formatDebugLog(local, 80, 24, lines, msgs); !strings.HasPrefix(shifted, wantHead) {
		t.Fatalf("local time was not written as UTC:\n%s", shifted)
	}
	if !strings.Contains(got, "[0] (w=2) \"hi\"\n") {
		t.Fatalf("plain line missing:\n%s", got)
	}
	if !strings.Contains(got, "[1] (w=2) \"\\u001b[31m红\\u001b[0m\"\n") {
		t.Fatalf("json escape missing:\n%s", got)
	}
	if strings.Contains(got, "\\u003c") {
		t.Fatalf("html escaped:\n%s", got)
	}
	msg := "=== Agent messages (JSONL) ===\n{\"role\":\"user\",\"content\":\"hello <world>\",\"images\":[{\"type\":\"image\",\"data\":\"abcd\",\"mimeType\":\"image/png\"}]}\n"
	if !strings.Contains(got, msg) {
		t.Fatalf("messages:\n%s", got)
	}
	if !strings.HasSuffix(got, msg+"\n") {
		t.Fatalf("missing trailing blank line:\n%q", got)
	}
}

func TestDebugCommandWritesAndShowsPath(t *testing.T) {
	dir := t.TempDir()
	m := New(testCfg())
	m.width = 40
	m.height = 6
	m.altScreen = true
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: dir}}
	m.appendMeta("debug-top-marker")
	for i := 0; i < 20; i++ {
		m.appendMeta("debug-fill")
	}
	m.appendMeta("debug-bottom-marker")
	m.history = []ai.Message{{Role: ai.RoleUser, Content: "hello <world>"}}
	m.editor.SetValue("/debug")

	next, _ := m.submit()
	got := next.(Model)
	if got.editor.Value() != "" {
		t.Fatalf("editor = %q", got.editor.Value())
	}
	path := filepath.Join(dir, "pigo-debug.log")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if !regexp.MustCompile(`(?m)^Debug output at \d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}Z$`).MatchString(text) {
		t.Fatalf("timestamp:\n%s", text)
	}
	if !strings.Contains(text, "Terminal: 40x6\n") {
		t.Fatalf("size:\n%s", text)
	}
	if !strings.Contains(text, "debug-top-marker") || !strings.Contains(text, "debug-bottom-marker") {
		t.Fatalf("markers missing:\n%s", text)
	}
	if strings.Contains(text, "Debug log written") {
		t.Fatalf("notice leaked into the log:\n%s", text)
	}
	if strings.Contains(got.View(), "debug-top-marker") {
		t.Fatal("clipped view still shows the top marker")
	}
	last := got.transcript[len(got.transcript)-1].raw
	if last != "✓ Debug log written\n"+path {
		t.Fatalf("notice = %q", last)
	}

	if err := os.WriteFile(path, []byte("STALE"), 0o644); err != nil {
		t.Fatal(err)
	}
	got.editor.SetValue("/debug")
	_, _ = got.submit()
	b, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "STALE") || !strings.HasPrefix(string(b), "Debug output at ") {
		t.Fatalf("overwrite failed:\n%s", b)
	}
}

func TestDebugCommandIgnoresArguments(t *testing.T) {
	dir := t.TempDir()
	m := New(testCfg())
	m.engine = &runtime.Engine{Opts: runtime.Options{AgentDir: dir}}
	m.editor.SetValue("/debug extra")
	next, _ := m.submit()
	got := next.(Model)
	if _, err := os.Stat(filepath.Join(dir, "pigo-debug.log")); !os.IsNotExist(err) {
		t.Fatalf("log exists, stat err=%v", err)
	}
	if len(got.transcript) == 0 || !strings.Contains(got.transcript[len(got.transcript)-1].raw, "not implemented") {
		t.Fatalf("transcript = %+v", got.transcript)
	}
}

func TestDebugNotInSlashCompletion(t *testing.T) {
	for _, c := range slash.Builtins() {
		if c.Name == "debug" || c.Name == "Debug" {
			t.Fatalf("builtin %q", c.Name)
		}
	}
	items, _, ok := slashSuggestions("/deb", slash.Builtins())
	if ok {
		for _, it := range items {
			if it.Value == "debug" {
				t.Fatal("completion listed /debug")
			}
		}
	}
}

func TestDebugCommandUsesConfigDir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", dir)
	m := New(testCfg())
	m.editor.SetValue("/debug")
	next, _ := m.submit()
	got := next.(Model)
	path := filepath.Join(dir, "pigo-debug.log")
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	last := got.transcript[len(got.transcript)-1].raw
	if !strings.Contains(last, path) {
		t.Fatalf("notice = %q", last)
	}
}
