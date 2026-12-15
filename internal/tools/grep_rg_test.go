package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrepFallsBackWithoutRipgrep(t *testing.T) {
	orig := lookRipgrep
	lookRipgrep = func() (string, error) { return "", errors.New("missing") }
	t.Cleanup(func() { lookRipgrep = orig })

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := grepTool{}.Execute(context.Background(), map[string]any{
		"path": dir, "pattern": "needle",
	})
	if isErr || !strings.Contains(out, "a.txt:1:hello needle") {
		t.Fatalf("fallback grep = %q isErr=%v", out, isErr)
	}
}

func TestGrepWalkPathReportsLongLineNotice(t *testing.T) {
	orig := lookRipgrep
	lookRipgrep = func() (string, error) { return "", errors.New("missing") }
	t.Cleanup(func() { lookRipgrep = orig })

	dir := t.TempDir()
	long := strings.Repeat("b", GrepMaxLineLength+100)
	mustWrite(t, filepath.Join(dir, "c.txt"), "before\nneedle\n"+long+"\n")
	out, isErr := grepTool{}.Execute(context.Background(), map[string]any{
		"path": dir, "pattern": "needle", "literal": true, "context": 1,
	})
	if isErr {
		t.Fatalf("grep error: %s", out)
	}
	if !strings.Contains(out, "... [truncated]") {
		t.Fatalf("missing truncation marker: %s", out)
	}
	_, notice := splitToolNotice(out)
	if notice != "Some lines truncated to 500 chars. Use read tool to see full lines" {
		t.Fatalf("notice = %q", notice)
	}
}

func TestGrepGlobAnyDepthWithoutRipgrep(t *testing.T) {
	orig := lookRipgrep
	lookRipgrep = func() (string, error) { return "", errors.New("missing") }
	t.Cleanup(func() { lookRipgrep = orig })

	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "a.go"), "package a\nfunc Foo() {}\n")
	mustWrite(t, filepath.Join(dir, "b.txt"), "hello foo\n")
	mustWrite(t, filepath.Join(dir, "sub", "c.go"), "package sub\n// foo bar\n")

	out, isErr := grepTool{}.Execute(context.Background(), map[string]any{
		"path": dir, "pattern": "foo", "ignoreCase": true, "glob": "*.go",
	})
	if isErr || !strings.Contains(out, "a.go:") || !strings.Contains(out, "sub/c.go:") {
		t.Fatalf("grep glob *.go = %q isErr=%v", out, isErr)
	}
	if strings.Contains(out, "b.txt") {
		t.Fatalf("grep glob leaked non-go file: %q", out)
	}
}

func TestGrepRipgrepWhenAvailable(t *testing.T) {
	if _, err := lookRipgrep(); err != nil {
		t.Skip("rg not on PATH")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello needle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := grepTool{}.Execute(context.Background(), map[string]any{
		"path": dir, "pattern": "needle",
	})
	if isErr || !strings.Contains(out, "a.txt:1:hello needle") {
		t.Fatalf("rg grep = %q isErr=%v", out, isErr)
	}
}
