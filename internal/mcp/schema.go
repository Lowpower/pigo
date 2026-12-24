package mcp

import (
	"regexp"
	"strings"
)

// propertyName is the set every provider accepts. Anthropic rejects a whole
// request when a tool schema uses another name, such as $vectorSearch.
var propertyName = regexp.MustCompile(`^[a-zA-Z0-9_.-]{1,64}$`)

// InputSchemaDeclarable reports whether every property name in schema, at any
// depth, is one LLM tool APIs accept. A tool with another name cannot be
// declared to the model. enum, const, default, and examples hold data, not
// property names.
func InputSchemaDeclarable(schema any) bool {
	switch node := schema.(type) {
	case []any:
		for _, item := range node {
			if !InputSchemaDeclarable(item) {
				return false
			}
		}
		return true
	case []map[string]any:
		for _, item := range node {
			if !InputSchemaDeclarable(item) {
				return false
			}
		}
		return true
	case map[string]any:
		for key, value := range node {
			if key == "properties" {
				props, ok := value.(map[string]any)
				if !ok {
					if !InputSchemaDeclarable(value) {
						return false
					}
					continue
				}
				for name, property := range props {
					if !propertyName.MatchString(name) || !InputSchemaDeclarable(property) {
						return false
					}
				}
				continue
			}
			switch key {
			case "const", "enum", "default", "examples":
				continue
			}
			if !InputSchemaDeclarable(value) {
				return false
			}
		}
		return true
	default:
		return true
	}
}

// DeclaredExposure is the exposure used when registering one MCP tool.
// Direct and model-only tools whose property names providers reject become
// codemode tools: scripts can still call them, and they are never declared.
func DeclaredExposure(configured string, schema map[string]any) string {
	switch configured {
	case "direct", "model-only":
		if !InputSchemaDeclarable(schema) {
			return "codemode"
		}
	}
	return configured
}

// UndeclarableNote names tools that stay off the model tool list because a
// provider would reject their parameter names.
func UndeclarableNote(cfg Config, tools []ToolSpec) string {
	var names []string
	for _, tool := range tools {
		if tool.Remote == "" || InputSchemaDeclarable(tool.Schema) {
			continue
		}
		switch cfg.ExposureFor(tool.Remote) {
		case "hidden":
			continue
		}
		names = append(names, tool.Remote)
	}
	if len(names) == 0 {
		return ""
	}
	return strings.Join(names, ", ") + " only reachable from codemode (parameter names providers reject)"
}
