// Package skills loads SKILL.md documents and renders them into the prompt.
package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Skill is one SKILL.md document.
type Skill struct {
	Name        string
	Description string
	FilePath    string
	Body        string
	DisableLLM  bool
	Source      string // user | project | extra
}

const maxDescriptionLen = 1024

// Diagnostic is one skill-load warning. Message is the full startup sentence.
type Diagnostic struct {
	Path    string
	Message string
}

// FormatWarnings returns each diagnostic sentence. An empty input returns nil.
func FormatWarnings(ds []Diagnostic) []string {
	if len(ds) == 0 {
		return nil
	}
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.Message
	}
	return out
}

// Discover walks the skill directories and extra paths.
// Project skills are scanned before user skills. The first skill of a name wins.
// A second path to the same file, including a symlink, is skipped with no diagnostic.
// Directory discovery follows ListCandidates: symlinks, ignore files, and SKILL.md
// roots. Standalone .md files are kept only as direct children of ~/.pigo/agent/skills,
// .pigo/skills, package skill directories, and other extra directories that are not
// .agents/skills.
func Discover(cwd, agentDir string, extra []string, includeDefaults, includeProject bool) ([]Skill, []Diagnostic) {
	var dirs []dirSrc
	if includeDefaults {
		if includeProject && cwd != "" {
			dirs = append(dirs, dirSrc{path: filepath.Join(cwd, ".pigo", "skills"), source: "project", allowRootMD: true})
		}
		dirs = append(dirs, dirSrc{path: filepath.Join(agentDir, "skills"), source: "user", allowRootMD: true})
	}
	for _, p := range extra {
		dirs = append(dirs, dirSrc{path: p, source: "extra", allowRootMD: standaloneMarkdownRoot(p)})
	}
	seenName := map[string]Skill{}
	seenReal := map[string]bool{}
	var out []Skill
	var diags []Diagnostic
	for _, d := range dirs {
		found, more := walk(d.path, d.source, d.allowRootMD)
		diags = append(diags, more...)
		for _, s := range found {
			resolved := canonicalPath(s.FilePath)
			if seenReal[resolved] {
				continue
			}
			key := strings.ToLower(s.Name)
			if prev, ok := seenName[key]; ok {
				diags = append(diags, Diagnostic{
					Path:    s.FilePath,
					Message: fmt.Sprintf("Warning: skill %q in %s conflicts with %s", s.Name, s.FilePath, prev.FilePath),
				})
				continue
			}
			seenName[key] = s
			seenReal[resolved] = true
			out = append(out, s)
		}
	}
	return out, diags
}

type dirSrc struct {
	path, source string
	allowRootMD  bool
}

func walk(root, source string, allowRootMarkdown bool) ([]Skill, []Diagnostic) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, nil
	}
	if !info.IsDir() {
		s, diags := loadFile(root, source)
		if s.FilePath == "" {
			return nil, diags
		}
		return []Skill{s}, diags
	}
	var found []Skill
	var diags []Diagnostic
	for _, path := range ListCandidates(root, allowRootMarkdown) {
		s, more := loadFile(path, source)
		diags = append(diags, more...)
		if s.FilePath != "" {
			found = append(found, s)
		}
	}
	return found, diags
}

func loadFile(path, source string) (Skill, []Diagnostic) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, nil
	}
	text := string(b)
	declared := strings.EqualFold(filepath.Base(path), "SKILL.md")
	fm, body, err := ParseFrontmatter(text)
	if err != nil {
		if !declared {
			return Skill{}, nil
		}
		return Skill{}, []Diagnostic{{
			Path:    path,
			Message: fmt.Sprintf("Warning: malformed skill frontmatter in %s: %s", path, err.Error()),
		}}
	}
	desc := strings.TrimSpace(fm["description"])
	if desc == "" {
		if !declared {
			return Skill{}, nil
		}
		return Skill{}, []Diagnostic{{
			Path:    path,
			Message: fmt.Sprintf("Warning: skill in %s has no description", path),
		}}
	}
	name := fm["name"]
	if name == "" {
		name = filepath.Base(filepath.Dir(path))
		if strings.EqualFold(filepath.Base(path), "SKILL.md") && name == "." {
			name = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
	}
	name = strings.ToLower(name)
	var diags []Diagnostic
	if !validName(name) {
		diags = append(diags, Diagnostic{
			Path:    path,
			Message: fmt.Sprintf("Warning: skill in %s has invalid name %q", path, name),
		})
	}
	if utf8.RuneCountInString(desc) > maxDescriptionLen {
		diags = append(diags, Diagnostic{
			Path:    path,
			Message: fmt.Sprintf("Warning: skill in %s has a description longer than 1024 characters", path),
		})
	}
	return Skill{
		Name:        name,
		Description: desc,
		FilePath:    path,
		Body:        body,
		DisableLLM:  fm["disable-model-invocation"] == "true",
		Source:      source,
	}, diags
}

func canonicalPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

