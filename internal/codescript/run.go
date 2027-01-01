package codescript

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/dop251/goja/parser"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/codemode"
)

// maxConcurrentModelCalls is how many models.classify and models.generateImages
// calls one script may have in flight. Further calls wait for a free slot.
const maxConcurrentModelCalls = 4

// ToolDescription is the short model-facing summary. The long form lives in
// docs/codemode.md. Search helpers are named with await so a script does not
// stringify the promise.
const ToolDescription = "Run one JavaScript script (top-level await and return). " +
	"Call a tool with await tools.<name>(args). " +
	"await api() looks up namespaces and tools before first use. " +
	"await searchTools(), await describeTool(), and await describeNamespace() find tools that are not listed on this tool. " +
	"ALL_TOOLS lists every callable tool. " +
	"text(), image(), console, store(), and load() keep output and small JSON values. " +
	"exit() ends the script successfully. " +
	"models.getModelsOfType(type, provider), models.getAvailableOfType(type, provider), and models.getModelOfType(type, provider, id) read the catalog. " +
	"models.classify(model, context) returns stopReason \"stop\" or \"error\" and does not throw when the provider fails. " +
	"await models.generateImages({provider, id}, {prompt}) resolves with { stopReason, images, errorMessage? }; context may also set input, images, aspectRatio, and size. Pass an images block to image() to show it. " +
	"A tool that declares an output schema resolves with its value on failure too."

// Env is the session data one script runs against.
type Env struct {
	Tools      []Tool
	Namespaces []Namespace
	// Active is the session tool set. ActiveSet false means every direct tool
	// in Tools is in the session.
	Active    []string
	ActiveSet bool
	Exec      func(ctx context.Context, name string, args map[string]any) (value string, isError bool)
	Models    func(typ, provider string) ([]ModelInfo, error)
	// ModelsOfType lists every known model of one type. Nil returns an empty list
	// for chat, classifier, and image.
	ModelsOfType func(typ, provider string) ([]ModelInfo, error)
	// ModelOfType returns one catalog row. The bool is false when it is missing.
	// Nil reports every lookup as missing.
	ModelOfType func(typ, provider, id string) (ModelInfo, bool, error)
	// Classify runs models.classify. Nil leaves it not implemented.
	// The callback does not record session usage; Run sums usage onto Result.
	Classify func(ctx context.Context, args map[string]any) map[string]any
	// GenerateImages runs models.generateImages. Nil leaves it not implemented.
	GenerateImages func(ctx context.Context, args map[string]any) map[string]any
	Store          *Store
	// Refresh returns the current tools and namespaces after a pending wait.
	Refresh func() (tools []Tool, namespaces []Namespace)
	// WaitPending waits until the named namespace is no longer pending.
	WaitPending func(ctx context.Context, name string) error
}

// Result is what the script produced. Value is the return value.
type Result struct {
	Value   string
	Texts   []string
	Images  []Image
	Console []string
	// Usage is the sum of models.classify usage from this script.
	Usage *ai.Usage
}

// Run executes source with the script globals installed.
func Run(ctx context.Context, source string, env Env) (Result, error) {
	code, opt, err := codemode.Parse(source)
	if err != nil {
		return Result{}, err
	}
	state := &runner{env: env, visible: callable(env)}
	state.index()
	program := "(async () => {\n" + state.prelude() + "\nreturn await " + wrapUser(code) + ";\n})()"
	got, err := codemode.Run(ctx, withOptions(program, opt), map[string]codemode.HostFunc{
		"bridge": state.bridge,
	})
	state.mu.Lock()
	exited := state.exited
	if err == nil && state.limitErr == nil && !exited && got != "" {
		if accErr := state.addChars(ctx, charCount(got)); accErr != nil {
			state.mu.Unlock()
			return state.result, accErr
		}
		state.result.Value = got
	}
	res := state.result
	limitErr := state.limitErr
	state.mu.Unlock()
	if limitErr != nil {
		return res, limitErr
	}
	if exited {
		res.Value = ""
		return res, nil
	}
	if err != nil {
		res.Value = got
		return res, err
	}
	return res, nil
}

