package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEditDiffString(t *testing.T) {
	diff, first := generateDiffString("a\nb\nc\n", "a\nB\nc\n", 4)
	want := " 1 a\n-2 b\n+2 B\n 3 c"
	if diff != want {
		t.Fatalf("diff =\n%s\nwant\n%s", diff, want)
	}
	if first == nil || *first != 2 {
		t.Fatalf("firstChangedLine = %v, want 2", first)
	}
	patch := generateUnifiedPatch("note.txt", "a\nb\nc\n", "a\nB\nc\n", 4)
	wantPatch := "--- note.txt\n+++ note.txt\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n c\n"
	if patch != wantPatch {
		t.Fatalf("patch =\n%s\nwant\n%s", patch, wantPatch)
	}
}

type countingRunner struct {
	hostRunner
	writes int
}

func (c *countingRunner) WriteFile(path string, data []byte, perm fs.FileMode) error {
	c.writes++
	return c.hostRunner.WriteFile(path, data, perm)
}

func TestEditBOMAndCRLF(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	original := append([]byte{0xEF, 0xBB, 0xBF}, []byte("hello\r\nworld\r\n")...)
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := run(t, editTool{}, map[string]any{
		"path":  file,
		"edits": []any{map[string]any{"oldText": "hello\n", "newText": "hi\n"}},
	})
	if isErr || out != "Successfully replaced 1 block(s) in "+file+"." {
		t.Fatalf("edit = %q isErr=%v", out, isErr)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte{0xEF, 0xBB, 0xBF}, []byte("hi\r\nworld\r\n")...)
	if !bytes.Equal(got, want) {
		t.Fatalf("file = %q", got)
	}
}