func validName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	if name[0] == '-' || name[len(name)-1] == '-' || strings.Contains(name, "--") {
		return false
	}
	for _, r := range name {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// ParseFrontmatter splits optional YAML --- frontmatter from a markdown body.
// A leading UTF-8 BOM is ignored. A missing or unclosed fence is not an error.
// Closed YAML that cannot be parsed, or that is not a mapping, returns an error.
func ParseFrontmatter(s string) (map[string]string, string, error) {
	s = strings.TrimPrefix(s, "\uFEFF")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	yamlSrc, body, closed := splitFrontmatter(s)
	if !closed {
		return map[string]string{}, s, nil
	}
	fm, err := frontmatterMap(yamlSrc)
	if err != nil {
		return nil, body, err
	}
	return fm, body, nil
}

// splitFrontmatter finds a closing fence that is a line whose text is exactly "---".
// The closing line may be the last line of the file.
func splitFrontmatter(s string) (yamlSrc, body string, closed bool) {
	const open = "---\n"
	if !strings.HasPrefix(s, open) {
		return "", s, false
	}
	rest := s[len(open):]
	lineStart := 0
	for {
		nl := strings.IndexByte(rest[lineStart:], '\n')
		var line string
		next := len(rest)
		if nl >= 0 {
			line = rest[lineStart : lineStart+nl]
			next = lineStart + nl + 1
		} else {
			line = rest[lineStart:]
		}
		if line == "---" {
			return rest[:lineStart], strings.TrimSpace(rest[next:]), true
		}
		if nl < 0 {
			return "", s, false
		}
		lineStart = next
	}
}

func frontmatterMap(src string) (map[string]string, error) {
	if strings.TrimSpace(src) == "" {
		return map[string]string{}, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, err
	}
	if doc.IsZero() || len(doc.Content) == 0 {
		return map[string]string{}, nil
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, errNotMapping
	}
	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return map[string]string{}, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, errNotMapping
	}
	if len(root.Content)%2 != 0 {
		return nil, errNotMapping
	}
	out := make(map[string]string, len(root.Content)/2)
	for i := 0; i < len(root.Content); i += 2 {
		key := root.Content[i]
		if key.Kind != yaml.ScalarNode {
			return nil, errNotMapping
		}
		val, err := frontmatterValue(root.Content[i+1])
		if err != nil {
			return nil, err
		}
		out[key.Value] = val
	}
	return out, nil
}

var errNotMapping = errors.New("frontmatter is not a mapping")

func frontmatterValue(n *yaml.Node) (string, error) {
	switch n.Kind {
	case yaml.ScalarNode:
		return n.Value, nil
	case yaml.AliasNode:
		if n.Alias == nil {
			return "", errors.New("frontmatter alias is unresolved")
		}
		return frontmatterValue(n.Alias)
	case yaml.SequenceNode, yaml.MappingNode:
		b, err := yaml.Marshal(n)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(b)), nil
	default:
		return "", errNotMapping
	}
}

// FormatForPrompt renders the skill catalog for the system prompt: a short
// instruction followed by the <available_skills> XML block. It returns "" when
// no skill may be invoked by the model.
// fileReadTool is "read" (default), "bash", or "indirect".
// "indirect" is a reader that stays enabled but is hidden from the model,
// so the hint names no tool. An empty value stays "read".
func FormatForPrompt(skills []Skill, fileReadTool ...string) string {
	tool := "read"
	if len(fileReadTool) > 0 && fileReadTool[0] != "" {
		tool = fileReadTool[0]
	}
	var visible []Skill
	for _, s := range skills {
		if !s.DisableLLM {
			visible = append(visible, s)
		}
	}
	if len(visible) == 0 {
		return ""
	}
	load := "Use the read tool to load a skill's file when the task matches its description."
	switch tool {
	case "bash":
		load = "Use bash to load a skill's file when the task matches its description."
	case "indirect":
		load = "Load a skill's file when the task matches its description."
	}
	lines := []string{
		"The following skills provide specialized instructions for specific tasks.",
		load,
		"When a skill file references a relative path, resolve it against the skill directory (parent of SKILL.md / dirname of the path) and use that absolute path in tool commands.",
		"",
		"<available_skills>",
	}
	for _, s := range visible {
		lines = append(lines,
			"  <skill>",
			"    <name>"+xmlEscaper.Replace(s.Name)+"</name>",
			"    <description>"+xmlEscaper.Replace(s.Description)+"</description>",
			"    <location>"+xmlEscaper.Replace(s.FilePath)+"</location>",
			"  </skill>",
		)
	}
	lines = append(lines, "</available_skills>")
	return strings.Join(lines, "\n")
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// ExpandCommand turns `/skill:name args` into the XML payload injected into the prompt.
func ExpandCommand(skills []Skill, name, args string) (string, bool) {
	name = strings.TrimPrefix(strings.ToLower(name), "skill:")
	for _, s := range skills {
		if s.Name == name {
			var b strings.Builder
			b.WriteString(`<skill name="`)
			b.WriteString(s.Name)
			b.WriteString(`" location="`)
			b.WriteString(s.FilePath)
			b.WriteString("\">\n")
			b.WriteString(s.Body)
			if args != "" {
				b.WriteString("\n\narguments: ")
				b.WriteString(args)
			}
			b.WriteString("\n</skill>")
			return b.String(), true
		}
	}
	return "", false
}