func withOptions(code string, opt codemode.Options) string {
	if opt.TimeoutMS == nil && opt.MaxOutputTokens == nil {
		return code
	}
	fields := map[string]int{}
	if opt.TimeoutMS != nil {
		fields["timeout_ms"] = *opt.TimeoutMS
	}
	if opt.MaxOutputTokens != nil {
		fields["max_output_tokens"] = *opt.MaxOutputTokens
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return code
	}
	return "// @options: " + string(raw) + "\n" + code
}

func wrapUser(code string) string {
	expr := "(async () => {\nreturn (\n" + code + "\n);\n})()"
	if _, err := parser.ParseFile(nil, "", expr, 0); err == nil {
		return expr
	}
	return "(async () => {\n" + code + "\n})()"
}

type runner struct {
	mu       sync.Mutex
	env      Env
	visible  []Tool
	byName   map[string]Tool
	byJS     map[string]Tool
	groups   []nsGroup
	result   Result
	items    int
	chars    int
	stopped  bool
	limitErr error
	exited   bool
	slots    modelSlots
}

func (r *runner) index() {
	r.byName = map[string]Tool{}
	r.byJS = map[string]Tool{}
	for _, t := range r.visible {
		r.byName[t.Name] = t
		r.byJS[jsName(t.Name)] = t
		for _, alias := range t.Aliases {
			if _, ok := r.byName[alias]; !ok {
				r.byName[alias] = t
			}
		}
	}
	r.groups = collectNamespaces(r.env, r.visible)
}

func (r *runner) prelude() string {
	var b strings.Builder
	b.WriteString("async function __pigo(op, payload) {\n")
	b.WriteString("  const raw = await host.bridge(op, JSON.stringify(payload === undefined ? null : payload));\n")
	b.WriteString("  return JSON.parse(raw);\n")
	b.WriteString("}\n")
	b.WriteString("const __tools = {\n")
	for _, t := range r.visible {
		name, _ := json.Marshal(t.Name)
		b.WriteString("  ")
		b.WriteString(jsKey(jsName(t.Name)))
		b.WriteString(": (args) => __pigo(\"tool\", {name: ")
		b.Write(name)
		b.WriteString(", args: args == null ? {} : args}),\n")
	}
	b.WriteString("};\n")
	b.WriteString("Object.freeze(__tools);\n")
	b.WriteString(toolsProxyJS(pendingJSNames(r.env.Namespaces)))
	b.WriteString("async function api() { return __pigo(\"api\", {args: Array.prototype.slice.call(arguments)}); }\n")
	b.WriteString("async function text(value) { return __pigo(\"text\", {value}); }\n")
	b.WriteString("async function image(value) { return __pigo(\"image\", {value}); }\n")
	b.WriteString("async function store(key, value) { return __pigo(\"store\", {key, value}); }\n")
	b.WriteString("async function load(key) { return __pigo(\"load\", {key}); }\n")
	b.WriteString("async function searchTools(query, opts) {\n")
	b.WriteString("  const o = opts || {};\n")
	b.WriteString("  return __pigo(\"searchTools\", {query, limit: o.limit, namespace: o.namespace});\n")
	b.WriteString("}\n")
	b.WriteString("async function describeTool(name) { return __pigo(\"describeTool\", {name}); }\n")
	b.WriteString("async function describeNamespace(name) { return __pigo(\"describeNamespace\", {name}); }\n")
	b.WriteString("async function exit() {\n")
	b.WriteString("  await __pigo(\"exit\");\n")
	b.WriteString("  throw new Error(\"script exit\");\n")
	b.WriteString("}\n")
	b.WriteString("function __console(level) { return (...args) => __pigo(\"console\", {level, args}); }\n")
	b.WriteString("const console = Object.freeze({ log: __console(\"log\"), info: __console(\"info\"), warn: __console(\"warn\"), error: __console(\"error\"), debug: __console(\"debug\") });\n")
	rawTools, _ := json.Marshal(allTools(r.visible))
	b.WriteString("const ALL_TOOLS = Object.freeze(")
	b.Write(rawTools)
	b.WriteString(".map((tool) => Object.freeze(tool)));\n")
	b.WriteString("const models = Object.freeze({\n")
	b.WriteString("  getModelsOfType: (type, provider) => __pigo(\"models\", {method: \"getModelsOfType\", type, provider}),\n")
	b.WriteString("  getAvailableOfType: (type, provider) => __pigo(\"models\", {method: \"getAvailableOfType\", type, provider}),\n")
	b.WriteString("  getModelOfType: (type, provider, id) => __pigo(\"models\", {method: \"getModelOfType\", type, provider, id}),\n")
	b.WriteString("  classify: (model, context) => __pigo(\"models\", {method: \"classify\", model, context}),\n")
	b.WriteString("  generateImages: (model, context) => __pigo(\"models\", {method: \"generateImages\", model, context})\n")
	b.WriteString("});\n")
	return b.String()
}

