package codescript

import (
	"encoding/json"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	noteChars         = 120
	outlineDepth      = 2
	maxRefExpansions  = 32
	hitDescriptionMax = 600
)

var identKey = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

type detailLevel string

const (
	detailSummary detailLevel = "summary"
	detailHit     detailLevel = "hit"
	detailFull    detailLevel = "full"
)

type namedType struct {
	schema any
	notes  string
	text   string
}

// typeWriter renders schemas as one-line TypeScript types for one api() answer.
type typeWriter struct {
	named map[string]namedType
	order []string
}

func newTypeWriter() *typeWriter {
	return &typeWriter{named: map[string]namedType{}}
}

func (w *typeWriter) fork() *typeWriter {
	cp := newTypeWriter()
	for k, v := range w.named {
		cp.named[k] = v
	}
	cp.order = append([]string(nil), w.order...)
	return cp
}

func (w *typeWriter) adopt(other *typeWriter) {
	w.named = other.named
	w.order = other.order
}

func (w *typeWriter) declarations() []string {
	out := make([]string, 0, len(w.order))
	for _, name := range w.order {
		out = append(out, "type "+name+" = "+w.named[name].text+";")
	}
	return out
}

func (w *typeWriter) render(schema any, detail, role string) string {
	notes := "none"
	depth := int(^uint(0) >> 1)
	if role == "input" {
		if detail == "full" {
			notes = "whole"
		} else {
			notes = "short"
		}
	} else if detail == "full" {
		notes = "whole"
	}
	if role == "output" && detail != "full" {
		depth = outlineDepth
	}
	ctx := renderCtx{
		root:       schema,
		resolving:  map[string]struct{}{},
		notes:      notes,
		depthLimit: depth,
	}
	return w.typ(schema, 0, &ctx)
}

type renderCtx struct {
	root       any
	resolving  map[string]struct{}
	expansions int
	notes      string
	depthLimit int
}

func (w *typeWriter) typ(schema any, depth int, ctx *renderCtx) string {
	if schema == true || schema == nil {
		return "unknown"
	}
	if schema == false {
		return "never"
	}
	obj, ok := schema.(map[string]any)
	if !ok {
		return "unknown"
	}
	if ref, _ := obj["$ref"].(string); ref != "" {
		return w.reference(ref, depth, ctx)
	}
	if _, ok := obj["const"]; ok {
		return jsonLiteral(obj["const"])
	}
	if enum, ok := obj["enum"].([]any); ok {
		parts := make([]string, 0, len(enum))
		for _, v := range enum {
			parts = append(parts, jsonLiteral(v))
		}
		return unionTypes(parts)
	}
	if variants := variantList(obj); variants != nil {
		parts := make([]string, 0, len(variants))
		for _, v := range variants {
			parts = append(parts, w.typ(v, depth, ctx))
		}
		return unionTypes(parts)
	}
	if all, ok := obj["allOf"].([]any); ok {
		var parts []string
		for _, part := range all {
			text := w.typ(part, depth, ctx)
			if text != "unknown" {
				parts = append(parts, text)
			}
		}
		if len(parts) == 0 {
			return "unknown"
		}
		for i, part := range parts {
			if strings.Contains(part, " | ") {
				parts[i] = "(" + part + ")"
			}
		}
		return strings.Join(parts, " & ")
	}
	switch typ := obj["type"].(type) {
	case []any:
		parts := make([]string, 0, len(typ))
		for _, entry := range typ {
			cp := cloneMap(obj)
			cp["type"] = entry
			parts = append(parts, w.typ(cp, depth, ctx))
		}
		return unionTypes(parts)
	case string:
		switch typ {
		case "string":
			return "string"
		case "number", "integer":
			return "number"
		case "boolean":
			return "boolean"
		case "null":
			return "null"
		case "array":
			item := "unknown"
			if _, isTuple := obj["items"].([]any); !isTuple {
				item = w.typ(obj["items"], depth, ctx)
			}
			if isCompound(item) {
				return "(" + item + ")[]"
			}
			return item + "[]"
		case "object":
			return w.object(obj, depth, ctx)
		}
	case nil:
		if _, ok := obj["properties"].(map[string]any); ok {
			return w.object(obj, depth, ctx)
		}
		if _, ok := obj["additionalProperties"]; ok {
			return w.object(obj, depth, ctx)
		}
		if _, ok := obj["items"]; ok {
			cp := cloneMap(obj)
			cp["type"] = "array"
			return w.typ(cp, depth, ctx)
		}
	}
	return "unknown"
}

