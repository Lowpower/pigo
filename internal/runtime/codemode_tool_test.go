package runtime

import (
	"context"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestCodemodeStaysOffByDefault(t *testing.T) {
	ctx := context.Background()
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if findBuiltin(e, "codemode") == nil {
		t.Fatal("codemode is not registered")
	}
	for _, name := range e.activeSnapshot() {
		if name == "codemode" {
			t.Fatal("codemode is enabled by default")
		}
	}
	if strings.Contains(e.System, "await searchTools()") {
		t.Fatal("default system prompt describes codemode")
	}
}

func TestCodemodeScriptCallsBash(t *testing.T) {
	ctx := context.Background()
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tool := findBuiltin(e, "codemode")
	if tool == nil {
		t.Fatal("codemode was not registered")
	}
	if !strings.Contains(tool.Description(), "await api()") || !strings.Contains(tool.Description(), "await searchTools()") || strings.Contains(tool.Description(), "pi.dev") {
		t.Fatal(tool.Description())
	}
	if !strings.Contains(e.System, "- codemode: Run JavaScript that calls other tools") ||
		!strings.Contains(e.System, "- Use codemode to batch independent tool calls") {
		t.Fatalf("system prompt omitted the codemode snippet or guideline:\n%s", e.System)
	}
	if strings.Contains(e.System, "await searchTools()") {
		t.Fatal("system prompt should list the codemode snippet, not its description")
	}
	out, isErr := tool.Execute(ctx, map[string]any{
		"code": `const r = await tools.bash({command:"printf hi"}); return r.output`,
	})
	if isErr || !strings.HasPrefix(out, "hi") {
		t.Fatalf("bash %q err %v", out, isErr)
	}
	out, isErr = tool.Execute(ctx, map[string]any{
		"code": `const r = await tools.Bash({command:"printf hi"}); return r.output`,
	})
	if isErr || !strings.HasPrefix(out, "hi") {
		t.Fatalf("unique %q err %v", out, isErr)
	}
	out, isErr = tool.Execute(ctx, map[string]any{
		"code": `await models.classify({provider:"x", id:"y"}, {});`,
	})
	if !isErr || !strings.Contains(out, "unknown classifier x/y") {
		t.Fatalf("classify %q err %v", out, isErr)
	}
	_, isErr = tool.Execute(ctx, map[string]any{"code": "   "})
	if !isErr {
		t.Fatal("blank code ran")
	}
}

func TestCodemodeModeOnlyDeclaresCodemode(t *testing.T) {
	ctx := context.Background()
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash", "read"},
		Config:       config.Config{Codemode: config.CodemodeSettings{Mode: "only"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var names []string
	for _, tool := range e.PromptTools() {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "codemode" {
		t.Fatalf("tools %v", names)
	}
	if strings.Contains(e.System, "\n- bash:") || strings.Contains(e.System, "\n- read:") {
		t.Fatalf("system prompt listed other tools:\n%s", e.System)
	}
	desc := findBuiltin(e, "codemode").Description()
	if !strings.Contains(desc, "await tools.bash") || !strings.Contains(desc, "await tools.read") {
		t.Fatalf("description %s", desc)
	}
}

func TestCodemodeModeOnKeepsOtherTools(t *testing.T) {
	ctx := context.Background()
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	var bash ai.Tool
	seen := map[string]bool{}
	for _, tool := range e.PromptTools() {
		seen[tool.Name] = true
		if tool.Name == "bash" {
			bash = tool
		}
	}
	if !seen["codemode"] || !seen["bash"] {
		t.Fatalf("tools %v", seen)
	}
	if !strings.Contains(bash.Description, "await tools.bash(args)") {
		t.Fatalf("bash description %s", bash.Description)
	}
}

func TestCodemodeAllToolsIgnoreInlineBudget(t *testing.T) {
	ctx := context.Background()
	zero := 0
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash", "read"},
		Config: config.Config{Codemode: config.CodemodeSettings{
			Mode:         "only",
			InlineBudget: &zero,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	desc := findBuiltin(e, "codemode").Description()
	if strings.Contains(desc, "await tools.bash") || !strings.Contains(desc, "ALL_TOOLS") {
		t.Fatalf("description %s", desc)
	}
	out, isErr := findBuiltin(e, "codemode").Execute(ctx, map[string]any{
		"code": `const read = ALL_TOOLS.find((tool) => tool.name === "read"); return ALL_TOOLS.map((tool) => tool.name).sort().join(",") + "\n" + (read ? read.description : "");`,
	})
	if isErr {
		t.Fatal(out)
	}
	if !strings.Contains(out, "bash") || !strings.Contains(out, "read") || !strings.Contains(out, "Use read to examine files") {
		t.Fatalf("all tools %s", out)
	}
}

func TestCodemodeInlineBudgetZeroSkipsDeclarations(t *testing.T) {
	ctx := context.Background()
	zero := 0
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash"},
		Config: config.Config{Codemode: config.CodemodeSettings{
			Mode:         "only",
			InlineBudget: &zero,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	desc := findBuiltin(e, "codemode").Description()
	if strings.Contains(desc, "await tools.bash") {
		t.Fatalf("budget 0 listed bash:\n%s", desc)
	}
}

func TestCodemodeBashStructuredResult(t *testing.T) {
	ctx := context.Background()
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	tool := findBuiltin(e, "codemode")
	out, isErr := tool.Execute(ctx, map[string]any{
		"code": `const r = await tools.bash({command:"true"}); return r.output.length + ":" + r.truncated + ":" + r.exit_code + ":" + ("full_output_path" in r)`,
	})
	if isErr || !strings.HasPrefix(out, "0:false:0:false") {
		t.Fatalf("empty %q err %v", out, isErr)
	}
	out, isErr = tool.Execute(ctx, map[string]any{
		"code": `const r = await tools.bash({command:"printf bye; exit 3"}); return r.exit_code + " " + r.output + " " + r.truncated`,
	})
	if isErr || !strings.HasPrefix(out, "3 bye false") {
		t.Fatalf("exit %q err %v", out, isErr)
	}
}

func TestCodemodeInvalidImageStaysOutOfTheResult(t *testing.T) {
	ctx := context.Background()
	e, err := New(ctx, Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	out, isErr := findBuiltin(e, "codemode").Execute(ctx, map[string]any{
		"code": `await image({type:"image", data:"@@bad@@", mimeType:"image/png"})`,
	})
	if !isErr || strings.Contains(out, "@@bad@@") {
		t.Fatalf("result %q err %v", out, isErr)
	}
	last := out
	if i := strings.LastIndex(strings.TrimRight(out, "\n"), "\n"); i >= 0 {
		last = out[i+1:]
	}
	if !strings.HasPrefix(last, "Took ") {
		t.Fatalf("duration line %q in %q", last, out)
	}
}

func TestReplayToolsDropHiddenNamesInOnlyMode(t *testing.T) {
	e := &Engine{Opts: Options{Config: config.Config{Codemode: config.CodemodeSettings{Mode: "only"}}}}
	e.activeToolNames = []string{"codemode", "read"}
	got := e.presentTools([]ai.Tool{
		{Name: "read", Description: "read"},
		{Name: "codemode", Description: "code"},
	})
	if len(got) != 1 || got[0].Name != "codemode" {
		t.Fatalf("%v", got)
	}
}

func TestOnlyModeKeepsSkillsWithoutNamingReaders(t *testing.T) {
	agent := t.TempDir()
	writeSkill(t, agent, "demo", "Do the demo")
	e, err := New(context.Background(), Options{
		Cwd:          t.TempDir(),
		AgentDir:     agent,
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash", "read"},
		Config:       config.Config{Codemode: config.CodemodeSettings{Mode: "only"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if !strings.Contains(e.System, "<skills>") || !strings.Contains(e.System, "<name>demo</name>") {
		t.Fatalf("skills section missing:\n%s", e.System)
	}
	if !strings.Contains(e.System, "Load a skill's file when the task matches its description.") {
		t.Fatalf("hidden readers should keep an unnamed hint:\n%s", e.System)
	}
	if strings.Contains(e.System, "Use the read tool to load") || strings.Contains(e.System, "Use bash to load") {
		t.Fatalf("hidden readers were named:\n%s", e.System)
	}
	if strings.Contains(e.System, "- bash:") || strings.Contains(e.System, "- read:") ||
		strings.Contains(e.System, "PIGO_*") || strings.Contains(e.System, "Use read to examine") {
		t.Fatalf("hidden tools leaked into tools or rules:\n%s", e.System)
	}
}

func TestOnlyModePromptListsCodemodeAlone(t *testing.T) {
	e, err := New(context.Background(), Options{
		Cwd:          t.TempDir(),
		AgentDir:     t.TempDir(),
		NoExtensions: true,
		ToolAllow:    []string{"codemode", "bash", "read"},
		Config:       config.Config{Codemode: config.CodemodeSettings{Mode: "only"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if !strings.Contains(e.System, "<tools>\n- codemode: Run JavaScript that calls other tools\n\n") {
		t.Fatalf("tools section:\n%s", e.System)
	}
	if strings.Contains(e.System, "- bash:") || strings.Contains(e.System, "- read:") ||
		strings.Contains(e.System, "PIGO_*") || strings.Contains(e.System, "Use read to examine") {
		t.Fatalf("hidden tools leaked into tools or rules:\n%s", e.System)
	}
}

func findBuiltin(e *Engine, name string) tools.Tool {
	if e == nil || e.Tools == nil {
		return nil
	}
	for _, tool := range e.Tools.List() {
		if tool.Name() == name {
			return tool
		}
	}
	return nil
}
