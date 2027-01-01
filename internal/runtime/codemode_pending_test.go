package runtime

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestCodemodeCallsPendingToolAfterWait(t *testing.T) {
	e := &Engine{
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
		Tools: tools.NewRegistry(codeTool{}),
	}
	e.Tools.Upsert(codeTool{engine: e})
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab", Aliases: []string{"laboratory"}}); err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	var ran atomic.Bool
	ctx := agent.WithToolEmitter(context.Background(), func(ev agent.Event) bool {
		if ev.Type == agent.EventToolStart && ev.ParentToolCallID == "call-1" {
			select {
			case <-started:
			default:
				close(started)
			}
		}
		return true
	})
	go func() {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			return
		}
		if ran.Load() {
			return
		}
		e.Tools.Upsert(fnTool{
			name: "lab__run", schema: objectSchema(),
			fn: func(context.Context, map[string]any) (string, bool) {
				ran.Store(true)
				return "ran", false
			},
		})
		_ = e.SettlePendingNamespace(nil, "lab", "")
	}()

	out, isErr := e.Executor().Execute(ctx, agent.ToolCall{
		ID: "call-1", Name: "codemode",
		Args: map[string]any{"code": `return await tools.lab.run({})`},
	})
	if isErr || !strings.Contains(out, "ran") {
		t.Fatalf("script = %q err %v", out, isErr)
	}
	if !ran.Load() {
		t.Fatal("pending tool did not run")
	}
	meta := e.takeResultMeta(agent.ToolCall{ID: "call-1"})
	if meta.Nested == nil || len(meta.Nested.Calls) != 1 {
		t.Fatalf("nested = %+v", meta.Nested)
	}
}

func TestCodemodePendingCallCancel(t *testing.T) {
	e := &Engine{
		Opts:  Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
		Tools: tools.NewRegistry(),
	}
	e.Tools.Upsert(codeTool{engine: e})
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	out, isErr := codeTool{engine: e}.Execute(ctx, map[string]any{
		"code": `return await tools.lab__run({})`,
	})
	if !isErr || (!strings.Contains(out, "canceled") && !strings.Contains(out, "cancelled")) {
		t.Fatalf("cancel = %q err %v", out, isErr)
	}
}

func TestCodemodeLocalCallSkipsPendingWait(t *testing.T) {
	e := &Engine{
		Opts: Options{Cwd: t.TempDir(), Config: config.Config{Model: "x", Provider: "mock"}},
		Tools: tools.NewRegistry(fnTool{
			name: "ready", schema: objectSchema(),
			fn: func(context.Context, map[string]any) (string, bool) {
				return "ok", false
			},
		}),
	}
	e.Tools.Upsert(codeTool{engine: e})
	if err := e.RegisterPendingNamespace(nil, PendingNamespace{Name: "lab"}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `return await tools.ready({})`,
	})
	if isErr || !strings.Contains(out, "ok") {
		t.Fatalf("local = %q err %v", out, isErr)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("local script waited: %s", time.Since(start))
	}
}
