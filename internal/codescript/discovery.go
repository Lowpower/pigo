package codescript

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
)

const (
	apiSearchLimit    = 6
	fullSearchHits    = 2
	namespaceBudget   = 6000
	instructionsChars = 400
	apiUsageHint      = `// api() takes tool and namespace names, { query, namespace?, limit? } and { namespace }`
)

func (r *runner) api(ctx context.Context, body map[string]any) (string, error) {
	args := apiArgs(body["args"])
	waited, err := r.waitNamedLookups(ctx, apiLookupNames(args))
	if err != nil {
		return "", err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.refreshLocked()
	text := r.answerAPI(args)
	if waited {
		if missing := r.missingNamedAPI(args); missing != "" {
			return "", fmt.Errorf("unknown tool: %s", missing)
		}
	}
	return okJSON(text)
}

func apiArgs(raw any) []any {
	switch v := raw.(type) {
	case []any:
		return flattenArgs(v)
	case nil:
		return nil
	default:
		return []any{v}
	}
}

func flattenArgs(args []any) []any {
	var out []any
	for _, arg := range args {
		if nested, ok := arg.([]any); ok {
			out = append(out, flattenArgs(nested)...)
			continue
		}
		out = append(out, arg)
	}
	return out
}

func (r *runner) answerAPI(args []any) string {
	ans := newAnswer(r)
	for _, arg := range args {
		if obj, ok := arg.(map[string]any); ok {
			query, _ := obj["query"].(string)
			query = strings.TrimSpace(query)
			namespace, _ := obj["namespace"].(string)
			limit := apiSearchLimit
			if n, ok := asPositiveInt(obj["limit"]); ok {
				limit = n
			}
			if query != "" {
				ans.search(query, namespace, limit)
			} else if namespace != "" {
				ans.namespace(namespace)
			} else {
				ans.line(apiUsageHint)
			}
			continue
		}
		name := fmt.Sprint(arg)
		if arg == nil {
			name = ""
		}
		namespaces := findNamespacesLoose(r.groups, name)
		if len(namespaces) > 0 {
			for _, ns := range namespaces {
				ans.namespaceView(ns)
			}
			continue
		}
		tools := findToolsForAPI(r.visible, name)
		if len(tools) > 0 {
			ans.tools(tools)
			continue
		}
		ans.line(`// no namespace or tool named "` + name + `"; searching instead`)
		ans.search(name, "", apiSearchLimit)
	}
	return ans.text()
}

type apiAnswer struct {
	r       *runner
	blocks  []string
	headers map[string]struct{}
	types   *typeWriter
}

func newAnswer(r *runner) *apiAnswer {
	return &apiAnswer{r: r, headers: map[string]struct{}{}, types: newTypeWriter()}
}

func (a *apiAnswer) line(text string) {
	a.blocks = append(a.blocks, text)
}

func (a *apiAnswer) namespace(name string) {
	namespaces := findNamespacesLoose(a.r.groups, name)
	if len(namespaces) == 0 {
		a.line(`// no namespace named "` + name + `"`)
	}
	for _, ns := range namespaces {
		a.namespaceView(ns)
	}
}

func (a *apiAnswer) namespaceView(ns nsGroup) {
	if a.fitting(ns, detailFull) || a.fitting(ns, detailSummary) {
		return
	}
	tools := toolsOf(a.r.visible, ns.Name)
	header := a.header(ns.Name)
	prefix := ns.Name + "__"
	names := make([]string, 0, len(tools))
	allPrefixed := len(tools) > 0
	for _, t := range tools {
		if strings.HasPrefix(t.Name, prefix) {
			names = append(names, strings.TrimPrefix(t.Name, prefix))
		} else {
			names = append(names, t.Name)
			allPrefixed = false
		}
	}
	called := ""
	if allPrefixed {
		called = ", called as tools." + jsName(prefix) + "<name>(args)"
	}
	examples := names
	if len(examples) > 2 {
		examples = examples[:2]
	}
	quoted := make([]string, 0, len(examples))
	for _, name := range examples {
		raw, _ := json.Marshal(name)
		quoted = append(quoted, string(raw))
	}
	block := []string{}
	if header != "" {
		block = append(block, header)
	}
	block = append(block,
		fmt.Sprintf(`// %d tools%s. Signatures, several names at once: api(%s); search: api({ query: "what you want to do", namespace: %q }).`,
			len(tools), called, strings.Join(quoted, ", "), ns.Name),
		strings.Join(names, ", "),
	)
	a.blocks = append(a.blocks, strings.Join(block, "\n"))
}

func (a *apiAnswer) fitting(ns nsGroup, detail detailLevel) bool {
	types := a.types.fork()
	_, shown := a.headers[ns.Name]
	tools := toolsOf(a.r.visible, ns.Name)
	parts := []string{a.header(ns.Name)}
	for _, t := range tools {
		parts = append(parts, signature(t, detail, types))
	}
	text := joinNonEmpty(parts, "\n")
	if len(text) > namespaceBudget {
		if !shown {
			delete(a.headers, ns.Name)
		}
		return false
	}
	a.types.adopt(types)
	a.blocks = append(a.blocks, text)
	return true
}

func (a *apiAnswer) tools(tools []Tool) {
	var parts []string
	for _, t := range tools {
		block := joinNonEmpty([]string{a.header(t.Namespace), signature(t, detailFull, a.types)}, "\n")
		parts = append(parts, block)
	}
	a.blocks = append(a.blocks, strings.Join(parts, "\n"))
}

func (a *apiAnswer) search(query, namespace string, limit int) {
	var within []nsGroup
	if namespace != "" {
		within = findNamespacesLoose(a.r.groups, namespace)
		if len(within) > 0 {
			probe := newAnswer(a.r)
			allFit := true
			for _, ns := range within {
				if !probe.fitting(ns, detailFull) {
					allFit = false
					break
				}
			}
			if allFit {
				for _, ns := range within {
					a.fitting(ns, detailFull)
				}
				return
			}
		}
	}
	where := ""
	if namespace != "" {
		where = " in " + namespace
	}
	var found []Tool
	if (namespace == "" || len(within) > 0) && query != "" {
		found = a.r.searchCatalog(query, limit, within)
	}
	if len(found) == 0 {
		if namespace != "" && len(within) == 0 {
			a.line(`// no namespace named "` + namespace + `"`)
		} else {
			a.line(`// nothing matches "` + query + `"` + where)
		}
		a.connecting(namespace)
		return
	}
	lines := []string{`// best matches for "` + query + `"` + where}
	for i, t := range found {
		if i < fullSearchHits {
			if header := a.header(t.Namespace); header != "" {
				lines = append(lines, header)
			}
			lines = append(lines, signature(t, detailHit, a.types))
			continue
		}
		lines = append(lines, brief(t))
	}
	if len(found) > fullSearchHits {
		lines = append(lines, `// full signatures: api("<name>")`)
	}
	a.blocks = append(a.blocks, strings.Join(lines, "\n"))
	a.connecting(namespace)
}

func (a *apiAnswer) connecting(namespace string) {
	if namespace != "" {
		return
	}
	names := a.r.connectingNamespaces()
	if len(names) == 0 {
		return
	}
	a.line("// connecting: " + strings.Join(names, ", "))
}

func (a *apiAnswer) header(name string) string {
	if name == "" {
		return ""
	}
	if _, ok := a.headers[name]; ok {
		return ""
	}
	a.headers[name] = struct{}{}
	title := "// " + name
	var ns *nsGroup
	for i := range a.r.groups {
		if a.r.groups[i].Name == name {
			ns = &a.r.groups[i]
			break
		}
	}
	if ns == nil {
		return title
	}
	text := strings.Join(strings.Fields(ns.Instructions), " ")
	if text == "" {
		return title
	}
	if len(text) > instructionsChars {
		return title + ` (instructions: describeNamespace("` + name + `"))`
	}
	return title + "\n// " + commentText(text)
}

func (a *apiAnswer) text() string {
	parts := append(a.types.declarations(), a.blocks...)
	return strings.Join(parts, "\n\n")
}

func (r *runner) searchCatalog(query string, limit int, within []nsGroup) []Tool {
	allowed := map[string]nsGroup{}
	for _, g := range within {
		allowed[g.Name] = g
	}
	var pool []Tool
	var docs []searchDoc
	nsIndex := map[string]nsGroup{}
	for _, g := range r.groups {
		nsIndex[g.Name] = g
	}
	for _, t := range r.visible {
		if within != nil {
			if _, ok := allowed[t.Namespace]; !ok {
				continue
			}
		}
		pool = append(pool, t)
		doc := searchDoc{name: t.Name, text: toolSearchText(t)}
		if within == nil && t.Namespace != "" {
			if g, ok := nsIndex[t.Namespace]; ok {
				doc.namespaceText = strings.Join([]string{g.Name, g.Description, g.Instructions}, " ")
			}
		}
		docs = append(docs, doc)
	}
	names := rankAPI(query, docs, limit)
	byName := map[string]Tool{}
	for _, t := range pool {
		byName[t.Name] = t
	}
	var out []Tool
	for _, name := range names {
		if t, ok := byName[name]; ok {
			out = append(out, t)
		}
	}
	return out
}

func asPositiveInt(v any) (int, bool) {
	switch n := v.(type) {
	case float64:
		if n > 0 {
			return int(math.Ceil(n)), true
		}
	case int:
		if n > 0 {
			return n, true
		}
	case json.Number:
		i, err := n.Int64()
		if err == nil && i > 0 {
			return int(i), true
		}
	}
	return 0, false
}

func joinNonEmpty(parts []string, sep string) string {
	var kept []string
	for _, p := range parts {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

func apiLookupNames(args []any) []string {
	var names []string
	for _, arg := range args {
		if obj, ok := arg.(map[string]any); ok {
			if ns, _ := obj["namespace"].(string); strings.TrimSpace(ns) != "" {
				names = append(names, ns)
			}
			continue
		}
		if arg == nil {
			continue
		}
		if name := strings.TrimSpace(fmt.Sprint(arg)); name != "" {
			names = append(names, name)
		}
	}
	return names
}

func (r *runner) waitNamedLookups(ctx context.Context, names []string) (bool, error) {
	waited := false
	wait := r.env.WaitPending
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		r.mu.Lock()
		r.refreshLocked()
		pending := PendingNamespaceFor(r.env.Pending, name) != ""
		r.mu.Unlock()
		if pending {
			waited = true
		}
		if wait == nil {
			continue
		}
		if err := wait(ctx, name); err != nil {
			return waited, err
		}
	}
	return waited, nil
}

func (r *runner) missingNamedAPI(args []any) string {
	for _, name := range apiLookupNames(args) {
		if len(findNamespacesLoose(r.groups, name)) > 0 {
			continue
		}
		if len(findToolsForAPI(r.visible, name)) > 0 {
			continue
		}
		if _, ok := r.lookupCall(name); ok {
			continue
		}
		return name
	}
	return ""
}

func (r *runner) connectingNamespaces() []string {
	var names []string
	seen := map[string]bool{}
	for _, ns := range r.env.Pending {
		if ns.Name == "" || seen[ns.Name] {
			continue
		}
		if namespaceListed(r.visible, ns) {
			continue
		}
		seen[ns.Name] = true
		names = append(names, ns.Name)
	}
	if names == nil {
		names = []string{}
	}
	return names
}

func namespaceListed(tools []Tool, ns Namespace) bool {
	want := looseName(ns.Name)
	for _, t := range tools {
		if t.Namespace == ns.Name || looseName(t.Namespace) == want {
			return true
		}
	}
	return false
}
