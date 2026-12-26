package models

import "testing"

func TestBuildOpenRouterImageModelsSelectsAPI(t *testing.T) {
	raw := []byte(`{"data":[
		{"id":"google/gemini-2.5-flash-image","name":"Gemini","endpoints":["/api/v1/chat/completions","/api/v1/images"],"architecture":{"input_modalities":["text","image"],"output_modalities":["image","text"]},"pricing":{"prompt":"0.0000003","completion":"0.0000025","image_output":"0.00003"}},
		{"id":"black-forest-labs/flux.2-pro","name":"Flux","endpoints":["/api/v1/images"],"architecture":{"input_modalities":["text","image"],"output_modalities":["image"]},"pricing":{"prompt":"0","completion":"0","image_output":"0.00000732421875"}},
		{"id":"google/gemini-2.5-flash-image:batch","name":"Batch","endpoints":["/api/v1/batches"],"architecture":{"output_modalities":["image","text"]}},
		{"id":"text-only","architecture":{"output_modalities":["text"]}}
	]}`)
	got, err := BuildOpenRouterImageModels(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("models = %+v", got)
	}
	if got[0].ID != "black-forest-labs/flux.2-pro" || got[0].API != APIOpenRouterImages {
		t.Fatalf("flux = %+v", got[0])
	}
	if got[1].ID != "google/gemini-2.5-flash-image" || got[1].API != APIOpenRouterChatImages || got[1].Cost == nil || got[1].Cost.Output != 30 {
		t.Fatalf("gemini = %+v cost=%+v", got[1], got[1].Cost)
	}
}

func TestMigrateOpenRouterChatImageAPI(t *testing.T) {
	old := []Model{
		{ID: "chat", API: "openai-completions"},
		{ID: "pic", Type: "image", API: APIOpenRouterImages},
	}
	got, changed := migrateOpenRouterChatImageAPI(old)
	if !changed || got[1].API != APIOpenRouterChatImages || old[1].API != APIOpenRouterImages {
		t.Fatalf("migrated = %+v changed=%v", got, changed)
	}
	mixed := []Model{
		{ID: "pic", Type: "image", API: APIOpenRouterImages},
		{ID: "gem", Type: "image", API: APIOpenRouterChatImages},
	}
	got, changed = migrateOpenRouterChatImageAPI(mixed)
	if changed || got[0].API != APIOpenRouterImages {
		t.Fatalf("mixed = %+v changed=%v", got, changed)
	}
}

func TestOfflineOpenRouterUserCacheMigratesImageAPI(t *testing.T) {
	t.Cleanup(ClearOverlays)
	useOpenRouterKey(t, "sk-or-test")
	dir := t.TempDir()
	store := OpenFileStore(dir + "/models-store.json")
	if err := store.Write(openRouterUserStoreID, StoreEntry{Models: []Model{
		{Provider: "openrouter", ID: "legacy-pic", Type: "image", API: APIOpenRouterImages},
	}}); err != nil {
		t.Fatal(err)
	}
	if err := PrepareCatalog(dir, "", true); err != nil {
		t.Fatal(err)
	}
	saved, ok, err := store.Read(openRouterUserStoreID)
	if err != nil || !ok || len(saved.Models) != 1 || saved.Models[0].API != APIOpenRouterChatImages {
		t.Fatalf("saved = %+v ok=%v err=%v", saved, ok, err)
	}
}

func TestRestoreOverlaysMigratesOpenRouterImageAPI(t *testing.T) {
	t.Cleanup(ClearOverlays)
	store := &MemoryStore{}
	if err := store.Write("openrouter", StoreEntry{Models: []Model{
		{Provider: "openrouter", ID: "legacy-pic", Type: "image", API: APIOpenRouterImages},
	}}); err != nil {
		t.Fatal(err)
	}
	RestoreOverlays(store)
	got, ok := ModelOfType("image", "openrouter", "legacy-pic")
	if !ok || got.API != APIOpenRouterChatImages {
		t.Fatalf("restored = %+v ok=%v", got, ok)
	}
	saved, ok, err := store.Read("openrouter")
	if err != nil || !ok || len(saved.Models) != 1 || saved.Models[0].API != APIOpenRouterChatImages {
		t.Fatalf("saved = %+v ok=%v err=%v", saved, ok, err)
	}
}
