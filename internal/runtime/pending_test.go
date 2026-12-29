package runtime

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/ext"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestPendingHelperProcess(_ *testing.T) {
	kind := os.Getenv("PIGO_PENDING_EXT")
	if kind == "" {
		return
	}
	schema := map[string]any{"type": "object"}
	_ = ext.Serve(ext.Handler{
		Name:   "pending-ext",
		Events: []string{"session_start"},
		OnEvent: func(event string, _ map[string]any) map[string]any {
			if event != "session_start" {
				return nil
			}
			ns := ext.Namespace{Name: "lab", Description: "Lab tools"}
			if err := ext.RegisterPendingNamespace(ns); err != nil {
				_ = ext.Notify(err.Error(), "error")
				return nil
			}
			switch kind {
			case "late":
				if err := ext.RegisterTool(ext.ToolDef{
					Name: "lab__run", Description: "run lab", Schema: schema,
					Exposure: "codemode", Namespace: "lab",
					Fn: func(context.Context, map[string]any) (string, bool) {
						return "ran", false
					},
				}); err != nil {
					_ = ext.SettlePendingNamespace("lab", err)
					return nil
				}
				_ = ext.SettlePendingNamespace("lab", nil)
			case "fail":
				_ = ext.SettlePendingNamespace("lab", pendingFail("connect refused"))
			}
			return nil
		},
	})
	os.Exit(0)
}

type pendingFail string

func (e pendingFail) Error() string { return string(e) }

func pendingEngine() *Engine {
	return &Engine{Tools: tools.NewRegistry()}
}

