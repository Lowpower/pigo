package codescript

import (
	"context"
	"strings"
	"testing"
	"time"
)

func pendingLookupEnv(tools *[]Tool, pending *[]Namespace, wait func(context.Context, string) error) Env {
	ready := []Namespace{{Name: "lab", Aliases: []string{"laboratory"}}}
	return Env{
		Tools:      *tools,
		Namespaces: ready,
		Pending:    *pending,
		Refresh: func() Env {
			return Env{Tools: *tools, Namespaces: ready, Pending: *pending}
		},
		WaitPending: wait,
	}
}

func TestGlobalSearchListsConnectingWithoutWait(t *testing.T) {
	tools := []Tool{{Name: "read", Description: "read files"}}
	pending := []Namespace{{Name: "lab", Aliases: []string{"laboratory"}}}
	env := pendingLookupEnv(&tools, &pending, func(context.Context, string) error {
		t.Fatal("global search waited")
		return nil
	})
	start := time.Now()
	res, err := Run(context.Background(), `
		const found = await searchTools("read");
		const text = await api({query: "read files"});
		return JSON.stringify({name: found[0].name, connecting: found.connecting, text});
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("global search waited: %s", time.Since(start))
	}
	if !strings.Contains(res.Value, `"connecting":["lab"]`) {
		t.Fatalf("searchTools connecting %s", res.Value)
	}
	if !strings.Contains(res.Value, "// connecting: lab") {
		t.Fatalf("api connecting %s", res.Value)
	}
}

func TestNamedLookupWaitsForNamespace(t *testing.T) {
	tools := []Tool{{Name: "read", Description: "read files"}}
	pending := []Namespace{{Name: "lab", Aliases: []string{"laboratory"}}}
	ready := make(chan struct{})
	env := pendingLookupEnv(&tools, &pending, func(ctx context.Context, name string) error {
		if PendingNamespaceFor(pending, name) == "" {
			return nil
		}
		select {
		case <-ready:
			tools = []Tool{
				{Name: "read", Description: "read files"},
				{Name: "lab__run", Namespace: "lab", Description: "run lab"},
			}
			pending = nil
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(ready)
	}()
	res, err := Run(context.Background(), `
		const ns = await describeNamespace("laboratory");
		const tool = await describeTool("lab.run");
		const scoped = await searchTools("run", {namespace: "lab"});
		const text = await api("lab");
		return [ns.tools[0].name, tool.declaration, scoped[0].name, text].join("|");
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Value, "lab__run") || !strings.Contains(res.Value, "run lab") {
		t.Fatalf("named lookup %q", res.Value)
	}
}

func TestGlobalSearchListsConnectingMCP(t *testing.T) {
	tools := []Tool{{Name: "read", Description: "read files"}}
	pending := []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}}}
	env := pendingLookupEnv(&tools, &pending, func(context.Context, string) error {
		t.Fatal("global search waited")
		return nil
	})
	start := time.Now()
	res, err := Run(context.Background(), `
		const found = await searchTools("read");
		const text = await api({query: "read files"});
		return JSON.stringify({connecting: found.connecting, text});
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("global search waited: %s", time.Since(start))
	}
	if !strings.Contains(res.Value, `"connecting":["mcp__slow"]`) {
		t.Fatalf("searchTools connecting %s", res.Value)
	}
	if !strings.Contains(res.Value, "// connecting: mcp__slow") {
		t.Fatalf("api connecting %s", res.Value)
	}
}

func TestNamedLookupWaitsForMCPAlias(t *testing.T) {
	tools := []Tool{{Name: "read", Description: "read files"}}
	pending := []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}}}
	ready := make(chan struct{})
	env := pendingLookupEnv(&tools, &pending, func(ctx context.Context, name string) error {
		if PendingNamespaceFor(pending, name) == "" {
			return nil
		}
		select {
		case <-ready:
			tools = []Tool{
				{Name: "read", Description: "read files"},
				{Name: "mcp__slow__ping", Namespace: "mcp__slow", Description: "ping"},
			}
			pending = nil
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	go func() {
		time.Sleep(20 * time.Millisecond)
		close(ready)
	}()
	res, err := Run(context.Background(), `
		const ns = await describeNamespace("slow");
		const tool = await describeTool("slow.ping");
		const text = await api("slow");
		return [ns.tools[0].name, tool.declaration, text].join("|");
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Value, "mcp__slow__ping") || !strings.Contains(res.Value, "ping") {
		t.Fatalf("named lookup %q", res.Value)
	}
}

func TestNamedLookupTimeoutError(t *testing.T) {
	tools := []Tool{{Name: "read", Description: "read files"}}
	pending := []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}}}
	env := pendingLookupEnv(&tools, &pending, func(context.Context, string) error {
		return context.DeadlineExceeded
	})
	_, err := Run(context.Background(), `return await api("slow")`, env)
	if err == nil || (err != context.DeadlineExceeded && !strings.Contains(err.Error(), "deadline")) {
		t.Fatalf("timeout %v", err)
	}
}

func TestNamedLookupMissingAfterReady(t *testing.T) {
	tools := []Tool{{Name: "read", Description: "read files"}}
	pending := []Namespace{{Name: "lab"}}
	env := pendingLookupEnv(&tools, &pending, func(context.Context, string) error {
		pending = nil
		return nil
	})
	_, err := Run(context.Background(), `return await describeTool("lab.run")`, env)
	if err == nil || !strings.Contains(err.Error(), "unknown tool: lab.run") {
		t.Fatalf("err %v", err)
	}
}