func (w *typeWriter) reference(ref string, depth int, ctx *renderCtx) string {
	if _, busy := ctx.resolving[ref]; busy || ctx.expansions >= maxRefExpansions {
		return "unknown"
	}
	target := resolveSchemaRef(ref, ctx.root)
	if target == nil {
		return "unknown"
	}
	ctx.expansions++
	ctx.resolving[ref] = struct{}{}
	defer delete(ctx.resolving, ref)
	return w.typ(target, depth, ctx)
}

func (w *typeWriter) object(schema map[string]any, depth int, ctx *renderCtx) string {
	props, _ := schema["properties"].(map[string]any)
	if len(props) == 0 {
		if additional, ok := schema["additionalProperties"].(map[string]any); ok {
			return "Record<string, " + w.typ(additional, depth+1, ctx) + ">"
		}
		if _, hasProps := schema["properties"]; hasProps && schema["additionalProperties"] != true {
			return "{}"
		}
		return "object"
	}
	if depth >= ctx.depthLimit {
		return "{…}"
	}
	title, _ := schema["title"].(string)
	if depth == 0 || ctx.depthLimit != int(^uint(0)>>1) || !identKey.MatchString(title) {
		title = ""
	}
	if title != "" {
		if declared, ok := w.named[title]; ok && sameSchema(declared.schema, schema) && declared.notes == ctx.notes {
			return title
		}
	}
	req := requiredSet(schema)
	names := sortedKeys(props)
	members := make([]string, 0, len(names))
	for _, name := range names {
		key := name
		if !identKey.MatchString(name) {
			raw, _ := json.Marshal(name)
			key = string(raw)
		}
		opt := "?"
		if req[name] {
			opt = ""
		}
		members = append(members, key+opt+": "+w.typ(props[name], depth+1, ctx)+propertyNote(props[name], ctx))
	}
	text := "{ " + strings.Join(members, "; ") + " }"
	if title == "" {
		return text
	}
	if _, exists := w.named[title]; exists {
		return text
	}
	w.named[title] = namedType{schema: schema, notes: ctx.notes, text: text}
	w.order = append(w.order, title)
	return title
}

func signature(t Tool, detail detailLevel, types *typeWriter) string {
	description := strings.TrimSpace(t.Description)
	first := firstSentence(description)
	whole := detail == detailFull || (detail == detailHit && len(description) <= hitDescriptionMax)
	var lines []string
	if whole {
		lines = strings.Split(strings.ReplaceAll(description, "\r\n", "\n"), "\n")
	} else if first != description && first != "" {
		lines = []string{first + " …"}
	} else {
		lines = []string{first}
	}
	typeDetail := "summary"
	if detail == detailFull {
		typeDetail = "full"
	}
	input := "unknown"
	if t.Schema != nil {
		input = types.render(t.Schema, typeDetail, "input")
	}
	output := "unknown"
	if t.OutputSchema != nil {
		output = types.render(t.OutputSchema, typeDetail, "output")
	}
	var b strings.Builder
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("// ")
		b.WriteString(commentText(line))
	}
	if b.Len() > 0 {
		b.WriteByte('\n')
	}
	b.WriteString("tools.")
	b.WriteString(jsName(t.Name))
	b.WriteString("(args: ")
	b.WriteString(input)
	b.WriteString("): Promise<")
	b.WriteString(output)
	b.WriteString(">;")
	return b.String()
}

func brief(t Tool) string {
	schema := t.Schema
	if schema == nil {
		schema = map[string]any{}
	}
	req := requiredSet(schema)
	props, _ := schema["properties"].(map[string]any)
	names := sortedKeys(props)
	params := make([]string, 0, len(names))
	for _, name := range names {
		if req[name] {
			params = append(params, name)
		} else {
			params = append(params, name+"?")
		}
	}
	return jsName(t.Name) + "(" + strings.Join(params, ", ") + ") — " + firstSentence(strings.TrimSpace(t.Description))
}

