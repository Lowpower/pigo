package tui

import (
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

func TestModelPickerShowsLabelAndKeepsMarks(t *testing.T) {
	p := modelPicker{currentProv: "llama.cpp", currentID: "qwen", defaultProv: "llama.cpp", defaultID: "qwen"}
	item := p.formatItem(models.Model{Provider: "llama.cpp", ID: "qwen", Label: "preset"})
	if item.Label != "qwen · preset ✓ · default" {
		t.Fatalf("label = %q", item.Label)
	}
	plain := p.formatItem(models.Model{Provider: "llama.cpp", ID: "other"})
	if plain.Label != "other" {
		t.Fatalf("plain = %q", plain.Label)
	}
}

func TestModelPickerSortsByRankThenID(t *testing.T) {
	p := modelPicker{}
	items := []pickerItem{
		{ID: "llama.cpp/qwen-draft", Label: "qwen-draft", Rank: 3},
		{ID: "llama.cpp/qwen-preset", Label: "qwen-preset", Rank: 0},
		{ID: "alpha/zzz", Label: "zzz", Rank: 0},
	}
	got := sortModelItems(items, p)
	if got[0].ID != "alpha/zzz" || got[1].ID != "llama.cpp/qwen-preset" || got[2].ID != "llama.cpp/qwen-draft" {
		t.Fatalf("order = %+v", got)
	}
}

func TestModelPickerSearchMatchesLabelAndPrefersLowerRank(t *testing.T) {
	p := listPicker{active: true}
	p.setItems([]pickerItem{
		{ID: "llama.cpp/qwen-draft", Label: "qwen-draft · hf cache", Meta: "[llama.cpp]", Aux: "qwen-draft", Rank: 3},
		{ID: "llama.cpp/qwen-copy", Label: "qwen-copy · hf cache", Meta: "[llama.cpp]", Aux: "qwen-copy", Rank: 1},
	})
	p.query = "hf cache"
	p.applyFilter()
	if len(p.filtered) != 2 {
		t.Fatalf("filtered = %+v", p.filtered)
	}
	if p.filtered[0].ID != "llama.cpp/qwen-copy" {
		t.Fatalf("rank order = %+v", p.filtered)
	}
}

func TestScopedModelsShowsLabel(t *testing.T) {
	p := scopedModelsPicker{
		available: []models.Model{{Provider: "llama.cpp", ID: "qwen", Label: "preset"}},
		allIDs:    []string{"llama.cpp/qwen"},
		enabled:   enabledIDs{all: true},
	}
	p.rebuildKeeping("")
	if len(p.items) != 1 || !strings.Contains(p.items[0].Label, "qwen · preset") {
		t.Fatalf("scoped items = %+v", p.items)
	}
	if p.items[0].Rank != 0 {
		t.Fatalf("rank = %d", p.items[0].Rank)
	}
}
