package runtime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/tools"
)

func lookupEngine(t *testing.T) *Engine {
	t.Helper()
	e := &Engine{
		Opts: Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
		Tools: tools.NewRegistry(fnTool{
			name: "read", desc: "read files", schema: objectSchema(),
			fn: func(context.Context, map[string]any) (string, bool) { return "ok", false },
		}),
	}
	e.Tools.Upsert(codeTool{engine: e})
	return e
}

func TestCodemodeGlobalSearchListsConnecting(t *testing.T) {
	e := lookupEngine(t)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab", Aliases: []string{"laboratory"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "mcp__slow", Aliases: []string{"slow"}}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `
			const found = await searchTools("read");
			const text = await api({query: "read files"});
			return JSON.stringify({connecting: found.connecting, text});
		`,
	})
	if isErr {
		t.Fatalf("search = %q", out)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("global search waited: %s", time.Since(start))
	}
	if !strings.Contains(out, "lab") || !strings.Contains(out, "mcp__slow") || !strings.Contains(out, "connecting") {
		t.Fatalf("connecting missing: %s", out)
	}
}

func TestCodemodeNamedLookupWaits(t *testing.T) {
	e := lookupEngine(t)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab", Aliases: []string{"laboratory"}}); err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(30 * time.Millisecond)
		e.Tools.Upsert(fnTool{
			name: "lab__run", desc: "run lab", schema: objectSchema(),
			fn: func(context.Context, map[string]any) (string, bool) { return "ran", false },
		})
		_ = e.SettlePendingNamespace(nil, "lab", "")
	}()
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `
			const ns = await describeNamespace("laboratory");
			const tool = await describeTool("lab.run");
			const scoped = await searchTools("run", {namespace: "lab"});
			const text = await api("lab");
			const later = await tools.lab.run({});
			return [ns.tools[0].name, !!tool, scoped[0].name, text, later].join("|");
		`,
	})
	if isErr || !strings.Contains(out, "lab__run") || !strings.Contains(out, "ran") {
		t.Fatalf("named lookup = %q err %v", out, isErr)
	}
}

func TestCodemodeNamedLookupFailure(t *testing.T) {
	e := lookupEngine(t)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	if err := e.SettlePendingNamespace(nil, "lab", "connect refused"); err != nil {
		t.Fatal(err)
	}
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `return await describeNamespace("lab")`,
	})
	if !isErr || !strings.Contains(out, "connect refused") {
		t.Fatalf("failure = %q err %v", out, isErr)
	}
}

func TestCodemodeNamedLookupMissingTool(t *testing.T) {
	e := lookupEngine(t)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	type result struct {
		out   string
		isErr bool
	}
	done := make(chan result, 1)
	go func() {
		out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
			"code": `return await describeTool("lab.run")`,
		})
		done <- result{out: out, isErr: isErr}
	}()
	started := time.Now()
	for time.Since(started) < 200*time.Millisecond {
		select {
		case got := <-done:
			t.Fatalf("lookup finished before settle: %q err %v", got.out, got.isErr)
		default:
		}
		if !pendingHas(e, "lab") {
			t.Fatal("namespace settled before the lookup waited")
		}
		time.Sleep(10 * time.Millisecond)
	}
	select {
	case got := <-done:
		t.Fatalf("lookup finished before settle: %q err %v", got.out, got.isErr)
	default:
	}
	if !pendingHas(e, "lab") {
		t.Fatal("namespace settled before the lookup waited")
	}
	if err := e.SettlePendingNamespace(nil, "lab", ""); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if !got.isErr || !strings.Contains(got.out, "unknown tool: lab.run") {
		t.Fatalf("missing = %q err %v", got.out, got.isErr)
	}
}

func TestCodemodeNamedLookupCancel(t *testing.T) {
	e := lookupEngine(t)
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	out, isErr := codeTool{engine: e}.Execute(ctx, map[string]any{
		"code": `return await api("lab")`,
	})
	if !isErr || (!strings.Contains(out, "canceled") && !strings.Contains(out, "cancelled")) {
		t.Fatalf("cancel = %q err %v", out, isErr)
	}
}
