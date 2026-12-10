package session

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateV1BuildsChainAndCompactionTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "v1.jsonl")
	body := strings.Join([]string{
		`{"type":"session","version":1,"id":"old","timestamp":"2020-01-01T00:00:00.000Z","cwd":"/tmp","note":"stay"}`,
		`{"type":"message","timestamp":"2020-01-01T00:00:01.000Z","legacy":1,"message":{"role":"user","content":"old"}}`,
		`not json`,
		`{"type":"message","timestamp":"2020-01-01T00:00:02.000Z","message":{"role":"hookMessage","content":"note","extra":true}}`,
		`{"type":"compaction","timestamp":"2020-01-01T00:00:03.000Z","summary":"sum","firstKeptEntryIndex":2,"tokensBefore":4}`,
		`{"type":"message","timestamp":"2020-01-01T00:00:04.000Z","message":{"role":"user","content":"new"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	header, entries, skips, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if header.Version != CurrentVersion || header.ID != "old" {
		t.Fatalf("header = %+v", header)
	}
	if len(skips) != 1 || skips[0].Line != 3 {
		t.Fatalf("skips = %+v", skips)
	}
	if len(entries) != 4 {
		t.Fatalf("entries = %d", len(entries))
	}
	assertParentChain(t, entries)
	if entries[2].Type != "compaction" || entries[2].FirstKeptEntryID != entries[1].ID {
		t.Fatalf("kept = %q, want %q", entries[2].FirstKeptEntryID, entries[1].ID)
	}
	if roleOf(t, entries[1]) != "custom" || roleOf(t, entries[0]) != "user" {
		t.Fatalf("roles = %s %s", roleOf(t, entries[0]), roleOf(t, entries[1]))
	}

	raw := readJSONL(t, path)
	if raw[0]["note"] != "stay" || raw[1]["legacy"] != float64(1) {
		t.Fatalf("lost fields: %#v", raw)
	}
	msg, _ := raw[2]["message"].(map[string]any)
	if msg["extra"] != true || msg["content"] != "note" {
		t.Fatalf("message = %#v", msg)
	}
	if _, ok := raw[3]["firstKeptEntryIndex"]; ok {
		t.Fatal("firstKeptEntryIndex still present")
	}
	if _, ok := raw[3]["firstKeptEntryId"]; !ok {
		t.Fatal("missing firstKeptEntryId")
	}

	opened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	branch := opened.GetBranch("")
	if len(branch) != len(entries) {
		t.Fatalf("branch = %d", len(branch))
	}
	for i := range entries {
		if branch[i].ID != entries[i].ID {
			t.Fatalf("branch[%d] = %s, want %s", i, branch[i].ID, entries[i].ID)
		}
	}
	ctx := BuildContextEntries(branch)
	if len(ctx) != 3 || ctx[0].Type != "compaction" || ctx[0].FirstKeptEntryID != entries[1].ID || ctx[1].ID != entries[1].ID || ctx[2].ID != entries[3].ID {
		t.Fatalf("context = %+v", ctx)
	}

	again, _, skips, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.Version != CurrentVersion || len(skips) != 0 {
		t.Fatalf("second header = %+v skips = %+v", again, skips)
	}
	second := readJSONL(t, path)
	if second[1]["id"] != entries[0].ID || second[2]["id"] != entries[1].ID {
		t.Fatal("second load reassigned ids")
	}
}

func TestMigrateV1DropsUnusableCompactionIndex(t *testing.T) {
	for _, index := range []string{"0", "99", "1.5"} {
		t.Run(index, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "v1.jsonl")
			body := strings.Join([]string{
				`{"type":"session","version":1,"id":"old","timestamp":"2020-01-01T00:00:00.000Z","cwd":"/tmp"}`,
				`{"type":"message","timestamp":"2020-01-01T00:00:01.000Z","message":{"role":"user","content":"hi"}}`,
				`{"type":"compaction","timestamp":"2020-01-01T00:00:02.000Z","summary":"sum","firstKeptEntryIndex":` + index + `}`,
			}, "\n") + "\n"
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			_, entries, _, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 2 || entries[1].FirstKeptEntryID != "" {
				t.Fatalf("kept = %q", entries[1].FirstKeptEntryID)
			}
			raw := readJSONL(t, path)
			if _, ok := raw[2]["firstKeptEntryIndex"]; ok {
				t.Fatal("index kept")
			}
			if _, ok := raw[2]["firstKeptEntryId"]; ok {
				t.Fatal("id written")
			}
		})
	}
}

func TestMigrateV2RenamesHookMessageAndKeepsIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v2.jsonl")
	body := strings.Join([]string{
		`{"type":"session","version":2,"id":"old","timestamp":"2020-01-01T00:00:00.000Z","cwd":"/tmp"}`,
		`{"type":"message","id":"a","parentId":null,"timestamp":"2020-01-01T00:00:01.000Z","marker":"keep","message":{"role":"hookMessage","content":"n","extra":true}}`,
		`{"type":"message","id":"b","parentId":"a","timestamp":"2020-01-01T00:00:02.000Z","message":{"role":"user","content":"hi"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	header, entries, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if header.Version != CurrentVersion {
		t.Fatalf("version = %d", header.Version)
	}
	if len(entries) != 2 || entries[0].ID != "a" || entries[1].ID != "b" {
		t.Fatalf("ids = %+v", entries)
	}
	if entries[0].ParentID != nil {
		t.Fatalf("parent a = %v", entries[0].ParentID)
	}
	if entries[1].ParentID == nil || *entries[1].ParentID != "a" {
		t.Fatalf("parent b = %v", entries[1].ParentID)
	}
	if roleOf(t, entries[0]) != "custom" || roleOf(t, entries[1]) != "user" {
		t.Fatalf("roles = %s %s", roleOf(t, entries[0]), roleOf(t, entries[1]))
	}
	raw := readJSONL(t, path)
	if raw[1]["marker"] != "keep" {
		t.Fatalf("marker = %#v", raw[1]["marker"])
	}
	msg, _ := raw[1]["message"].(map[string]any)
	if msg["role"] != "custom" || msg["extra"] != true || msg["content"] != "n" {
		t.Fatalf("message = %#v", msg)
	}
}

func TestMigrateMissingVersionAsV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bare.jsonl")
	body := strings.Join([]string{
		`{"type":"session","id":"old","timestamp":"2020-01-01T00:00:00.000Z","cwd":"/tmp"}`,
		`{"type":"message","timestamp":"2020-01-01T00:00:01.000Z","message":{"role":"user","content":"hi"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	header, entries, _, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if header.Version != CurrentVersion || header.ID != "old" || len(entries) != 1 || entries[0].ID == "" || entries[0].ParentID != nil {
		t.Fatalf("header=%+v entry=%+v", header, entries)
	}
}

func TestLoadCurrentVersionDoesNotRewrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v3.jsonl")
	body := []byte("{\"cwd\":\"/tmp\",\"id\":\"old\",\"timestamp\":\"2020-01-01T00:00:00.000Z\",\"type\":\"session\",\"version\":3,\"extra\":true}\n{\"id\":\"m1\",\"message\":{\"content\":\"hi\",\"role\":\"user\"},\"parentId\":null,\"type\":\"message\"}\n")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := Load(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("rewritten:\n%s", got)
	}
}

func TestLoadMigrationSyncFailureKeepsOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v1.jsonl")
	body := []byte("{\"type\":\"session\",\"version\":1,\"id\":\"old\",\"timestamp\":\"2020-01-01T00:00:00.000Z\",\"cwd\":\"/tmp\"}\n{\"type\":\"message\",\"timestamp\":\"2020-01-01T00:00:01.000Z\",\"message\":{\"role\":\"user\",\"content\":\"hi\"}}\n")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	prev := syncFile
	syncFile = func(*os.File) error { return errors.New("sync failed") }
	t.Cleanup(func() { syncFile = prev })

	if _, _, _, err := Load(path); err == nil {
		t.Fatal("expected rewrite error")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatalf("content = %s", got)
	}
}

func TestImportMigratesCopyNotSource(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	src := filepath.Join(t.TempDir(), "old.jsonl")
	body := []byte("{\"type\":\"session\",\"version\":1,\"id\":\"old\",\"timestamp\":\"2020-01-01T00:00:00.000Z\",\"cwd\":\"/tmp\"}\n{\"type\":\"message\",\"timestamp\":\"2020-01-01T00:00:01.000Z\",\"message\":{\"role\":\"user\",\"content\":\"hi\"}}\n")
	if err := os.WriteFile(src, body, 0o644); err != nil {
		t.Fatal(err)
	}
	opened, err := Import(src, cwd, agent, "")
	if err != nil {
		t.Fatal(err)
	}
	srcAfter, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(srcAfter, body) {
		t.Fatal("source bytes changed")
	}
	if opened.File() == src {
		t.Fatal("opened the source")
	}
	if opened.Header().Version != CurrentVersion {
		t.Fatalf("version = %d", opened.Header().Version)
	}
	if len(opened.Entries()) != 1 || opened.Entries()[0].ID == "" {
		t.Fatalf("entries = %+v", opened.Entries())
	}
}

func assertParentChain(t *testing.T, entries []Entry) {
	t.Helper()
	seen := map[string]bool{}
	for i, e := range entries {
		if e.ID == "" {
			t.Fatalf("entry %d has no id", i)
		}
		if seen[e.ID] {
			t.Fatalf("duplicate id %s", e.ID)
		}
		seen[e.ID] = true
		if i == 0 {
			if e.ParentID != nil {
				t.Fatalf("first parent = %q", *e.ParentID)
			}
			continue
		}
		if e.ParentID == nil || *e.ParentID != entries[i-1].ID {
			got := "<nil>"
			if e.ParentID != nil {
				got = *e.ParentID
			}
			t.Fatalf("entry %d parent = %s, want %s", i, got, entries[i-1].ID)
		}
	}
}

func roleOf(t *testing.T, e Entry) string {
	t.Helper()
	var msg struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(e.Message, &msg); err != nil {
		t.Fatal(err)
	}
	return msg.Role
}

func readJSONL(t *testing.T, path string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range bytes.Split(bytes.TrimRight(b, "\n"), []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			t.Fatalf("line %s: %v", line, err)
		}
		out = append(out, obj)
	}
	return out
}