func allTools(tools []Tool) []listedTool {
	out := make([]listedTool, 0, len(tools))
	for _, t := range tools {
		out = append(out, listedTool{Name: jsName(t.Name), Description: withGuidelines(t)})
	}
	return out
}

func withGuidelines(t Tool) string {
	if len(t.Guidelines) == 0 {
		return t.Description
	}
	var b strings.Builder
	b.WriteString(t.Description)
	for _, g := range t.Guidelines {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(g)
	}
	return b.String()
}

func jsKey(name string) string {
	raw, _ := json.Marshal(name)
	return string(raw)
}

func (r *runner) bridge(ctx context.Context, args []any) (string, error) {
	if len(args) == 0 {
		return "", fmt.Errorf("missing script operation")
	}
	op, _ := args[0].(string)
	body := map[string]any{}
	if len(args) > 1 && args[1] != nil {
		raw, _ := args[1].(string)
		if raw != "" && raw != "null" {
			if err := json.Unmarshal([]byte(raw), &body); err != nil {
				return "", err
			}
		}
	}
	switch op {
	case "tool":
		return r.callTool(ctx, body)
	case "missing":
		name, _ := body["name"].(string)
		if ns, _ := body["namespace"].(bool); ns {
			return "", fmt.Errorf("tools.%s is a namespace, not a tool", name)
		}
		r.refresh()
		if _, ok := PendingOwner(r.env.Namespaces, name); ok {
			return r.callTool(ctx, map[string]any{"name": name, "args": map[string]any{}})
		}
		return "", fmt.Errorf("%s", suggest(name, r.visible))
	case "api":
		return r.api(ctx, body)
	case "text":
		return r.addText(ctx, display(body["value"]))
	case "image":
		return r.addImage(ctx, body["value"])
	case "console":
		return r.addConsole(ctx, consoleLine(body))
	case "store":
		return r.store(body)
	case "load":
		return r.load(body)
	case "exit":
		r.mu.Lock()
		r.exited = true
		r.mu.Unlock()
		return "null", nil
	case "searchTools":
		if err := r.waitLookup(ctx, "searchTools", body); err != nil {
			return "", err
		}
		return okJSON(r.search(body))
	case "describeTool":
		if err := r.waitLookup(ctx, "describeTool", body); err != nil {
			return "", err
		}
		return r.describeTool(body)
	case "describeNamespace":
		if err := r.waitLookup(ctx, "describeNamespace", body); err != nil {
			return "", err
		}
		return r.describeNamespace(body)
	case "models":
		return r.models(ctx, body)
	default:
		return "", fmt.Errorf("unknown script operation %q", op)
	}
}

