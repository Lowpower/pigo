package codescript

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Lowpower/pigo/internal/codemode"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestMain(m *testing.M) {
	codemode.DispatchWorker()
	os.Exit(m.Run())
}

func TestScriptBashStdout(t *testing.T) {
	reg := tools.NewBuiltins(tools.Options{})
	res, err := Run(context.Background(), `await tools.bash({command:"printf hi"})`, Env{
		Tools: []Tool{{Name: "bash", Description: "run a command"}},
		Exec: func(ctx context.Context, name string, args map[string]any) (string, bool) {
			return reg.Execute(ctx, name, args)
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(res.Value, "hi") {
		t.Fatalf("stdout %q", res.Value)
	}
}

func TestScriptUnknownToolSuggests(t *testing.T) {
	_, err := Run(context.Background(), `await tools.bsh({})`, Env{
		Tools: []Tool{{Name: "bash"}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			t.Fatal("unknown tool ran")
			return "", true
		},
	})
	if err == nil || !strings.Contains(err.Error(), "tools.bash") {
		t.Fatalf("err %v", err)
	}
}

func TestScriptUniqueToolCall(t *testing.T) {
	var called string
	res, err := Run(context.Background(), `return await tools.Bash({command:"ok"})`, Env{
		Tools: []Tool{{Name: "bash"}},
		Exec: func(_ context.Context, name string, args map[string]any) (string, bool) {
			called = name
			if args["command"] != "ok" {
				t.Fatalf("args %#v", args)
			}
			return "ran", false
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if called != "bash" || res.Value != "ran" {
		t.Fatalf("called %q value %q", called, res.Value)
	}
}

func TestScriptAmbiguousToolCall(t *testing.T) {
	_, err := Run(context.Background(), `await tools.deletefile({})`, Env{
		Tools: []Tool{{Name: "deleteFile"}, {Name: "delete_file"}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			t.Fatal("ambiguous tool ran")
			return "", true
		},
	})
	if err == nil {
		t.Fatal("ambiguous call succeeded")
	}
}

func TestScriptDescribeNamespace(t *testing.T) {
	env := Env{
		Namespaces: []Namespace{{Name: "dev-radius", Description: "docs", Aliases: []string{"radius"}}},
		Tools:      []Tool{{Name: "mcp__dev-radius__search", Description: "find", Namespace: "dev-radius"}},
	}
	res, err := Run(context.Background(), `
		const a = await describeNamespace("mcp__dev-radius");
		const b = await describeNamespace("dev_radius");
		const c = await describeNamespace("radius");
		return a.name === "dev-radius" && JSON.stringify(a) === JSON.stringify(b) && a.name === c.name && a.tools[0].name === "mcp__dev-radius__search";
	`, env)
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "true" {
		t.Fatalf("value %q", res.Value)
	}
}

func TestScriptDescribeToolDeclaration(t *testing.T) {
	res, err := Run(context.Background(), `const d = await describeTool("search"); return d.declaration;`, Env{
		Tools: []Tool{{
			Name:      "mcp__dev-radius__search",
			Aliases:   []string{"search"},
			Namespace: "dev-radius",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{"type": "integer", "minimum": 1},
				},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Value, "@integer") || !strings.Contains(res.Value, "@minimum 1") || strings.Contains(res.Value, "CallToolResult") {
		t.Fatalf("declaration %s", res.Value)
	}
}

func TestScriptCallsOverlap(t *testing.T) {
	var mu sync.Mutex
	var releases []chan struct{}
	entered := make(chan struct{}, 2)
	exec := func(context.Context, string, map[string]any) (string, bool) {
		ch := make(chan struct{})
		mu.Lock()
		releases = append(releases, ch)
		mu.Unlock()
		entered <- struct{}{}
		<-ch
		return "ok", false
	}
	done := make(chan struct{})
	var res Result
	var err error
	go func() {
		defer close(done)
		res, err = Run(context.Background(), `const both = await Promise.all([tools.one({}), tools.two({})]); return both.join("");`, Env{
			Tools: []Tool{{Name: "one"}, {Name: "two"}},
			Exec:  exec,
		})
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-time.After(20 * time.Second):
			t.Fatal("calls did not overlap")
		}
	}
	mu.Lock()
	for _, ch := range releases {
		close(ch)
	}
	mu.Unlock()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("script did not finish")
	}
	if err != nil || res.Value != "okok" {
		t.Fatalf("got %q err %v", res.Value, err)
	}
}

func TestScriptSchemaObjectResolves(t *testing.T) {
	res, err := Run(context.Background(), `const r = await tools.typed({}); return r.exit_code`, Env{
		Tools: []Tool{{Name: "typed", OutputSchema: map[string]any{"type": "object"}}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			return `{"output":"bye","truncated":false,"exit_code":3,"wall_time_seconds":0.1}`, true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "3" {
		t.Fatalf("value %q", res.Value)
	}
}

func TestScriptSchemaFailureResolves(t *testing.T) {
	res, err := Run(context.Background(), `return await tools.typed({})`, Env{
		Tools: []Tool{{Name: "typed", OutputSchema: map[string]any{"type": "object"}}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			return "exit 1", true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "exit 1" {
		t.Fatalf("value %q", res.Value)
	}
}

func TestResourceToolPlainErrorRejects(t *testing.T) {
	_, err := Run(context.Background(), `await tools.read_mcp_resource({server:"missing", uri:"file:///x"})`, Env{
		Tools: []Tool{{
			Name:         "read_mcp_resource",
			OutputSchema: map[string]any{"type": "object"},
		}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			return `MCP server "missing" has no resources`, true
		},
	})
	if err == nil || !strings.Contains(err.Error(), "has no resources") {
		t.Fatalf("err %v", err)
	}
}

func TestScriptPlainFailureRejects(t *testing.T) {
	_, err := Run(context.Background(), `await tools.bash({})`, Env{
		Tools: []Tool{{Name: "bash"}},
		Exec: func(context.Context, string, map[string]any) (string, bool) {
			return "command is required", true
		},
	})
	if err == nil || !strings.Contains(err.Error(), "command is required") {
		t.Fatalf("err %v", err)
	}
}

func TestScriptStoreLoadAndConsole(t *testing.T) {
	store := &Store{}
	env := Env{Store: store}
	if _, err := Run(context.Background(), `await store("k", {n: 1}); text("hello"); console.log("line"); return "done";`, env); err != nil {
		t.Fatal(err)
	}
	res, err := Run(context.Background(), `const v = await load("k"); return v.n;`, env)
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "1" {
		t.Fatalf("loaded %q", res.Value)
	}
	raw, ok := store.Get("k")
	if !ok || !strings.Contains(string(raw), `"n"`) {
		t.Fatalf("stored %s", raw)
	}
}

func TestScriptCollectsOutput(t *testing.T) {
	res, err := Run(context.Background(), `await text("hello"); await console.log("line"); await image({type:"image", data:"`+png1x1+`", mimeType:"image/png"}); return "done";`, Env{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if len(res.Images) == 1 {
			_ = os.Remove(res.Images[0].Path)
		}
	})
	if res.Value != "done" || len(res.Texts) != 1 || res.Texts[0] != "hello" || len(res.Console) != 1 || !strings.Contains(res.Console[0], "line") || len(res.Images) != 1 {
		t.Fatalf("%#v", res)
	}
	info, err := os.Stat(res.Images[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", info.Mode().Perm())
	}
	out := renderedText(res.Render())
	if !strings.Contains(out, "==> text 1/2 <==") || !strings.Contains(out, "<console_output>") || !strings.Contains(out, res.Images[0].Path) {
		t.Fatalf("render %s", out)
	}
}

func renderedText(raw string) string {
	var obj struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal([]byte(raw), &obj) != nil || len(obj.Content) == 0 {
		return raw
	}
	var b strings.Builder
	for _, block := range obj.Content {
		if block.Type != "text" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(block.Text)
	}
	return b.String()
}

func TestScriptModels(t *testing.T) {
	res, err := Run(context.Background(), `
		const missing = await models.getModelOfType("chat", "nope", "nope");
		const imgs = await models.generateImages({provider:"x", id:"y"}, {});
		const rows = await models.getModelsOfType("chat", "local");
		const avail = await models.getAvailableOfType("chat", "local");
		return missing === null && imgs.stopReason === "error" && rows.length === 1 && rows[0].id === "m" && avail.length === 1 && avail[0].id === "m";
	`, Env{
		Models: func(typ, provider string) ([]ModelInfo, error) {
			if typ != "chat" || provider != "local" {
				return nil, nil
			}
			return []ModelInfo{{Type: "chat", Provider: "local", ID: "m", Name: "M", API: "openai", Input: []string{"text"}}}, nil
		},
		ModelsOfType: func(typ, provider string) ([]ModelInfo, error) {
			if typ != "chat" || provider != "local" {
				return nil, nil
			}
			return []ModelInfo{{Type: "chat", Provider: "local", ID: "m", Name: "M", API: "openai", Input: []string{"text"}}}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "true" {
		t.Fatalf("value %q", res.Value)
	}
}

func TestScriptGenerateImages(t *testing.T) {
	var got map[string]any
	res, err := Run(context.Background(), `
		const out = await models.generateImages({provider:"openrouter", id:"pic"}, {prompt:"a cube"});
		await image(out.images[0]);
		return out.stopReason;
	`, Env{
		GenerateImages: func(_ context.Context, args map[string]any) map[string]any {
			got = args
			return map[string]any{
				"stopReason": "stop",
				"images":     []any{map[string]any{"type": "image", "data": png1x1, "mimeType": "image/png"}},
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "stop" || len(res.Images) != 1 || res.Images[0].MimeType != "image/png" {
		t.Fatalf("value %q images %+v", res.Value, res.Images)
	}
	ctx, _ := got["context"].(map[string]any)
	model, _ := got["model"].(map[string]any)
	if ctx["prompt"] != "a cube" || model["id"] != "pic" {
		t.Fatalf("args = %#v", got)
	}
	t.Cleanup(func() {
		for _, img := range res.Images {
			_ = os.Remove(img.Path)
		}
	})
}

func TestScriptSearchTools(t *testing.T) {
	res, err := Run(context.Background(), `const found = await searchTools("read", {limit: 1}); return found[0].name;`, Env{
		Tools: []Tool{{Name: "read", Description: "read files"}, {Name: "bash", Description: "shell"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "read" {
		t.Fatalf("found %q", res.Value)
	}
}

func TestScriptAllToolsIncludesGuidelines(t *testing.T) {
	res, err := Run(context.Background(), `
		const read = ALL_TOOLS.find((tool) => tool.name === "read");
		return ALL_TOOLS.map((tool) => tool.name).join(",") + "\n" + read.description;
	`, Env{
		Tools: []Tool{
			{Name: "read", Description: "Read files", Guidelines: []string{"Use read to examine files instead of cat or sed."}},
			{Name: "bash", Description: "shell"},
			{Name: "codemode", Description: "scripts"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Value, "read") || !strings.Contains(res.Value, "bash") || strings.Contains(res.Value, "codemode") {
		t.Fatalf("names %q", res.Value)
	}
	if !strings.Contains(res.Value, "Use read to examine files instead of cat or sed.") {
		t.Fatalf("description %q", res.Value)
	}
}

func TestScriptExitDropsTheReturnValue(t *testing.T) {
	res, err := Run(context.Background(), `
		await text("kept");
		exit();
		return "nope";
	`, Env{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "" || len(res.Texts) != 1 || res.Texts[0] != "kept" {
		t.Fatalf("%#v", res)
	}
	caught, err := Run(context.Background(), `
		try { await exit(); } catch (e) {}
		return "later";
	`, Env{})
	if err != nil {
		t.Fatal(err)
	}
	if caught.Value != "" {
		t.Fatalf("caught value %q", caught.Value)
	}
}

func TestScriptClassifyUnknownDoesNotCall(t *testing.T) {
	var calls int
	_, err := Run(context.Background(), `await models.classify({provider:"x", id:"y"}, {});`, Env{
		ModelOfType: func(string, string, string) (ModelInfo, bool, error) {
			return ModelInfo{}, false, nil
		},
		Classify: func(context.Context, map[string]any) map[string]any {
			calls++
			return map[string]any{"stopReason": "stop"}
		},
	})
	if err == nil || !strings.Contains(err.Error(), "unknown classifier x/y") || calls != 0 {
		t.Fatalf("err %v calls %d", err, calls)
	}
	_, err = Run(context.Background(), `await models.classify({}, {});`, Env{
		ModelOfType: func(string, string, string) (ModelInfo, bool, error) {
			return ModelInfo{}, true, nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "provider and id") {
		t.Fatalf("missing model: %v", err)
	}
}

func TestScriptClassifyReturnsProviderError(t *testing.T) {
	var got map[string]any
	res, err := Run(context.Background(), `
		const row = await models.classify({provider:"p", id:"m"}, {
			state: {text: "hi"},
			questions: {q: {type: "bool"}},
			images: [{data: "abc", mimeType: "image/png"}]
		});
		return row.stopReason + ":" + row.errorMessage;
	`, Env{
		ModelOfType: func(typ, provider, id string) (ModelInfo, bool, error) {
			return ModelInfo{Type: typ, Provider: provider, ID: id}, true, nil
		},
		Classify: func(_ context.Context, args map[string]any) map[string]any {
			got = args
			return map[string]any{"stopReason": "error", "errorMessage": "no API key", "usage": map[string]any{
				"input": 2, "output": 0, "totalTokens": 2, "cost": map[string]any{"total": 0.25},
			}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "error:no API key" {
		t.Fatalf("value %q", res.Value)
	}
	state, _ := got["state"].(map[string]any)
	images, _ := got["images"].([]any)
	if got["provider"] != "p" || got["id"] != "m" || state["text"] != "hi" || len(images) != 1 {
		t.Fatalf("args %#v", got)
	}
	if res.Usage == nil || res.Usage.Input != 2 || res.Usage.Cost.Total != 0.25 {
		t.Fatalf("usage %+v", res.Usage)
	}
}

func TestScriptClassifySumsUsage(t *testing.T) {
	res, err := Run(context.Background(), `
		await models.classify({provider:"p", id:"m"}, {});
		await models.classify({provider:"p", id:"m"}, {});
		return "ok";
	`, Env{
		ModelOfType: func(typ, provider, id string) (ModelInfo, bool, error) {
			return ModelInfo{Type: typ, Provider: provider, ID: id}, true, nil
		},
		Classify: func(context.Context, map[string]any) map[string]any {
			return map[string]any{
				"stopReason": "stop",
				"usage": map[string]any{
					"input": 2, "output": 1, "totalTokens": 3, "cost": map[string]any{"total": 0.5},
				},
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Value != "ok" || res.Usage == nil || res.Usage.Input != 4 || res.Usage.Output != 2 || res.Usage.Cost.Total != 1 {
		t.Fatalf("value %q usage %+v", res.Value, res.Usage)
	}
}

func TestScriptModelCallsShareFourSlots(t *testing.T) {
	var mu sync.Mutex
	var current, maxSeen int
	entered := make(chan struct{}, 8)
	block := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(block) }) }
	defer release()
	call := func(context.Context, map[string]any) map[string]any {
		mu.Lock()
		current++
		if current > maxSeen {
			maxSeen = current
		}
		mu.Unlock()
		entered <- struct{}{}
		<-block
		mu.Lock()
		current--
		mu.Unlock()
		return map[string]any{"stopReason": "stop"}
	}
	done := make(chan struct{})
	var res Result
	var err error
	go func() {
		defer close(done)
		res, err = Run(context.Background(), `
			await Promise.all([
				models.generateImages({provider:"p", id:"i"}, {}),
				models.generateImages({provider:"p", id:"i"}, {}),
				models.generateImages({provider:"p", id:"i"}, {}),
				models.generateImages({provider:"p", id:"i"}, {}),
				models.classify({provider:"p", id:"c"}, {})
			]);
			return "done";
		`, Env{
			ModelOfType: func(typ, provider, id string) (ModelInfo, bool, error) {
				return ModelInfo{Type: typ, Provider: provider, ID: id}, true, nil
			},
			Classify:       call,
			GenerateImages: call,
		})
	}()
	for i := 0; i < 4; i++ {
		select {
		case <-entered:
		case <-done:
			t.Fatalf("script ended early: %v", err)
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for in-flight calls")
		}
	}
	select {
	case <-entered:
		t.Fatal("a fifth model call started while four were in flight")
	case <-time.After(300 * time.Millisecond):
	}
	release()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("queued model call did not start")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("script did not finish")
	}
	if err != nil || res.Value != "done" || maxSeen > 4 {
		t.Fatalf("value %q err %v max %d", res.Value, err, maxSeen)
	}
}
