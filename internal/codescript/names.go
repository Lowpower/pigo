package codescript

import "strings"

// comparableName is a tool name with case and punctuation removed.
// Delete-File, delete_file, and deleteFile compare equal.
func comparableName(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// looseName is a name as models write it for api() lookup: lowercase, '.' and
// '/' as '__', other characters invalid in identifiers as '_', without a
// leading mcp__. GitHub, mcp__github, and github are one name; github.get_me
// is github__get_me.
func looseName(name string) string {
	name = strings.TrimSpace(name)
	name = strings.ReplaceAll(name, ".", "__")
	name = strings.ReplaceAll(name, "/", "__")
	name = strings.ToLower(jsName(name))
	return strings.TrimPrefix(name, "mcp__")
}

// findToolNamed returns the tool name names: the exact name, else the only
// tool equal to it after comparableName. Ambiguous spellings return false.
func findToolNamed(tools []Tool, name string) (Tool, bool) {
	if name == "" {
		return Tool{}, false
	}
	for _, t := range tools {
		if t.Name == name || jsName(t.Name) == name {
			return t, true
		}
		for _, alias := range t.Aliases {
			if alias == name {
				return t, true
			}
		}
	}
	want := comparableName(name)
	if want == "" {
		return Tool{}, false
	}
	var hit Tool
	n := 0
	for _, t := range tools {
		if comparableName(t.Name) == want || comparableName(jsName(t.Name)) == want {
			hit = t
			n++
			continue
		}
		for _, alias := range t.Aliases {
			if comparableName(alias) == want {
				hit = t
				n++
				break
			}
		}
	}
	if n == 1 {
		return hit, true
	}
	return Tool{}, false
}

const maxNameMatches = 5

// findToolsForAPI returns the tools name names for api(): the full name in any
// spelling, else namespace plus tool, else tools whose name ends in __name.
func findToolsForAPI(tools []Tool, name string) []Tool {
	wanted := looseName(name)
	if wanted == "" {
		return nil
	}
	var named []Tool
	for _, t := range tools {
		if looseName(t.Name) == wanted {
			named = append(named, t)
		}
	}
	if len(named) > 0 {
		return named
	}
	var prefixed []Tool
	for _, t := range tools {
		if t.Namespace != "" && wanted == looseName(t.Namespace)+"__"+looseName(t.Name) {
			prefixed = append(prefixed, t)
		}
	}
	if len(prefixed) > 0 {
		return prefixed
	}
	var suffix []Tool
	for _, t := range tools {
		if strings.HasSuffix(looseName(t.Name), "__"+wanted) {
			suffix = append(suffix, t)
			if len(suffix) == maxNameMatches {
				break
			}
		}
	}
	return suffix
}

func findNamespacesLoose(groups []nsGroup, name string) []nsGroup {
	wanted := looseName(name)
	if wanted == "" {
		return nil
	}
	var out []nsGroup
	for _, g := range groups {
		if looseName(g.Name) == wanted {
			out = append(out, g)
			continue
		}
		for _, alias := range g.Aliases {
			if looseName(alias) == wanted {
				out = append(out, g)
				break
			}
		}
	}
	return out
}

func toolsOf(tools []Tool, namespace string) []Tool {
	var out []Tool
	for _, t := range tools {
		if t.Namespace == namespace {
			out = append(out, t)
		}
	}
	return out
}

func segmentsOf(name string) []string {
	parts := strings.Split(jsName(name), "__")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, comparableName(p))
	}
	return out
}

func pathSegments(path string) []string {
	path = strings.ReplaceAll(path, ".", "__")
	path = strings.ReplaceAll(path, "/", "__")
	return segmentsOf(path)
}

// namespaceCall resolves tools.<ns>.<tool> and tools.<ns>__<tool>. The
// namespace spelling must uniquely identify one group, and the rest must
// uniquely identify one tool in that group.
func namespaceCall(tools []Tool, groups []nsGroup, path string) (Tool, bool) {
	segs := pathSegments(path)
	if len(segs) < 2 {
		return Tool{}, false
	}
	for n := len(segs) - 1; n >= 1; n-- {
		prefix := segs[:n]
		rest := segs[n:]
		var matched []nsGroup
		for _, g := range groups {
			if namespaceHasPrefix(g, prefix) {
				matched = append(matched, g)
			}
		}
		if len(matched) != 1 {
			continue
		}
		var hits []Tool
		for _, t := range toolsOf(tools, matched[0].Name) {
			ts := segmentsOf(t.Name)
			if len(ts) >= len(rest) && equalSegments(ts[len(ts)-len(rest):], rest) {
				hits = append(hits, t)
			}
		}
		if len(hits) == 1 {
			return hits[0], true
		}
	}
	return Tool{}, false
}

// ResolveCall finds the tool a script name refers to.
func ResolveCall(tools []Tool, namespaces []Namespace, name string) (Tool, bool) {
	r := &runner{env: Env{Tools: tools, Namespaces: namespaces}, visible: tools}
	r.index()
	return r.lookupCall(name)
}

// PendingOwner returns the pending namespace that owns a tool or namespace name.
func PendingOwner(namespaces []Namespace, name string) (Namespace, bool) {
	if name == "" {
		return Namespace{}, false
	}
	groups := collectNamespaces(Env{Namespaces: namespaces}, nil)
	segs := pathSegments(name)
	var hits []Namespace
	for _, ns := range namespaces {
		if !ns.Pending {
			continue
		}
		g := nsGroup{Name: ns.Name, Aliases: ns.Aliases}
		if found := findNamespace(groups, ns.Name); found != nil {
			g = *found
		}
		if namespaceHasPrefix(g, segs) {
			hits = append(hits, ns)
			continue
		}
		for n := len(segs) - 1; n >= 1; n-- {
			if namespaceHasPrefix(g, segs[:n]) {
				hits = append(hits, ns)
				break
			}
		}
	}
	if len(hits) == 1 {
		return hits[0], true
	}
	return Namespace{}, false
}

func namespaceHasPrefix(g nsGroup, prefix []string) bool {
	names := append([]string{g.Name}, g.Aliases...)
	for _, name := range names {
		segs := segmentsOf(name)
		if equalSegments(segs, prefix) {
			return true
		}
		// mcp__github is also named github.
		if len(segs) > 1 && segs[0] == "mcp" && equalSegments(segs[1:], prefix) {
			return true
		}
		if looseName(name) == strings.Join(prefix, "") || comparableName(name) == strings.Join(prefix, "") {
			return true
		}
	}
	return false
}

func equalSegments(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
