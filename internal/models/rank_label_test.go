package models

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestModelJSONRoundTripKeepsRankAndLabel(t *testing.T) {
	in := Model{Provider: "local", ID: "qwen", Rank: 3, Label: "hf cache"}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out Model
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Rank != 3 || out.Label != "hf cache" {
		t.Fatalf("got rank=%d label=%q from %s", out.Rank, out.Label, raw)
	}
}

func TestModelJSONOmitsUnsetRankAndLabel(t *testing.T) {
	raw, err := json.Marshal(Model{ID: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["rank"]; ok {
		t.Fatalf("unset rank was written: %s", raw)
	}
	if _, ok := fields["label"]; ok {
		t.Fatalf("unset label was written: %s", raw)
	}
	var old Model
	if err := json.Unmarshal([]byte(`{"id":"plain"}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Rank != 0 || old.Label != "" {
		t.Fatalf("legacy model = %+v", old)
	}
}

func TestMergeOverlayKeepsRankAndLabel(t *testing.T) {
	base := []Model{{ID: "qwen", Name: "Qwen", Rank: 1, Label: "preset"}}
	kept := mergeOverlay("llama.cpp", base, []Model{{ID: "qwen", ContextWindow: 8}})
	if len(kept) != 1 || kept[0].Rank != 1 || kept[0].Label != "preset" {
		t.Fatalf("omitted overlay cleared fields: %+v", kept)
	}
	over := mergeOverlay("llama.cpp", base, []Model{{ID: "qwen", Rank: 3, Label: "hf cache"}})
	if len(over) != 1 || over[0].Rank != 3 || over[0].Label != "hf cache" {
		t.Fatalf("overlay = %+v", over)
	}
}

func TestLoadUserJSONKeepsRankAndLabel(t *testing.T) {
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("rank-json")
	})
	path := filepath.Join(t.TempDir(), "models.json")
	body := `{"providers":{"rank-json":{"api":"openai-completions","baseUrl":"https://x","models":[{"id":"qwen","rank":2,"label":"preset"}]}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("rank-json", "qwen")
	if !ok || m.Rank != 2 || m.Label != "preset" {
		t.Fatalf("got %+v ok=%v", m, ok)
	}
}

func TestLoadUserJSONModelOverridesRankAndLabel(t *testing.T) {
	RegisterProvider(ProviderSpec{
		ID: "rank-ovr", DefaultAPI: "openai-completions",
		Models: []Model{{Provider: "rank-ovr", ID: "chat-1", Rank: 4, Label: "draft"}},
	})
	t.Cleanup(func() {
		ClearOverlays()
		UnregisterProvider("rank-ovr")
	})
	path := filepath.Join(t.TempDir(), "models.json")
	body := `{"providers":{"rank-ovr":{"modelOverrides":{"chat-1":{"rank":0,"label":""}}}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok := Lookup("rank-ovr", "chat-1")
	if !ok || m.Rank != 0 || m.Label != "" {
		t.Fatalf("cleared override = %+v ok=%v", m, ok)
	}

	path = filepath.Join(t.TempDir(), "models.json")
	body = `{"providers":{"rank-ovr":{"modelOverrides":{"chat-1":{"rank":1,"label":"preset"}}}}}`
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := LoadUserJSON(path); err != nil {
		t.Fatal(err)
	}
	m, ok = Lookup("rank-ovr", "chat-1")
	if !ok || m.Rank != 1 || m.Label != "preset" {
		t.Fatalf("set override = %+v ok=%v", m, ok)
	}
}

func TestModelsStoreRoundTripKeepsRankAndLabel(t *testing.T) {
	store := OpenFileStore(filepath.Join(t.TempDir(), "models-store.json"))
	want := []Model{{Provider: "local", ID: "qwen", Rank: 2, Label: "hf cache"}}
	if err := store.Write("local", StoreEntry{Models: want}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := store.Read("local")
	if err != nil || !ok {
		t.Fatalf("read ok=%v err=%v", ok, err)
	}
	if len(got.Models) != 1 || got.Models[0].Rank != 2 || got.Models[0].Label != "hf cache" {
		t.Fatalf("store = %+v", got.Models)
	}
}

func TestSearchInMatchesLabel(t *testing.T) {
	list := []Model{
		{Provider: "llama.cpp", ID: "qwen-preset", Label: "preset"},
		{Provider: "llama.cpp", ID: "qwen-cache", Label: "hf cache"},
		{Provider: "openai", ID: "gpt-4o"},
	}
	got := SearchIn(list, "hf cache")
	if len(got) != 1 || got[0].ID != "qwen-cache" {
		t.Fatalf("label search = %+v", got)
	}
	legacy := SearchIn([]Model{{Provider: "openai", ID: "gpt-4o", API: "openai-responses"}}, "gpt-4o")
	if len(legacy) != 1 {
		t.Fatalf("legacy search = %+v", legacy)
	}
}

func TestSortModelsForListOrdersProviderRankID(t *testing.T) {
	list := []Model{
		{Provider: "zeta", ID: "b", Rank: 0},
		{Provider: "alpha", ID: "late", Rank: 2},
		{Provider: "alpha", ID: "early", Rank: 0},
		{Provider: "alpha", ID: "mid", Rank: 0},
	}
	SortModelsForList(list)
	got := []string{list[0].Provider + "/" + list[0].ID, list[1].Provider + "/" + list[1].ID, list[2].Provider + "/" + list[2].ID, list[3].Provider + "/" + list[3].ID}
	want := []string{"alpha/early", "alpha/mid", "alpha/late", "zeta/b"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}