func pendingNames(t *testing.T, e *Engine) []string {
	t.Helper()
	got := e.HandleHostCall(nil, "getPendingNamespaces", nil)
	raw, _ := got["namespaces"].([]any)
	var names []string
	for _, item := range raw {
		m, _ := item.(map[string]any)
		name, _ := m["name"].(string)
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

func TestRegisterAndGetPendingNamespaces(t *testing.T) {
	e := pendingEngine()
	res := e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{
		"name": "lab", "description": "Lab tools", "aliases": []any{"laboratory"},
	})
	if res["ok"] != true {
		t.Fatalf("register=%v", res)
	}
	if got := strings.Join(pendingNames(t, e), ","); got != "lab" {
		t.Fatalf("pending=%v", got)
	}
	listed := e.HandleHostCall(nil, "getPendingNamespaces", nil)
	rows, _ := listed["namespaces"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows=%v", listed)
	}
	row, _ := rows[0].(map[string]any)
	if row["description"] != "Lab tools" {
		t.Fatalf("row=%v", row)
	}
}

func TestSettlePendingNamespaceReadyAndFailure(t *testing.T) {
	e := pendingEngine()
	e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab"})
	if res := e.HandleHostCall(nil, "settlePendingNamespace", map[string]any{"name": "lab"}); res["ok"] != true {
		t.Fatalf("settle=%v", res)
	}
	if got := pendingNames(t, e); len(got) != 0 {
		t.Fatalf("still pending=%v", got)
	}
	wait := e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab"})
	if wait["ok"] != true {
		t.Fatalf("wait after ready=%v", wait)
	}

	e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab"})
	e.HandleHostCall(nil, "settlePendingNamespace", map[string]any{"name": "lab", "error": "connect refused"})
	if got := pendingNames(t, e); len(got) != 0 {
		t.Fatalf("failed namespace still pending=%v", got)
	}
	wait = e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab"})
	if wait["ok"] == true || wait["error"] != "connect refused" {
		t.Fatalf("wait after failure=%v", wait)
	}
}

func TestPendingNamespaceReplaceSameName(t *testing.T) {
	e := pendingEngine()
	e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab", "description": "first"})
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab", "timeoutMs": 2000})
	}()
	time.Sleep(20 * time.Millisecond)
	e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab", "description": "second"})
	listed := e.HandleHostCall(nil, "getPendingNamespaces", nil)
	rows, _ := listed["namespaces"].([]any)
	if len(rows) != 1 {
		t.Fatalf("rows=%v", listed)
	}
	row, _ := rows[0].(map[string]any)
	if row["description"] != "second" {
		t.Fatalf("replace kept old declaration: %v", row)
	}
	e.HandleHostCall(nil, "settlePendingNamespace", map[string]any{"name": "lab"})
	select {
	case wait := <-done:
		if wait["ok"] != true {
			t.Fatalf("waiter after replace=%v", wait)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter stayed blocked after replacement settled")
	}
}

func TestWaitPendingNamespaceWakesOnSettle(t *testing.T) {
	e := pendingEngine()
	e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab"})
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab", "timeoutMs": 2000})
	}()
	time.Sleep(20 * time.Millisecond)
	e.HandleHostCall(nil, "settlePendingNamespace", map[string]any{"name": "lab", "error": "boom"})
	select {
	case wait := <-done:
		if wait["error"] != "boom" {
			t.Fatalf("wait=%v", wait)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter not woken")
	}
}

func TestPendingNamespacesAreSessionIsolated(t *testing.T) {
	a := pendingEngine()
	b := pendingEngine()
	a.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab"})
	if got := pendingNames(t, b); len(got) != 0 {
		t.Fatalf("other session saw %v", got)
	}
	if got := pendingNames(t, a); strings.Join(got, ",") != "lab" {
		t.Fatalf("owner pending=%v", got)
	}
}

func TestNewSessionWakesPendingWaiters(t *testing.T) {
	e := pendingEngine()
	e.HandleHostCall(nil, "registerPendingNamespace", map[string]any{"name": "lab"})
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab", "timeoutMs": 2000})
	}()
	time.Sleep(20 * time.Millisecond)
	if !e.NewSession("") {
		t.Fatal("new session cancelled")
	}
	select {
	case wait := <-done:
		if wait["ok"] == true {
			t.Fatalf("session change left waiter successful: %v", wait)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("session change left waiter blocked")
	}
}

func spawnPending(t *testing.T, kind string) *Engine {
	t.Helper()
	t.Setenv("PIGO_PENDING_EXT", kind)
	e, err := New(context.Background(), Options{
		Cwd:           t.TempDir(),
		AgentDir:      t.TempDir(),
		Offline:       true,
		NoSkills:      true,
		CLIExtensions: []string{os.Args[0] + " -test.run=^TestPendingHelperProcess$"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.Close() })
	return e
}

func TestLateRegisterToolInstallsIntoEngine(t *testing.T) {
	e := spawnPending(t, "late")
	if e.Tools == nil || !e.Tools.Has("lab__run") {
		t.Fatal("late tool was not installed")
	}
	if got := pendingNames(t, e); len(got) != 0 {
		t.Fatalf("pending after late register=%v", got)
	}
	out, isErr := e.Tools.Execute(context.Background(), "lab__run", map[string]any{})
	if isErr || out != "ran" {
		t.Fatalf("call=%q err=%v", out, isErr)
	}
}

func TestReloadClearsPendingAndWakesWaiters(t *testing.T) {
	e := spawnPending(t, "hold")
	if got := pendingNames(t, e); strings.Join(got, ",") != "lab" {
		t.Fatalf("pending before reload=%v", got)
	}
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab", "timeoutMs": 3000})
	}()
	time.Sleep(20 * time.Millisecond)
	if err := e.Reload(); err != nil {
		t.Fatal(err)
	}
	select {
	case wait := <-done:
		if wait["ok"] == true {
			t.Fatalf("reload left waiter successful: %v", wait)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reload left waiter blocked")
	}
}

func TestHostExitWakesPendingWaiters(t *testing.T) {
	e := spawnPending(t, "hold")
	if len(e.Hosts) == 0 {
		t.Fatal("extension did not start")
	}
	done := make(chan map[string]any, 1)
	go func() {
		done <- e.HandleHostCall(nil, "waitPendingNamespace", map[string]any{"name": "lab", "timeoutMs": 3000})
	}()
	time.Sleep(20 * time.Millisecond)
	_ = e.Hosts[0].Close()
	select {
	case wait := <-done:
		if wait["ok"] == true {
			t.Fatalf("exit left waiter successful: %v", wait)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("exit left waiter blocked")
	}
	if got := pendingNames(t, e); len(got) != 0 {
		t.Fatalf("pending after exit=%v", got)
	}
}
