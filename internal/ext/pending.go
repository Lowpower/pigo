package ext

import (
	"errors"

	"github.com/Lowpower/pigo/internal/protocol"
)

// Namespace is a group of tools, such as the tools of one server.
type Namespace struct {
	Name         string
	Description  string
	Instructions string
	Aliases      []string
}

// RegisterPendingNamespace declares a namespace whose tools are still coming.
// Call it from a tool, command, shortcut, or event handler, not during handshake.
// Declaring the same name again replaces the earlier declaration.
func RegisterPendingNamespace(ns Namespace) error {
	if ns.Name == "" {
		return errors.New("ext: pending namespace name is required")
	}
	args := map[string]any{"name": ns.Name}
	if ns.Description != "" {
		args["description"] = ns.Description
	}
	if ns.Instructions != "" {
		args["instructions"] = ns.Instructions
	}
	if len(ns.Aliases) > 0 {
		aliases := make([]any, len(ns.Aliases))
		for i, a := range ns.Aliases {
			aliases[i] = a
		}
		args["aliases"] = aliases
	}
	_, err := HostCall("registerPendingNamespace", args)
	return err
}

// SettlePendingNamespace marks a pending namespace ready. A non-nil err records
// why its tools will not come.
func SettlePendingNamespace(name string, err error) error {
	if name == "" {
		return errors.New("ext: pending namespace name is required")
	}
	args := map[string]any{"name": name}
	if err != nil {
		args["error"] = err.Error()
	}
	_, callErr := HostCall("settlePendingNamespace", args)
	return callErr
}

// GetPendingNamespaces returns the namespaces still waiting for their tools.
func GetPendingNamespaces() ([]Namespace, error) {
	res, err := HostCall("getPendingNamespaces", nil)
	if err != nil {
		return nil, err
	}
	raw, _ := res["namespaces"].([]any)
	out := make([]Namespace, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		if m == nil {
			continue
		}
		ns := Namespace{
			Name:         stringField(m, "name"),
			Description:  stringField(m, "description"),
			Instructions: stringField(m, "instructions"),
		}
		switch aliases := m["aliases"].(type) {
		case []any:
			for _, a := range aliases {
				if s, ok := a.(string); ok && s != "" {
					ns.Aliases = append(ns.Aliases, s)
				}
			}
		case []string:
			ns.Aliases = append([]string(nil), aliases...)
		}
		if ns.Name != "" {
			out = append(out, ns)
		}
	}
	return out, nil
}

// RegisterTool registers a tool after the handshake. The host installs it into
// the session tool list. Schema must be an object JSON Schema.
func RegisterTool(t ToolDef) error {
	if err := checkToolSchema(t.Name, t.Schema); err != nil {
		return err
	}
	if err := writeOut(protocol.Message{
		Type: protocol.TypeRegisterTool, Name: t.Name, Description: t.Description, Schema: t.Schema,
		Exposure: t.Exposure, Namespace: t.Namespace, Aliases: t.Aliases,
		Annotations: t.Annotations, OutputSchema: t.OutputSchema, ReachesTools: t.ReachesTools,
		PromptSnippet: t.PromptSnippet, PromptGuidelines: t.PromptGuidelines,
	}); err != nil {
		return err
	}
	runtime.mu.Lock()
	if runtime.tools == nil {
		runtime.tools = map[string]ToolDef{}
	}
	runtime.tools[t.Name] = t
	runtime.mu.Unlock()
	return nil
}

func lookupServeTool(name string) (ToolDef, bool) {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	t, ok := runtime.tools[name]
	return t, ok
}

func rememberServeTool(t ToolDef) {
	runtime.mu.Lock()
	if runtime.tools == nil {
		runtime.tools = map[string]ToolDef{}
	}
	runtime.tools[t.Name] = t
	runtime.mu.Unlock()
}
