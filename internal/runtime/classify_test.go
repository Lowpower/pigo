package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/auth"
	"github.com/Lowpower/pigo/internal/codescript"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestHostClassifyRecordsSessionCost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/decisions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": []any{map[string]any{"type": "predicate", "name": "approved", "probability": 0.9}},
				"usage":   map[string]any{"input_tokens": 1000, "output_tokens": 0},
			})
		case "/v1/systemone":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"answers": map[string]any{"approved": map[string]any{"type": "noul", "noul": 0.4}},
				"usage":   map[string]any{"input_tokens": 1000, "output_tokens": 0},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	const provider = "clf-host"
	models.RegisterProvider(models.ProviderSpec{
		ID: provider, DefaultAPI: "openai-completions", DefaultID: "chatty",
		Models: []models.Model{
			{Provider: provider, ID: "chatty", API: "openai-completions"},
			{
				Provider: provider, ID: "luna", Type: "classifier", API: "openai-decisions",
				BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1}, Input: []string{"text"},
			},
			{
				Provider: provider, ID: "julia", Type: "classifier", API: "typesafe-system-one",
				BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1}, Input: []string{"text"},
			},
		},
	})
	auth.RegisterProvider(auth.Provider{
		ID:     provider,
		APIKey: &auth.APIKeyHandler{Name: provider},
	})
	t.Cleanup(func() {
		models.UnregisterProvider(provider)
		auth.UnregisterProvider(provider)
		auth.ClearProcessAPIKey(provider)
	})
	auth.SetProcessAPIKey(provider, "secret")

	dir := t.TempDir()
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}
	questions := map[string]any{"approved": map[string]any{"type": "bool", "instructions": "approve?"}}
	state := map[string]any{"text": "ok"}

	chat := e.HandleHostCall(nil, "model.getAll", nil)
	if hostHasModel(chat["models"], "luna") || hostHasModel(chat["models"], "julia") {
		t.Fatalf("chat list = %#v", chat["models"])
	}
	all := e.HandleHostCall(nil, "model.getAllModels", nil)
	if !hostHasModel(all["models"], "luna") || !hostHasModel(all["models"], "julia") || !hostHasModel(all["models"], "chatty") {
		t.Fatalf("all models = %#v", all["models"])
	}
	one := e.HandleHostCall(nil, "model.getModelOfType", map[string]any{
		"type": "classifier", "provider": provider, "id": "julia",
	})
	model, _ := one["model"].(map[string]any)
	if model["api"] != "typesafe-system-one" {
		t.Fatalf("model = %#v", one)
	}

	before := session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost
	decisions := e.HandleHostCall(nil, "model.classify", map[string]any{
		"provider": provider, "id": "luna", "state": state, "questions": questions,
	})
	if decisions["stopReason"] != "stop" {
		t.Fatalf("decisions = %#v", decisions)
	}
	mid := session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost
	if mid <= before {
		t.Fatalf("cost after decisions = %v, before %v", mid, before)
	}
	systemone := e.HandleHostCall(nil, "model.classify", map[string]any{
		"provider": provider, "id": "julia", "state": state, "questions": questions,
	})
	if systemone["stopReason"] != "stop" {
		t.Fatalf("systemone = %#v", systemone)
	}
	after := session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost
	if after <= mid {
		t.Fatalf("cost after systemone = %v, mid %v", after, mid)
	}
}

