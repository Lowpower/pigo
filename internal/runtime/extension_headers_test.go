package runtime

import (
	"testing"

	"github.com/Lowpower/pigo/internal/models"
)

func TestInstallProviderRecordsExtensionHeaders(t *testing.T) {
	e := &Engine{}
	e.installProvider(nil, "ext-hdr", map[string]any{
		"api":     "openai-completions",
		"baseUrl": "https://example.invalid/v1",
		"headers": map[string]any{"X-Ext": "$PIGO_EXT_HDR"},
		"models": []any{
			map[string]any{"id": "m", "headers": map[string]any{"X-Model": "from-ext"}},
			map[string]any{"id": "pic", "type": "image", "headers": map[string]any{"X-Img": "1"}},
		},
	})
	t.Cleanup(func() { e.dropProvider("ext-hdr") })
	if got := models.ExtensionProviderHeaders("ext-hdr"); got["X-Ext"] != "$PIGO_EXT_HDR" || len(got) != 1 {
		t.Fatalf("provider headers = %#v", got)
	}
	if got := models.ExtensionModelHeaders("ext-hdr", "chat", "m"); got["X-Model"] != "from-ext" {
		t.Fatalf("chat headers = %#v", got)
	}
	if got := models.ExtensionModelHeaders("ext-hdr", "image", "pic"); got["X-Img"] != "1" {
		t.Fatalf("image headers = %#v", got)
	}
	e.dropProvider("ext-hdr")
	if models.ExtensionProviderHeaders("ext-hdr") != nil || models.ExtensionModelHeaders("ext-hdr", "chat", "m") != nil {
		t.Fatal("extension headers survived dropProvider")
	}
}
