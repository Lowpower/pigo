package models

import "testing"

func TestBuiltinImageModelsStayOutOfChat(t *testing.T) {
	m, ok := ModelOfType("image", DefaultImageProvider, DefaultImageModelID)
	if !ok {
		t.Fatal("default image model missing")
	}
	if m.ModelType() != "image" || m.Cost == nil || m.API != APIOpenRouterChatImages {
		t.Fatalf("model = %+v", m)
	}
	flux, ok := ModelOfType("image", "openrouter", "black-forest-labs/flux.2-pro")
	if !ok || flux.API != APIOpenRouterImages {
		t.Fatalf("flux image model = %+v ok=%v", flux, ok)
	}
	if chat, ok := Lookup(DefaultImageProvider, DefaultImageModelID); ok && chat.ModelType() != "chat" {
		t.Fatalf("chat lookup returned a %s row", chat.ModelType())
	}
	for _, c := range Catalog() {
		if c.ModelType() != "chat" {
			t.Fatalf("catalog has %s row %s/%s", c.ModelType(), c.Provider, c.ID)
		}
	}
	got := AvailableOfType("image", []string{"openrouter"})
	found := false
	for _, g := range got {
		found = found || g.ID == DefaultImageModelID
	}
	if !found {
		t.Fatalf("available image models = %+v", got)
	}
	for _, c := range Available([]string{"openrouter"}) {
		if c.ModelType() != "chat" {
			t.Fatalf("chat picker lists %s row %s", c.ModelType(), c.ID)
		}
	}
}