func TestClassifyKeepsBilledUsageOnBadAnswers(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": []any{map[string]any{"type": "refusal", "name": "approved"}},
			"usage":   map[string]any{"input_tokens": 1000, "output_tokens": 0},
		})
	}))
	t.Cleanup(srv.Close)
	const provider = "clf-bill"
	models.RegisterProvider(models.ProviderSpec{
		ID: provider,
		Models: []models.Model{{
			Provider: provider, ID: "luna", Type: "classifier", API: "openai-decisions",
			BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1},
		}},
	})
	auth.RegisterProvider(auth.Provider{ID: provider, APIKey: &auth.APIKeyHandler{Name: provider}})
	t.Cleanup(func() {
		models.UnregisterProvider(provider)
		auth.UnregisterProvider(provider)
		auth.ClearProcessAPIKey(provider)
	})
	auth.SetProcessAPIKey(provider, "secret")
	dir := t.TempDir()
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}
	got := e.HandleHostCall(nil, "model.classify", map[string]any{
		"provider": provider, "id": "luna",
		"state":     map[string]any{"text": "x"},
		"questions": map[string]any{"approved": map[string]any{"type": "bool", "instructions": "yes?"}},
	})
	if got["stopReason"] != "error" {
		t.Fatalf("result = %#v", got)
	}
	if session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost == 0 {
		t.Fatal("billed error did not increase session cost")
	}
}