func TestEditFuzzyMatch(t *testing.T) {
	cases := []struct {
		name    string
		content string
		old     string
		next    string
		want    string
	}{
		{name: "trailing space", content: "hello \n", old: "hello\n", next: "hi\n", want: "hi\n"},
		{name: "smart quotes", content: "“hello”\n", old: "\"hello\"\n", next: "hi\n", want: "hi\n"},
		{name: "dash", content: "a\u2013b\n", old: "a-b\n", next: "ab\n", want: "ab\n"},
		{name: "nbsp", content: "a\u00a0b\n", old: "a b\n", next: "ab\n", want: "ab\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "note.txt")
			if err := os.WriteFile(file, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}
			out, isErr := run(t, editTool{}, map[string]any{
				"path":  file,
				"edits": []any{map[string]any{"oldText": tc.old, "newText": tc.next}},
			})
			if isErr {
				t.Fatalf("edit = %q", out)
			}
			got, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.want {
				t.Fatalf("file = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEditFuzzyDuplicateLeavesFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	original := []byte("foo \nfoo \n")
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := run(t, editTool{}, map[string]any{
		"path":  file,
		"edits": []any{map[string]any{"oldText": "foo\n", "newText": "bar\n"}},
	})
	if !isErr || !strings.Contains(out, "Found 2 occurrences") || !strings.Contains(out, "must be unique") {
		t.Fatalf("edit = %q isErr=%v", out, isErr)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("file changed to %q", got)
	}
}

func TestEditFuzzyKeepsUntouchedLines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	untouched := "keep “q”  \n"
	original := untouched + "hello \n"
	if err := os.WriteFile(file, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := run(t, editTool{}, map[string]any{
		"path":  file,
		"edits": []any{map[string]any{"oldText": "hello\n", "newText": "hi\n"}},
	})
	if isErr {
		t.Fatalf("edit = %q", out)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := untouched + "hi\n"
	if string(got) != want {
		t.Fatalf("file = %q, want %q", got, want)
	}
	if !bytes.HasPrefix(got, []byte(untouched)) {
		t.Fatalf("untouched prefix changed: %q", got)
	}
}

func TestEditMixedFuzzyPreservesCRLFLine(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	untouched := "keep “q”  \r\n"
	original := append([]byte(untouched), []byte("hello \r\nbeta\r\n")...)
	if err := os.WriteFile(file, original, 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := run(t, editTool{}, map[string]any{
		"path": file,
		"edits": []any{
			map[string]any{"oldText": "hello\n", "newText": "hi\n"},
			map[string]any{"oldText": "beta", "newText": "BETA"},
		},
	})
	if isErr {
		t.Fatalf("edit = %q", out)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]byte(untouched), []byte("hi\r\nBETA\r\n")...)
	if !bytes.Equal(got, want) {
		t.Fatalf("file = %q\nwant %q", got, want)
	}
}

func TestEditNoChangeDoesNotWrite(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("same\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fs := &countingRunner{}
	out, isErr := editTool{fs: fs}.Execute(context.Background(), map[string]any{
		"path":  file,
		"edits": []any{map[string]any{"oldText": "same", "newText": "same"}},
	})
	if !isErr || !strings.Contains(out, "No changes made to "+file) {
		t.Fatalf("edit = %q isErr=%v", out, isErr)
	}
	if fs.writes != 0 {
		t.Fatalf("writes = %d, want 0", fs.writes)
	}
}

func TestEditMessagesMatchPi(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("abcdef\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, isErr := run(t, editTool{cwd: dir}, map[string]any{
		"path":  "note.txt",
		"edits": []any{map[string]any{"oldText": "missing", "newText": "x"}},
	})
	want := "Could not find the exact text in note.txt. The old text must match exactly including all whitespace and newlines."
	if !isErr || out != want {
		t.Fatalf("not found = %q isErr=%v", out, isErr)
	}
	out, isErr = run(t, editTool{cwd: dir}, map[string]any{
		"path": "note.txt",
		"edits": []any{
			map[string]any{"oldText": "ab", "newText": "AB"},
			map[string]any{"oldText": "missing", "newText": "x"},
		},
	})
	want = "Could not find edits[1] in note.txt. The oldText must match exactly including all whitespace and newlines."
	if !isErr || out != want {
		t.Fatalf("multi not found = %q isErr=%v", out, isErr)
	}
	out, isErr = run(t, editTool{cwd: dir}, map[string]any{
		"path":  "note.txt",
		"edits": []any{map[string]any{"oldText": "", "newText": "x"}},
	})
	if !isErr || out != "oldText must not be empty in note.txt." {
		t.Fatalf("empty = %q isErr=%v", out, isErr)
	}
	out, isErr = run(t, editTool{cwd: dir}, map[string]any{
		"path": "note.txt",
		"edits": []any{
			map[string]any{"oldText": "abc", "newText": "X"},
			map[string]any{"oldText": "cde", "newText": "Y"},
		},
	})
	want = "edits[0] and edits[1] overlap in note.txt. Merge them into one edit or target disjoint regions."
	if !isErr || out != want {
		t.Fatalf("overlap = %q isErr=%v", out, isErr)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "abcdef\n" {
		t.Fatalf("file changed to %q", data)
	}
}

func TestEditDetailsStayOffModelText(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(file, []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sink := &DetailSink{}
	out, isErr := editTool{cwd: dir}.Execute(WithDetailSink(context.Background(), sink), map[string]any{
		"path":  "note.txt",
		"edits": []any{map[string]any{"oldText": "hello", "newText": "hi"}},
	})
	if isErr || out != "Successfully replaced 1 block(s) in note.txt." {
		t.Fatalf("edit = %q isErr=%v", out, isErr)
	}
	if strings.Contains(out, "\n") || strings.Contains(out, "+") {
		t.Fatalf("model text includes a diff: %q", out)
	}
	var details editDetails
	if err := json.Unmarshal(sink.Raw, &details); err != nil {
		t.Fatalf("details %s: %v", sink.Raw, err)
	}
	if details.Diff == "" || details.Patch == "" || details.FirstChangedLine == nil {
		t.Fatalf("details = %+v", details)
	}
	if *details.FirstChangedLine != 1 {
		t.Fatalf("firstChangedLine = %d", *details.FirstChangedLine)
	}
	if !strings.Contains(details.Diff, "+1 hi") || !strings.Contains(details.Patch, "--- note.txt") {
		t.Fatalf("diff/patch =\n%s\n%s", details.Diff, details.Patch)
	}
	if strings.Contains(details.Patch, "Index:") || strings.Contains(details.Patch, "====") {
		t.Fatalf("patch has file index headers:\n%s", details.Patch)
	}
}
