package codescript

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func githubCatalog() Env {
	content := map[string]any{
		"title": "McpContent",
		"type":  "object",
		"properties": map[string]any{
			"type": map[string]any{"enum": []any{"text", "image"}},
			"text": map[string]any{"type": "string"},
		},
		"required": []any{"type"},
	}
	result := func(structured map[string]any) map[string]any {
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"content":           map[string]any{"type": "array", "items": content},
				"structuredContent": structured,
			},
			"required": []any{"content"},
		}
	}
	return Env{
		Namespaces: []Namespace{
			{Name: "mcp__github", Description: "GitHub", Instructions: "Repositories are owner/name."},
			{Name: "billing", Description: "Invoices", Aliases: []string{"money"}},
		},
		Tools: []Tool{
			{
				Name:        "mcp__github__get_release",
				Namespace:   "mcp__github",
				Description: "Get the latest release of a repository. Drafts are left out.",
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"repo": map[string]any{"type": "string", "description": "Repository, e.g. octo/cat."},
					},
					"required": []any{"repo"},
				},
				OutputSchema: result(map[string]any{
					"type": "object",
					"properties": map[string]any{
						"tag":    map[string]any{"type": "string"},
						"author": map[string]any{"type": "object", "properties": map[string]any{"login": map[string]any{"type": "string"}}},
					},
				}),
			},
			{
				Name:        "mcp__github__list_issues",
				Namespace:   "mcp__github",
				Description: "List issues of a repository.",
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"repo":  map[string]any{"type": "string"},
						"state": map[string]any{"enum": []any{"open", "closed"}},
					},
				},
				OutputSchema: result(map[string]any{}),
			},
			{
				Name:        "list_invoices",
				Namespace:   "billing",
				Description: "List invoices of an account.\nPages hold 10; pass next_cursor for the next page.",
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"account": map[string]any{"type": "string", "description": "Account slug"},
					},
					"required": []any{"account"},
				},
				OutputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"amount": map[string]any{"type": "integer", "description": "Cents"},
					},
				},
			},
			{
				Name:        "read",
				Description: "Read a file.",
				Schema: map[string]any{
					"type":       "object",
					"properties": map[string]any{"path": map[string]any{"type": "string"}},
				},
			},
		},
	}
}

func apiText(t *testing.T, env Env, code string) string {
	t.Helper()
	res, err := Run(context.Background(), code, env)
	if err != nil {
		t.Fatal(err)
	}
	return res.Value
}

func TestAPINamespaceSpellingsAndSignatures(t *testing.T) {
	env := githubCatalog()
	a := apiText(t, env, `return await api("GitHub")`)
	b := apiText(t, env, `return await api("mcp__github")`)
	if a != b {
		t.Fatalf("spellings differ\n%s\n%s", a, b)
	}
	for _, want := range []string{
		"// mcp__github\n// Repositories are owner/name.",
		"// Get the latest release of a repository. Drafts are left out.",
		"tools.mcp__github__get_release(args: { repo: string /* Repository, e.g. octo/cat */ })",
		"type McpContent = ",
	} {
		if !strings.Contains(a, want) {
			t.Fatalf("missing %q\n%s", want, a)
		}
	}
	if strings.Count(a, "type McpContent = ") != 1 {
		t.Fatalf("titled type repeated\n%s", a)
	}
	if !strings.Contains(apiText(t, env, `return await api("money")`), "tools.list_invoices(") {
		t.Fatal("alias namespace")
	}
}

func TestAPILargeNamespaceIndex(t *testing.T) {
	var tools []Tool
	for i := 0; i < 80; i++ {
		tools = append(tools, Tool{
			Name:        fmt.Sprintf("big__tool_%d", i),
			Namespace:   "big",
			Description: fmt.Sprintf("Tool number %d does a thing with a long description of what exactly it does.", i),
			Schema:      map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}},
		})
	}
	env := Env{Namespaces: []Namespace{{Name: "big"}}, Tools: tools}
	text := apiText(t, env, `return await api("big")`)
	if !strings.Contains(text, "// big\n// 80 tools, called as tools.big__<name>(args).") {
		t.Fatalf("index header\n%s", text)
	}
	if !strings.Contains(text, `api("tool_0", "tool_1")`) || !strings.Contains(text, `namespace: "big"`) {
		t.Fatalf("index hint\n%s", text)
	}
	if strings.Contains(text, "tools.big__tool_0(") {
		t.Fatalf("large namespace showed signatures\n%s", text)
	}
	if !strings.Contains(apiText(t, env, `return await api({tool:"tool_7"})`), "api() takes tool and namespace names") {
		t.Fatal("bad object")
	}
	if !strings.Contains(apiText(t, env, `return await api("tool_7")`), "tools.big__tool_7(") {
		t.Fatal("short name")
	}
}

