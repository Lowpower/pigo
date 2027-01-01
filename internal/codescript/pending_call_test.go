package codescript

import (
	"context"
	"strings"
	"testing"
)

func TestScriptCallsPendingNamespace(t *testing.T) {
	var called []string
	tools := []Tool{{Name: "ready"}}
	pending := []Namespace{{Name: "lab", Aliases: []string{"laboratory"}}}
	env := Env{
		Tools:   tools,
		Pending: pending,
		Refresh: func() Env {
			return Env{Tools: tools, Pending: pending}
		},
		Exec: func(_ context.Context, name string, _ map[string]any) (string, bool) {
			called = append(called, name)
			if name == "ready" {
				return "ready", false
			}
			tools = []Tool{{Name: "ready"}, {Name: "lab__run", Namespace: "lab"}}
			pending = nil
			return "ran", false
		},
	}
	res, err := Run(context.Background(), `
		await tools.ready({});
		const first = await tools.lab.run({});
		const second = await tools.lab.run({});
		return first + ":" + second;
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "ran:ran" {
		t.Fatalf("value %q", res.Value)
	}
	if len(called) < 2 || called[0] != "ready" {
		t.Fatalf("called %v", called)
	}
}

func TestScriptPendingFullName(t *testing.T) {
	var called string
	env := Env{
		Pending: []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}}},
		Exec: func(_ context.Context, name string, _ map[string]any) (string, bool) {
			called = name
			return "pong", false
		},
	}
	res, err := Run(context.Background(), `return await tools.slow.ping({})`, env)
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "pong" || called == "" {
		t.Fatalf("called %q value %q", called, res.Value)
	}
}

func TestScriptUnknownStillMissingWithPending(t *testing.T) {
	_, err := Run(context.Background(), `await tools.bsh({})`, Env{
		Tools:   []Tool{{Name: "bash"}},
		Pending: []Namespace{{Name: "lab"}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			t.Fatal("unknown tool ran")
			return "", true
		},
	})
	if err == nil || !strings.Contains(err.Error(), "tools.bash") {
		t.Fatalf("err %v", err)
	}
}