func (r *runner) callTool(ctx context.Context, body map[string]any) (string, error) {
	name, _ := body["name"].(string)
	r.refresh()
	tool, ok := r.lookupCall(name)
	pending := false
	if !ok {
		if _, hit := PendingOwner(r.env.Namespaces, name); hit {
			pending = true
			tool = Tool{Name: name}
		} else {
			return "", fmt.Errorf("%s", suggest(name, r.visible))
		}
	}
	args, _ := body["args"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	if r.env.Exec == nil {
		return "", fmt.Errorf("tool executor is not configured")
	}
	execName := tool.Name
	if pending {
		execName = name
	}
	val, isErr := r.env.Exec(ctx, execName, args)
	r.refresh()
	if next, found := r.lookupCall(name); found {
		tool = next
	}
	if isErr && (tool.OutputSchema == nil || (resourceToolRejectsPlainError(tool.Name) && !jsonValue(val))) {
		if val == "" {
			val = "tool failed"
		}
		return "", fmt.Errorf("%s", val)
	}
	if tool.OutputSchema != nil && jsonValue(val) {
		return val, nil
	}
	return okJSON(val)
}

func (r *runner) refresh() {
	if r.env.Refresh == nil {
		return
	}
	tools, namespaces := r.env.Refresh()
	r.mu.Lock()
	r.env.Tools = tools
	r.env.Namespaces = namespaces
	r.visible = callable(r.env)
	r.index()
	r.mu.Unlock()
}

func (r *runner) waitLookup(ctx context.Context, global string, body map[string]any) error {
	r.refresh()
	if r.env.WaitPending == nil {
		return nil
	}
	for _, name := range namedPending(r.env.Namespaces, global, body) {
		if err := r.env.WaitPending(ctx, name); err != nil {
			if ctx != nil && ctx.Err() != nil {
				return ctx.Err()
			}
		}
	}
	r.refresh()
	return nil
}

func namedPending(namespaces []Namespace, global string, body map[string]any) []string {
	seen := map[string]bool{}
	var out []string
	add := func(query string) {
		ns, ok := PendingOwner(namespaces, query)
		if !ok || seen[ns.Name] {
			return
		}
		seen[ns.Name] = true
		out = append(out, ns.Name)
	}
	switch global {
	case "api":
		for _, arg := range apiArgs(body["args"]) {
			if obj, ok := arg.(map[string]any); ok {
				if ns, _ := obj["namespace"].(string); ns != "" {
					add(ns)
				}
				continue
			}
			add(fmt.Sprint(arg))
		}
	case "searchTools":
		if ns, _ := body["namespace"].(string); ns != "" {
			add(ns)
		}
	case "describeTool", "describeNamespace":
		name, _ := body["name"].(string)
		add(name)
	}
	return out
}

// resourceToolRejectsPlainError keeps list/read failures as rejected promises.
// Other schema tools still resolve a non-JSON failure string.
func resourceToolRejectsPlainError(name string) bool {
	switch name {
	case "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource":
		return true
	default:
		return false
	}
}

// jsonValue reports whether s is a JSON object or array. Schema tools resolve
// to that value; other text stays a string.
func jsonValue(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || (s[0] != '{' && s[0] != '[') {
		return false
	}
	return json.Valid([]byte(s))
}

func (r *runner) lookup(name string) (Tool, bool) {
	if t, ok := r.byName[name]; ok {
		return t, true
	}
	if t, ok := r.byJS[name]; ok {
		return t, true
	}
	if t, ok := r.byJS[jsName(name)]; ok {
		return t, true
	}
	return Tool{}, false
}

func (r *runner) lookupCall(name string) (Tool, bool) {
	if t, ok := r.lookup(name); ok {
		return t, true
	}
	if t, ok := findToolNamed(r.visible, name); ok {
		return t, true
	}
	return namespaceCall(r.visible, r.groups, name)
}

func (r *runner) store(body map[string]any) (string, error) {
	key, _ := body["key"].(string)
	if key == "" {
		return "", fmt.Errorf("store key must be a non-empty string")
	}
	if r.env.Store == nil {
		return "", fmt.Errorf("store is not available")
	}
	raw, err := json.Marshal(body["value"])
	if err != nil {
		return "", err
	}
	r.env.Store.Set(key, raw)
	return "null", nil
}

func (r *runner) load(body map[string]any) (string, error) {
	key, _ := body["key"].(string)
	raw, ok := r.env.Store.Get(key)
	if !ok || len(raw) == 0 {
		return "null", nil
	}
	return string(raw), nil
}

type listedTool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

func (r *runner) search(body map[string]any) []listedTool {
	limit := 8
	if n, ok := numText(body["limit"]); ok {
		if parsed, err := strconv.Atoi(n); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	query := ""
	if body["query"] != nil {
		query = strings.ToLower(strings.TrimSpace(display(body["query"])))
	}
	nsQuery, _ := body["namespace"].(string)
	var groups []nsGroup
	if nsQuery != "" {
		if g := findNamespace(r.groups, nsQuery); g != nil {
			groups = []nsGroup{*g}
		}
	}
	allowed := map[string]bool{}
	if nsQuery != "" {
		for _, g := range groups {
			for _, t := range g.tools {
				allowed[t.Name] = true
			}
		}
	}
	type hit struct {
		tool  Tool
		score int
		idx   int
	}
	var hits []hit
	for i, t := range r.visible {
		if nsQuery != "" && !allowed[t.Name] {
			continue
		}
		name := strings.ToLower(t.Name)
		js := strings.ToLower(jsName(t.Name))
		desc := strings.ToLower(t.Description)
		score := 3
		switch {
		case query == "":
		case name == query || js == query:
			score = 0
		case strings.Contains(name, query) || strings.Contains(js, query):
			score = 1
		case strings.Contains(desc, query):
			score = 2
		default:
			continue
		}
		hits = append(hits, hit{tool: t, score: score, idx: i})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score < hits[j].score
		}
		return hits[i].idx < hits[j].idx
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]listedTool, 0, len(hits))
	for _, h := range hits {
		out = append(out, listedTool{Name: h.tool.Name, Description: h.tool.Description})
	}
	return out
}