func TestAPIToolNamesAndAmbiguity(t *testing.T) {
	env := Env{
		Namespaces: []Namespace{{Name: "notes"}, {Name: "books"}},
		Tools: []Tool{
			{Name: "notes__list", Namespace: "notes", Description: "notes__list."},
			{Name: "notes__read", Namespace: "notes", Description: "notes__read."},
			{Name: "books__list", Namespace: "books", Description: "books__list."},
			{Name: "notes_list", Namespace: "notes", Description: "notes_list."},
		},
	}
	want := "// notes\n// notes__list.\ntools.notes__list(args: unknown): Promise<unknown>;"
	for _, name := range []string{"notes.list", "Notes/list", "notes__list", "list"} {
		got := apiText(t, env, fmt.Sprintf(`return await api(%q)`, name))
		if name == "list" {
			if !strings.Contains(got, "tools.notes__list(") || !strings.Contains(got, "tools.books__list(") {
				t.Fatalf("ambiguous short name %s", got)
			}
			continue
		}
		if got != want {
			t.Fatalf("%s\n%s", name, got)
		}
	}
	if strings.Contains(apiText(t, env, `return await api("notes.list")`), "tools.notes_list(") {
		t.Fatal("underscore treated as separator")
	}
	text := apiText(t, githubCatalog(), `return await api("billing.list_invoices")`)
	if text != apiText(t, githubCatalog(), `return await api("list_invoices")`) {
		t.Fatal("dotted alias")
	}
	if !strings.Contains(text, "// List invoices of an account.\n// Pages hold 10; pass next_cursor for the next page.") {
		t.Fatalf("full description\n%s", text)
	}
	if !strings.Contains(text, "Promise<{ amount?: number /* Cents */ }>") {
		t.Fatalf("output notes\n%s", text)
	}
}

func TestAPISearchAndScopedSearch(t *testing.T) {
	env := githubCatalog()
	text := apiText(t, env, `return await api({ query: "repository issues release invoices file" })`)
	if !strings.Contains(text, `// best matches for "repository issues release invoices file"`) {
		t.Fatalf("search header\n%s", text)
	}
	miss := apiText(t, env, `return await api("latest release")`)
	if !strings.Contains(miss, `// no namespace or tool named "latest release"; searching instead`) {
		t.Fatalf("fallback search\n%s", miss)
	}
	if apiText(t, env, `return await api({ namespace: "billing" })`) != apiText(t, env, `return await api("billing")`) {
		t.Fatal("namespace object")
	}
	if apiText(t, env, `return await api({ query: "invoices", namespace: "billing" })`) != apiText(t, env, `return await api("billing")`) {
		t.Fatal("small namespace search")
	}
	if apiText(t, env, `return await api({ query: "x", namespace: "nope" })`) != `// no namespace named "nope"` {
		t.Fatal("missing namespace")
	}
	hit := apiText(t, env, `return await api({ query: "latest release", limit: 1 })`)
	if !strings.Contains(hit, "author?: {…}") || !strings.Contains(hit, "tag?: string") {
		t.Fatalf("outlined output\n%s", hit)
	}
}

func TestAPIKeepsLegacyLookups(t *testing.T) {
	env := githubCatalog()
	res, err := Run(context.Background(), `
		const found = await searchTools("read", {limit: 1});
		const described = await describeTool("read");
		const ns = await describeNamespace("github");
		return [found[0].name, described.declaration, ns.name].join("|");
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Value, "read|") || !strings.Contains(res.Value, "await tools.read") || !strings.HasSuffix(res.Value, "|mcp__github") {
		t.Fatalf("legacy %q", res.Value)
	}
}

func TestNamespaceMemberCall(t *testing.T) {
	var called string
	res, err := Run(context.Background(), `return await tools.github.get_release({repo:"octo/cat"})`, Env{
		Namespaces: []Namespace{{Name: "mcp__github"}},
		Tools: []Tool{{
			Name:      "mcp__github__get_release",
			Namespace: "mcp__github",
		}},
		Exec: func(_ context.Context, name string, args map[string]any) (string, bool) {
			called = name
			if args["repo"] != "octo/cat" {
				t.Fatalf("args %#v", args)
			}
			return "ok", false
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if called != "mcp__github__get_release" || res.Value != "ok" {
		t.Fatalf("called %q value %q", called, res.Value)
	}
}