func firstSentence(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	runes := []rune(text)
	for i, r := range runes {
		if r == '\n' {
			return strings.TrimSpace(string(runes[:i]))
		}
		if r == '.' {
			if i+1 >= len(runes) {
				return strings.TrimSpace(text)
			}
			if unicode.IsSpace(runes[i+1]) {
				return strings.TrimSpace(string(runes[:i+1]))
			}
		}
	}
	return text
}

func commentText(text string) string {
	return strings.ReplaceAll(text, "*/", "*\\/")
}

func propertyNote(property any, ctx *renderCtx) string {
	if ctx.notes == "none" {
		return ""
	}
	obj, ok := property.(map[string]any)
	if !ok {
		return ""
	}
	text, _ := obj["description"].(string)
	text = strings.Join(strings.Fields(text), " ")
	text = strings.TrimSuffix(text, ".")
	if text == "" {
		return ""
	}
	if ctx.notes == "short" && len(text) > noteChars {
		text = strings.TrimSpace(text[:noteChars-1]) + "…"
	}
	return " /* " + commentText(text) + " */"
}

func resolveSchemaRef(ref string, root any) any {
	if ref != "#" && !strings.HasPrefix(ref, "#/") {
		return nil
	}
	current := root
	path := strings.TrimPrefix(ref, "#/")
	if ref == "#" {
		return root
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "" {
			continue
		}
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return nil
		}
		key := strings.ReplaceAll(strings.ReplaceAll(decoded, "~1", "/"), "~0", "~")
		obj, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		next, ok := obj[key]
		if !ok {
			return nil
		}
		current = next
	}
	return current
}

func schemaText(schema, root any, parts *[]string, seen map[string]struct{}) {
	obj, ok := schema.(map[string]any)
	if !ok {
		return
	}
	if ref, _ := obj["$ref"].(string); ref != "" {
		if _, hit := seen[ref]; !hit {
			seen[ref] = struct{}{}
			if target := resolveSchemaRef(ref, root); target != nil {
				schemaText(target, root, parts, seen)
			}
		}
	}
	if desc, _ := obj["description"].(string); desc != "" {
		*parts = append(*parts, desc)
	}
	if props, ok := obj["properties"].(map[string]any); ok {
		for _, name := range sortedKeys(props) {
			*parts = append(*parts, name)
			schemaText(props[name], root, parts, seen)
		}
	}
	if items, ok := obj["items"]; ok {
		schemaText(items, root, parts, seen)
	}
	for _, key := range []string{"anyOf", "oneOf", "allOf"} {
		if variants, ok := obj[key].([]any); ok {
			for _, v := range variants {
				schemaText(v, root, parts, seen)
			}
		}
	}
}

func variantList(obj map[string]any) []any {
	if variants, ok := obj["anyOf"].([]any); ok {
		return variants
	}
	if variants, ok := obj["oneOf"].([]any); ok {
		return variants
	}
	return nil
}

func unionTypes(types []string) string {
	seen := map[string]struct{}{}
	var unique []string
	for _, t := range types {
		if t == "unknown" {
			return "unknown"
		}
		if _, ok := seen[t]; ok {
			continue
		}
		seen[t] = struct{}{}
		unique = append(unique, t)
	}
	if len(unique) == 0 {
		return "never"
	}
	return strings.Join(unique, " | ")
}

func jsonLiteral(v any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return "unknown"
	}
	return string(raw)
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func sameSchema(a, b any) bool {
	if a == nil || b == nil {
		return a == b
	}
	// Pointer identity is not available after JSON copies; compare marshaled form.
	left, err1 := json.Marshal(a)
	right, err2 := json.Marshal(b)
	return err1 == nil && err2 == nil && string(left) == string(right)
}

func isCompound(typ string) bool {
	depth := 0
	for i := 0; i < len(typ); i++ {
		c := typ[i]
		if c == '"' {
			for i++; i < len(typ) && typ[i] != '"'; i++ {
				if typ[i] == '\\' {
					i++
				}
			}
			continue
		}
		switch c {
		case '{', '(', '[', '<':
			depth++
		case '}', ')', ']', '>':
			depth--
		case '|', '&':
			if depth == 0 {
				return true
			}
		}
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	names := make([]string, 0, len(m))
	for name := range m {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
