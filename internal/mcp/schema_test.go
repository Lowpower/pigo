package mcp

import "testing"

func TestInputSchemaDeclarableAcceptsProviderNames(t *testing.T) {
	if !InputSchemaDeclarable(map[string]any{
		"type": "object",
		"properties": map[string]any{
			"a.b-c_1": map[string]any{"type": "string"},
		},
	}) {
		t.Fatal("plain property names should be declarable")
	}
	if !InputSchemaDeclarable(map[string]any{
		"properties": map[string]any{
			"op": map[string]any{"enum": []any{"$gt"}, "default": map[string]any{"$gt": 1}},
		},
	}) {
		t.Fatal("enum and default values are not property names")
	}
}

func TestInputSchemaDeclarableRejectsProviderNames(t *testing.T) {
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'x'
	}
	cases := []map[string]any{
		{"properties": map[string]any{"$vectorSearch": map[string]any{}}},
		{"properties": map[string]any{"filter": map[string]any{"properties": map[string]any{"StartTime<": map[string]any{}}}}},
		{"properties": map[string]any{}, "$defs": map[string]any{"x": map[string]any{"properties": map[string]any{"a b": map[string]any{}}}}},
		{"properties": map[string]any{string(long): map[string]any{}}},
	}
	for _, schema := range cases {
		if InputSchemaDeclarable(schema) {
			t.Fatalf("schema should be undeclarable: %#v", schema)
		}
	}
}

func TestDeclaredExposureDemotesVisibleTools(t *testing.T) {
	bad := map[string]any{"properties": map[string]any{"$vectorSearch": map[string]any{}}}
	good := map[string]any{"properties": map[string]any{"query": map[string]any{"type": "string"}}}
	if got := DeclaredExposure("direct", bad); got != "codemode" {
		t.Fatalf("direct = %s", got)
	}
	if got := DeclaredExposure("model-only", bad); got != "codemode" {
		t.Fatalf("model-only = %s", got)
	}
	if got := DeclaredExposure("deferred", bad); got != "deferred" {
		t.Fatalf("deferred = %s", got)
	}
	if got := DeclaredExposure("direct", good); got != "direct" {
		t.Fatalf("safe direct = %s", got)
	}
}

func TestUndeclarableNoteNamesRemoteTools(t *testing.T) {
	cfg := Config{Exposure: "direct"}
	note := UndeclarableNote(cfg, []ToolSpec{
		{Remote: "ping", Schema: map[string]any{"properties": map[string]any{"q": map[string]any{}}}},
		{Remote: "vector", Schema: map[string]any{"properties": map[string]any{"$vectorSearch": map[string]any{}}}},
	})
	want := "vector only reachable from codemode (parameter names providers reject)"
	if note != want {
		t.Fatalf("note=%q", note)
	}
	if UndeclarableNote(Config{Exposure: "hidden"}, []ToolSpec{
		{Remote: "vector", Schema: map[string]any{"properties": map[string]any{"$vectorSearch": map[string]any{}}}},
	}) != "" {
		t.Fatal("hidden tools should stay silent")
	}
}
