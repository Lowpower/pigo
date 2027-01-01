package codescript

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPendingNamespaceCallReachesHost(t *testing.T) {
	var called string
	res, err := Run(context.Background(), `return await tools.slow.ping({})`, Env{
		Namespaces: []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}, Pending: true}},
		Exec: func(_ context.Context, name string, _ map[string]any) (string, bool) {
			called = name
			return "pong", false
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if called != "slow__ping" || res.Value != "pong" {
		t.Fatalf("called %q value %q", called, res.Value)
	}
}

func TestNamedLookupWaitsForPendingNamespace(t *testing.T) {
	var waited []string
	ready := false
	_, err := Run(context.Background(), `return await api("slow")`, Env{
		Namespaces: []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}, Pending: true}},
		WaitPending: func(_ context.Context, name string) error {
			waited = append(waited, name)
			ready = true
			return nil
		},
		Refresh: func() ([]Tool, []Namespace) {
			if !ready {
				return nil, []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}, Pending: true}}
			}
			return []Tool{{Name: "mcp__slow__ping", Namespace: "mcp__slow", Description: "ping"}},
				[]Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(waited, ",") != "mcp__slow" {
		t.Fatalf("waited %v", waited)
	}
}

func TestGlobalSearchListsConnectingWithoutWait(t *testing.T) {
	start := time.Now()
	res, err := Run(context.Background(), `return await api({query: "ping"})`, Env{
		Tools:      []Tool{{Name: "read", Description: "read files"}},
		Namespaces: []Namespace{{Name: "mcp__slow", Aliases: []string{"slow"}, Pending: true}},
		WaitPending: func(context.Context, string) error {
			t.Fatal("global search waited")
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("global search took %s", time.Since(start))
	}
	if !strings.Contains(res.Value, "still connecting: mcp__slow") {
		t.Fatalf("search = %q", res.Value)
	}
}