func TestClassifyOpenAIOAuthDoesNotCallDecisions(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		http.Error(w, "should not be called", http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	models.SetRemoteOverlay("openai", []models.Model{{
		ID: "gpt-6-luna", Type: "classifier", API: "openai-decisions", BaseURL: srv.URL + "/v1",
	}})
	t.Cleanup(models.ClearOverlays)

	dir := t.TempDir()
	if _, err := auth.Open(dir).Modify("openai", func(*auth.Credential) (*auth.Credential, error) {
		return &auth.Credential{Type: auth.TypeOAuth, Access: "sub-token"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}
	got := e.HandleHostCall(nil, "model.classify", map[string]any{
		"provider": "openai", "id": "gpt-6-luna",
		"state":     map[string]any{"text": "hi"},
		"questions": map[string]any{"approved": map[string]any{"type": "bool", "instructions": "yes?"}},
	})
	if got["stopReason"] != "error" || hits != 0 {
		t.Fatalf("result=%#v hits=%d", got, hits)
	}
	if session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost != 0 {
		t.Fatal("oauth refusal recorded a cost")
	}
}

func TestAvailableClassifiersHideOpenAIOAuth(t *testing.T) {
	dir := t.TempDir()
	if _, err := auth.Open(dir).Modify("openai", func(*auth.Credential) (*auth.Credential, error) {
		return &auth.Credential{Type: auth.TypeOAuth, Access: "sub-token"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Opts: Options{AgentDir: dir}}
	hidden := e.HandleHostCall(nil, "model.getAvailableOfType", map[string]any{
		"type": "classifier", "provider": "openai",
	})
	if hostHasModel(hidden["models"], "gpt-6-luna") {
		t.Fatalf("oauth listed classifier: %#v", hidden["models"])
	}
	auth.SetProcessAPIKey("openai", "sk-runtime")
	t.Cleanup(func() { auth.ClearProcessAPIKey("openai") })
	shown := e.HandleHostCall(nil, "model.getAvailableOfType", map[string]any{
		"type": "classifier", "provider": "openai",
	})
	if !hostHasModel(shown["models"], "gpt-6-luna") {
		t.Fatalf("runtime key hid classifier: %#v", shown["models"])
	}
}

func TestScriptCatalogMatchesHostFilters(t *testing.T) {
	dir := t.TempDir()
	models.SetRemoteOverlay("openai", []models.Model{{
		ID: "gpt-6-luna", Type: "classifier", API: "openai-decisions",
	}})
	t.Cleanup(models.ClearOverlays)
	if _, err := auth.Open(dir).Modify("openai", func(*auth.Credential) (*auth.Credential, error) {
		return &auth.Credential{Type: auth.TypeOAuth, Access: "sub-token"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Opts: Options{AgentDir: dir}}
	env := e.scriptEnv()
	hidden, err := env.Models("classifier", "openai")
	if err != nil {
		t.Fatal(err)
	}
	if infoHas(hidden, "gpt-6-luna") {
		t.Fatalf("oauth listed classifier: %#v", hidden)
	}
	known, err := env.ModelsOfType("classifier", "openai")
	if err != nil || !infoHas(known, "gpt-6-luna") {
		t.Fatalf("catalog = %#v err %v", known, err)
	}
	one, ok, err := env.ModelOfType("classifier", "openai", "gpt-6-luna")
	if err != nil || !ok || one.API != "openai-decisions" {
		t.Fatalf("model %#v ok %v err %v", one, ok, err)
	}
	if _, ok, err = env.ModelOfType("classifier", "openai", "missing"); err != nil || ok {
		t.Fatalf("missing ok %v err %v", ok, err)
	}
	auth.SetProcessAPIKey("openai", "sk-runtime")
	t.Cleanup(func() { auth.ClearProcessAPIKey("openai") })
	shown, err := env.Models("classifier", "openai")
	if err != nil || !infoHas(shown, "gpt-6-luna") {
		t.Fatalf("runtime key hid classifier: %#v err %v", shown, err)
	}
}

func TestCodemodeClassifyRecordsToolResultOnce(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/decisions" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": []any{map[string]any{"type": "predicate", "name": "approved", "probability": 0.9}},
			"usage":   map[string]any{"input_tokens": 1000, "output_tokens": 0},
		})
	}))
	t.Cleanup(srv.Close)
	const provider = "clf-script"
	registerScriptClassifier(t, provider, srv.URL+"/v1")
	auth.SetProcessAPIKey(provider, "secret")

	dir := t.TempDir()
	e := scriptEngine(dir)
	code := `const row = await models.classify({provider:"clf-script", id:"luna"}, {state:{text:"ok"}, questions:{approved:{type:"bool", instructions:"approve?"}}}); return row.stopReason;`
	out, isErr := e.Executor().Execute(context.Background(), agent.ToolCall{
		ID: "call-clf", Name: "codemode", Args: map[string]any{"code": code},
	})
	if isErr || !strings.HasPrefix(out, "stop") {
		t.Fatalf("out %q err %v", out, isErr)
	}
	if usageEntryCount(e.Opts.Session) != 0 {
		t.Fatal("script classify wrote a session usage entry")
	}
	meta := e.takeResultMeta(agent.ToolCall{ID: "call-clf"})
	if meta.Usage == nil || meta.Usage.Input != 1000 || meta.Usage.Cost.Total <= 0 {
		t.Fatalf("usage %+v", meta.Usage)
	}
	e.PersistTranscript([]agent.Msg{{
		Role: agent.RoleToolResult, ToolName: "codemode", ToolCallID: "call-clf",
		Text: out, Usage: meta.Usage,
	}})
	if session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost <= 0 {
		t.Fatal("persisted tool result did not increase session cost")
	}
}

func TestCodemodeClassifyDirectExecuteRecordsUsage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": []any{map[string]any{"type": "predicate", "name": "approved", "probability": 0.9}},
			"usage":   map[string]any{"input_tokens": 1000, "output_tokens": 0},
		})
	}))
	t.Cleanup(srv.Close)
	const provider = "clf-direct"
	registerScriptClassifier(t, provider, srv.URL+"/v1")
	auth.SetProcessAPIKey(provider, "secret")
	e := scriptEngine(t.TempDir())
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `const row = await models.classify({provider:"clf-direct", id:"luna"}, {state:{text:"ok"}, questions:{approved:{type:"bool", instructions:"approve?"}}}); return row.stopReason;`,
	})
	if isErr || !strings.HasPrefix(out, "stop") {
		t.Fatalf("out %q err %v", out, isErr)
	}
	if usageEntryCount(e.Opts.Session) != 1 {
		t.Fatalf("usage entries = %d", usageEntryCount(e.Opts.Session))
	}
	if session.CollectStats(e.Opts.Session, nil, 0, "", nil).Cost <= 0 {
		t.Fatal("direct execute did not record session cost")
	}
}

