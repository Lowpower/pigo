package prompt

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/skills"
)

// Options controls system prompt construction.
type Options struct {
	Cwd            string
	AgentDir       string
	Custom         string
	Append         []string
	NoContextFiles bool
	ProjectTrusted bool
	Skills         []skills.Skill
	// Tools are the declared tools, in order. Hidden tools must be left out.
	Tools []ai.Tool
	// Selected are the enabled tool names, including ones hidden from the
	// declaration. Nil means Tools is both the selected and declared set.
	Selected []string
	// ToolSnippets are one-line tool descriptions keyed by tool name. Only
	// tools with a snippet are listed in the tools section.
	ToolSnippets map[string]string
	// ToolGuidelines are rule bullets keyed by tool name.
	ToolGuidelines map[string][]string
	// Guidelines is turn-only tool guidance. It is omitted when empty.
	Guidelines string
	// MCPServers is the mcp_servers section. Empty omits it.
	MCPServers string
	// PackageDir is the directory that holds README.md, docs, and examples.
	// The docs section records these paths even when the directory is missing.
	PackageDir string
}

const defaultPreamble = "You are an expert coding assistant operating inside pigo, a coding agent harness. " +
	"You help users by reading files, executing commands, editing code, and writing new files."

const customToolsNote = "In addition to the tools above, you may have access to other custom tools depending on the project."

// Build returns the system prompt.
func Build(opts Options) string {
	return Collect(opts).Render()
}