type described struct {
	Description string `json:"description"`
	Declaration string `json:"declaration"`
}

func (r *runner) describeTool(body map[string]any) (string, error) {
	name, _ := body["name"].(string)
	tool, ok := r.lookup(name)
	if !ok {
		fold := strings.ToLower(name)
		for _, t := range r.visible {
			if strings.EqualFold(t.Name, name) || strings.EqualFold(jsName(t.Name), fold) {
				tool, ok = t, true
				break
			}
			for _, alias := range t.Aliases {
				if strings.EqualFold(alias, name) {
					tool, ok = t, true
					break
				}
			}
			if ok {
				break
			}
		}
	}
	if !ok {
		return "null", nil
	}
	return okJSON(described{Description: tool.Description, Declaration: Declaration(tool)})
}

type nsView struct {
	Name         string       `json:"name"`
	Description  string       `json:"description,omitempty"`
	Instructions string       `json:"instructions,omitempty"`
	Tools        []listedTool `json:"tools"`
}

func (r *runner) describeNamespace(body map[string]any) (string, error) {
	name, _ := body["name"].(string)
	g := findNamespace(r.groups, name)
	if g == nil {
		return "null", nil
	}
	view := nsView{Name: g.Name, Description: g.Description, Instructions: g.Instructions, Tools: []listedTool{}}
	if g.Pending && len(g.tools) == 0 && view.Description == "" {
		view.Description = "connecting: its tools are not listed yet; a call to one by name waits for it"
	}
	for _, t := range g.tools {
		view.Tools = append(view.Tools, listedTool{Name: t.Name, Description: t.Description})
	}
	return okJSON(view)
}

func (r *runner) models(ctx context.Context, body map[string]any) (string, error) {
	method, _ := body["method"].(string)
	switch method {
	case "generateImages":
		if r.env.GenerateImages == nil {
			return notImplemented()
		}
		if err := r.slots.acquire(ctx); err != nil {
			return "", err
		}
		defer r.slots.release()
		return okJSON(r.env.GenerateImages(ctx, body))
	case "classify":
		return r.classify(ctx, body)
	case "getModelsOfType":
		return r.modelsOfType(body)
	case "getModelOfType":
		return r.modelOfType(body)
	case "getAvailableOfType":
		return r.availableOfType(body)
	default:
		return "", fmt.Errorf("unknown models method %q", method)
	}
}

func (r *runner) availableOfType(body map[string]any) (string, error) {
	typ, _ := body["type"].(string)
	provider, _ := body["provider"].(string)
	if err := knownModelType(typ); err != nil {
		return "", err
	}
	if r.env.Models == nil {
		return okJSON([]ModelInfo{})
	}
	list, err := r.env.Models(typ, provider)
	if err != nil {
		return "", err
	}
	if list == nil {
		list = []ModelInfo{}
	}
	return okJSON(list)
}

func (r *runner) modelsOfType(body map[string]any) (string, error) {
	typ, _ := body["type"].(string)
	provider, _ := body["provider"].(string)
	if err := knownModelType(typ); err != nil {
		return "", err
	}
	if r.env.ModelsOfType == nil {
		return okJSON([]ModelInfo{})
	}
	list, err := r.env.ModelsOfType(typ, provider)
	if err != nil {
		return "", err
	}
	if list == nil {
		list = []ModelInfo{}
	}
	return okJSON(list)
}