func TestCodemodeClassifyProviderErrorResolves(t *testing.T) {
	const provider = "clf-nokey"
	registerScriptClassifier(t, provider, "http://127.0.0.1:1/v1")
	e := scriptEngine(t.TempDir())
	out, isErr := codeTool{engine: e}.Execute(context.Background(), map[string]any{
		"code": `const row = await models.classify({provider:"clf-nokey", id:"luna"}, {state:{text:"x"}, questions:{approved:{type:"bool", instructions:"yes?"}}}); return row.stopReason;`,
	})
	if isErr || !strings.HasPrefix(out, "error") {
		t.Fatalf("out %q err %v", out, isErr)
	}
}

func registerScriptClassifier(t *testing.T, provider, base string) {
	t.Helper()
	models.RegisterProvider(models.ProviderSpec{
		ID: provider,
		Models: []models.Model{{
			Provider: provider, ID: "luna", Type: "classifier", API: "openai-decisions",
			BaseURL: base, Cost: &models.Cost{Input: 1}, Input: []string{"text"},
		}},
	})
	auth.RegisterProvider(auth.Provider{ID: provider, APIKey: &auth.APIKeyHandler{Name: provider}})
	t.Cleanup(func() {
		models.UnregisterProvider(provider)
		auth.UnregisterProvider(provider)
		auth.ClearProcessAPIKey(provider)
	})
}

func scriptEngine(dir string) *Engine {
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}
	reg := tools.NewRegistry()
	reg.Upsert(codeTool{engine: e})
	e.Tools = reg
	return e
}

func usageEntryCount(m *session.Manager) int {
	n := 0
	for _, entry := range m.Entries() {
		if entry.Type == "usage" {
			n++
		}
	}
	return n
}

func infoHas(list []codescript.ModelInfo, id string) bool {
	for _, info := range list {
		if info.ID == id {
			return true
		}
	}
	return false
}

func hostHasModel(raw any, id string) bool {
	list, _ := raw.([]map[string]any)
	if list == nil {
		if items, ok := raw.([]any); ok {
			for _, item := range items {
				m, _ := item.(map[string]any)
				if m["id"] == id {
					return true
				}
			}
		}
		return false
	}
	for _, m := range list {
		if m["id"] == id {
			return true
		}
	}
	return false
}

func TestHostClassifyPigoDecisionSendsSessionID(t *testing.T) {
	var got map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/decision" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&got)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"answers": map[string]any{"approved": map[string]any{"type": "bool", "probability": 0.7}},
			"usage":   map[string]any{"input": 8, "output": 1, "totalTokens": 9},
		})
	}))
	t.Cleanup(srv.Close)

	const provider = "radius-clf-host"
	models.RegisterProvider(models.ProviderSpec{
		ID: provider, DefaultAPI: "pigo-messages", DefaultID: "chatty",
		Models: []models.Model{
			{Provider: provider, ID: "chatty", API: "pigo-messages"},
			{
				Provider: provider, ID: "jev", Type: "classifier", API: "pigo-decision",
				BaseURL: srv.URL + "/v1", Cost: &models.Cost{Input: 1}, Input: []string{"text"},
			},
		},
	})
	auth.RegisterProvider(auth.Provider{
		ID:     provider,
		APIKey: &auth.APIKeyHandler{Name: provider},
	})
	t.Cleanup(func() {
		models.UnregisterProvider(provider)
		auth.UnregisterProvider(provider)
		auth.ClearProcessAPIKey(provider)
	})
	auth.SetProcessAPIKey(provider, "secret")

	dir := t.TempDir()
	e := &Engine{Opts: Options{AgentDir: dir, Session: session.New(dir, dir)}}
	gotRes := e.HandleHostCall(nil, "model.classify", map[string]any{
		"provider": provider, "id": "jev",
		"state":     map[string]any{"text": "ok"},
		"questions": map[string]any{"approved": map[string]any{"type": "bool", "instructions": "approve?"}},
	})
	if gotRes["stopReason"] != "stop" {
		t.Fatalf("result = %#v", gotRes)
	}
	opts, _ := got["options"].(map[string]any)
	if opts["sessionId"] != e.sessionID() || e.sessionID() == "" {
		t.Fatalf("sessionId = %#v want %q", got["options"], e.sessionID())
	}
}