// Collect splits the system prompt into stable named sections.
func Collect(opts Options) SectionSet {
	custom := strings.TrimSpace(opts.Custom)
	if custom == "" {
		custom = readPromptFile(discoverSystemPromptFile(opts.Cwd, opts.AgentDir, opts.ProjectTrusted))
	}
	appendParts := opts.Append
	if len(appendParts) == 0 {
		if body := readPromptFile(discoverAppendSystemPromptFile(opts.Cwd, opts.AgentDir, opts.ProjectTrusted)); body != "" {
			appendParts = []string{body}
		}
	}
	var s SectionSet
	if custom != "" {
		s.Set(SectionPreamble, custom)
	} else {
		s.Set(SectionPreamble, defaultPreamble)
		s.setTagged(SectionTools, toolList(opts.Tools, opts.ToolSnippets))
		s.setTagged(SectionRules, buildRules(opts.Tools, opts.ToolGuidelines))
		s.setTagged(SectionDocs, docsSection(opts.PackageDir))
	}
	if g := strings.TrimSpace(opts.Guidelines); g != "" {
		s.setTagged(SectionGuidelines, g)
	}
	var appends []string
	for _, a := range appendParts {
		if strings.TrimSpace(a) == "" {
			continue
		}
		appends = append(appends, a)
	}
	if len(appends) > 0 {
		s.setTagged(SectionAddendum, strings.Join(appends, "\n"))
	}
	if !opts.NoContextFiles {
		s.setTagged(SectionProjectContext, renderProjectContext(loadContextFiles(opts.Cwd, opts.AgentDir)))
	}
	if tool := skillFileReadTool(opts.Tools, opts.Selected); tool != "" && len(opts.Skills) > 0 {
		s.setTagged(SectionSkills, strings.TrimSpace(skills.FormatForPrompt(opts.Skills, tool)))
	}
	if opts.Cwd != "" {
		s.setTagged(SectionCwd, strings.ReplaceAll(opts.Cwd, `\`, "/"))
	}
	if text := strings.TrimSpace(opts.MCPServers); text != "" {
		s.setTagged(SectionMCPServers, text)
	}
	return s
}

// PackageDir is the directory of README.md, docs, and examples.
// PIGO_PACKAGE_DIR wins. Otherwise it is the directory of the executable
// after symlink resolution.
func PackageDir() string {
	if dir := strings.TrimSpace(os.Getenv("PIGO_PACKAGE_DIR")); dir != "" {
		return dir
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe)
}

func docsSection(dir string) string {
	slash := func(elem string) string {
		return strings.ReplaceAll(filepath.Join(dir, elem), `\`, "/")
	}
	return strings.Join([]string{
		"pigo documentation (read only when the user asks about pigo itself, its extensions, themes, skills, or TUI):",
		"- Main documentation: " + slash("README.md"),
		"- Additional docs: " + slash("docs"),
		"- Examples: " + slash("examples") + " (extensions, skills, prompt templates, themes)",
		"- When reading pigo docs or examples, resolve docs/... under Additional docs and examples/... under Examples, not the current working directory",
		"- When asked about: extensions (docs/extensions.md, examples/extensions/), themes (docs/themes.md), skills (docs/skills.md), prompt templates (docs/prompt-templates.md), TUI (docs/usage.md), keybindings (docs/keybindings.md), providers (docs/providers.md), adding models (docs/models.md), pigo packages (docs/packages.md), environment variables (docs/environment.md), MCP servers (docs/mcp.md), codemode scripts and non-LLM models such as classifiers and image models (docs/codemode.md)",
		"- When working on pigo topics, read the docs and examples, and follow .md cross-references before implementing",
		"- Always read pigo .md files completely and follow links to related docs (e.g., docs/README.md)",
	}, "\n")
}

func toolList(tools []ai.Tool, snippets map[string]string) string {
	var lines []string
	for _, t := range tools {
		if snippet := snippets[t.Name]; snippet != "" {
			lines = append(lines, "- "+t.Name+": "+snippet)
		}
	}
	list := "(none)"
	if len(lines) > 0 {
		list = strings.Join(lines, "\n")
	}
	return list + "\n\n" + customToolsNote
}

func buildRules(tools []ai.Tool, guidelines map[string][]string) string {
	var rules []string
	seen := map[string]bool{}
	add := func(rule string) {
		rule = strings.TrimSpace(rule)
		if rule == "" || seen[rule] {
			return
		}
		seen[rule] = true
		rules = append(rules, rule)
	}
	have := map[string]bool{}
	for _, t := range tools {
		have[t.Name] = true
	}
	if (have["bash"] || have["powershell"]) && !have["grep"] && !have["find"] && !have["ls"] {
		switch {
		case have["bash"] && have["powershell"]:
			add("Use bash or PowerShell for file operations like listing, searching, and finding files")
		case have["powershell"]:
			add("Use PowerShell for file operations like listing, searching, and finding files")
		default:
			add("Use bash for file operations like ls, rg, find")
		}
	}
	for _, t := range tools {
		for _, rule := range guidelines[t.Name] {
			add(rule)
		}
	}
	add("Be concise in your responses")
	add("Show file paths clearly when working with files")
	var b strings.Builder
	for i, rule := range rules {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("- ")
		b.WriteString(rule)
	}
	return b.String()
}

type contextFile struct {
	path    string
	content string
}

func renderProjectContext(files []contextFile) string {
	if len(files) == 0 {
		return ""
	}
	parts := []string{"Project-specific instructions and guidelines:"}
	for _, f := range files {
		parts = append(parts, `<project_instructions path="`+f.path+`">`+"\n"+f.content+"\n</project_instructions>")
	}
	return strings.Join(parts, "\n\n")
}

func skillFileReadTool(declared []ai.Tool, selected []string) string {
	have := map[string]bool{}
	for _, t := range declared {
		have[t.Name] = true
	}
	for _, name := range []string{"read", "bash"} {
		if have[name] {
			return name
		}
	}
	if selected == nil {
		return ""
	}
	chosen := map[string]bool{}
	for _, name := range selected {
		chosen[name] = true
	}
	for _, name := range []string{"read", "bash"} {
		if chosen[name] {
			return "indirect"
		}
	}
	return ""
}

// ContextFilePaths returns the context files Build injects, in load order.
// The agent directory contributes first. Each later directory, from the
// filesystem root down to cwd, contributes at most one of
// AGENTS.override.md, AGENTS.md, AGENTS.MD, CLAUDE.md, or CLAUDE.MD.
func ContextFilePaths(cwd, agentDir string) []string {
	var paths []string
	seen := map[string]bool{}
	add := func(p string) {
		if p == "" || !fileExists(p) {
			return
		}
		key := contextPathKey(p)
		if seen[key] {
			return
		}
		seen[key] = true
		paths = append(paths, p)
	}
	if agentDir != "" {
		if abs, err := filepath.Abs(agentDir); err == nil {
			agentDir = abs
		}
		add(contextFileInDir(agentDir))
	}
	if cwd == "" {
		return paths
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		dir = filepath.Clean(cwd)
	}
	shadowed := shadowedContextFile(dir)
	var ancestors []string
	for {
		if p := contextFileInDir(dir); p != "" && !contextFileShadowed(dir, p, shadowed) {
			key := contextPathKey(p)
			if !seen[key] {
				ancestors = append([]string{p}, ancestors...)
				seen[key] = true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return append(paths, ancestors...)
}

// SystemPromptFilePaths returns discovered SYSTEM.md and APPEND_SYSTEM.md
// files that Build would load (CLI --system-prompt / --append-system-prompt
// still win when those options are set).
func SystemPromptFilePaths(cwd, agentDir string, trusted bool) []string {
	var out []string
	if p := discoverSystemPromptFile(cwd, agentDir, trusted); p != "" {
		out = append(out, p)
	}
	if p := discoverAppendSystemPromptFile(cwd, agentDir, trusted); p != "" {
		out = append(out, p)
	}
	return out
}

func discoverSystemPromptFile(cwd, agentDir string, trusted bool) string {
	if trusted && cwd != "" {
		if p := filepath.Join(cwd, ".pigo", "SYSTEM.md"); fileExists(p) {
			return p
		}
	}
	if agentDir != "" {
		if p := filepath.Join(agentDir, "SYSTEM.md"); fileExists(p) {
			return p
		}
	}
	return ""
}

func discoverAppendSystemPromptFile(cwd, agentDir string, trusted bool) string {
	if trusted && cwd != "" {
		if p := filepath.Join(cwd, ".pigo", "APPEND_SYSTEM.md"); fileExists(p) {
			return p
		}
	}
	if agentDir != "" {
		if p := filepath.Join(agentDir, "APPEND_SYSTEM.md"); fileExists(p) {
			return p
		}
	}
	return ""
}

func readPromptFile(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimRight(string(b), "\n")
}

func loadContextFiles(cwd, agentDir string) []contextFile {
	var files []contextFile
	for _, p := range ContextFilePaths(cwd, agentDir) {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		files = append(files, contextFile{path: p, content: string(b)})
	}
	return files
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}