func (r *runner) modelOfType(body map[string]any) (string, error) {
	typ, _ := body["type"].(string)
	provider, _ := body["provider"].(string)
	id, _ := body["id"].(string)
	if err := knownModelType(typ); err != nil {
		return "", err
	}
	if provider == "" || id == "" || r.env.ModelOfType == nil {
		return "null", nil
	}
	info, ok, err := r.env.ModelOfType(typ, provider, id)
	if err != nil {
		return "", err
	}
	if !ok {
		return "null", nil
	}
	return okJSON(info)
}

func (r *runner) classify(ctx context.Context, body map[string]any) (string, error) {
	provider, id, args := classifyHostArgs(body)
	if provider == "" || id == "" {
		return "", fmt.Errorf("models.classify() expects a classifier model with provider and id")
	}
	if r.env.ModelOfType != nil {
		_, ok, err := r.env.ModelOfType("classifier", provider, id)
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("unknown classifier %s/%s", provider, id)
		}
	} else if r.env.Classify == nil {
		return notImplemented()
	}
	if r.env.Classify == nil {
		return notImplemented()
	}
	if err := r.slots.acquire(ctx); err != nil {
		return "", err
	}
	defer r.slots.release()
	result := r.env.Classify(ctx, args)
	if result == nil {
		result = map[string]any{}
	}
	r.addModelUsage(result["usage"])
	return okJSON(result)
}

func classifyHostArgs(body map[string]any) (provider, id string, args map[string]any) {
	model, _ := body["model"].(map[string]any)
	provider = strField(model, "provider")
	id = strField(model, "id")
	args = map[string]any{"provider": provider, "id": id}
	ctx, _ := body["context"].(map[string]any)
	if ctx == nil {
		return provider, id, args
	}
	if v, ok := ctx["state"]; ok {
		args["state"] = v
	}
	if v, ok := ctx["questions"]; ok {
		args["questions"] = v
	}
	if v, ok := ctx["images"]; ok {
		args["images"] = v
	}
	return provider, id, args
}

func (r *runner) addModelUsage(raw any) {
	if raw == nil {
		return
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return
	}
	var usage ai.Usage
	if json.Unmarshal(encoded, &usage) != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.result.Usage == nil {
		r.result.Usage = &usage
		return
	}
	sum := ai.AddUsage(*r.result.Usage, usage)
	r.result.Usage = &sum
}

func knownModelType(typ string) error {
	switch typ {
	case "chat", "classifier", "image":
		return nil
	default:
		return fmt.Errorf("unknown model type %q", typ)
	}
}

func notImplemented() (string, error) {
	return okJSON(map[string]string{
		"stopReason":   "error",
		"errorMessage": "not implemented",
	})
}

func strField(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// modelSlots runs at most maxConcurrentModelCalls at once, in arrival order.
type modelSlots struct {
	mu   sync.Mutex
	n    int
	wait []*modelWaiter
}

type modelWaiter struct {
	ch        chan struct{}
	handed    bool
	abandoned bool
}

func (s *modelSlots) acquire(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if s.n < maxConcurrentModelCalls {
		s.n++
		s.mu.Unlock()
		return nil
	}
	w := &modelWaiter{ch: make(chan struct{})}
	s.wait = append(s.wait, w)
	s.mu.Unlock()
	select {
	case <-w.ch:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		if w.handed {
			s.mu.Unlock()
			s.release()
			return ctx.Err()
		}
		w.abandoned = true
		kept := s.wait[:0]
		for _, item := range s.wait {
			if item != w {
				kept = append(kept, item)
			}
		}
		s.wait = kept
		s.mu.Unlock()
		return ctx.Err()
	}
}

func (s *modelSlots) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for len(s.wait) > 0 {
		w := s.wait[0]
		s.wait = s.wait[1:]
		if w.abandoned {
			continue
		}
		w.handed = true
		close(w.ch)
		return
	}
	if s.n > 0 {
		s.n--
	}
}

func consoleLine(body map[string]any) string {
	level, _ := body["level"].(string)
	if level == "" {
		level = "log"
	}
	var parts []string
	switch args := body["args"].(type) {
	case []any:
		for _, arg := range args {
			parts = append(parts, display(arg))
		}
	}
	return level + " " + strings.Join(parts, " ")
}

func display(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(raw)
}

func okJSON(v any) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}
