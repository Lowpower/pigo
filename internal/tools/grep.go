package tools

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
)

const grepDefaultLimit = 100

// grepTool searches file contents for a pattern. Directory searches honor
// .gitignore when inside a git repository (ripgrep default).
type grepTool struct {
	cwd string
	fs  Runner
}

type grepParams struct {
	Pattern    string `json:"pattern" jsonschema:"description=Search pattern (regex or literal string)"`
	Path       string `json:"path,omitempty" jsonschema:"description=Directory or file to search (default: current directory)"`
	Glob       string `json:"glob,omitempty" jsonschema:"description=Filter files by glob pattern, e.g. '*.go' or '**/*_test.go'"`
	IgnoreCase bool   `json:"ignoreCase,omitempty" jsonschema:"description=Case-insensitive search (default: false)"`
	Literal    bool   `json:"literal,omitempty" jsonschema:"description=Treat pattern as a literal string instead of regex (default: false)"`
	Context    int    `json:"context,omitempty" jsonschema:"description=Number of lines to show before and after each match (default: 0)"`
	Limit      int    `json:"limit,omitempty" jsonschema:"description=Maximum number of matches to return (default: 100)"`
}

func (grepTool) Name() string { return "grep" }

func (grepTool) PromptSnippet() string {
	return "Search file contents for patterns (respects .gitignore)"
}

func (grepTool) PromptGuidelines() []string { return nil }

func (grepTool) Description() string {
	return "Search file contents for a pattern. Respects .gitignore inside git repositories. Returns matching lines with file paths and line numbers."
}

func (grepTool) Schema() map[string]any { return schemaFor(&grepParams{}) }

func (t grepTool) Execute(ctx context.Context, args map[string]any) (string, bool) {
	var p grepParams
	if err := decodeArgs(args, &p); err != nil {
		return "invalid arguments: " + err.Error(), true
	}
	if p.Pattern == "" {
		return "pattern is required", true
	}

	root := resolvePath(t.cwd, p.Path)
	r := useRunner(t.fs)
	info, statErr := r.Stat(root)
	if statErr != nil {
		return statErr.Error(), true
	}
	var g *globMatcher
	var err error
	if p.Glob != "" {
		if g, err = compileGrepGlob(p.Glob); err != nil {
			return "invalid glob: " + err.Error(), true
		}
	}
	limit := grepDefaultLimit
	if p.Limit > 0 {
		limit = p.Limit
	}

	if rg, lookErr := r.LookPath("rg"); lookErr == nil && rg != "" {
		searchRoot := runnerSearchPath(r, root)
		if out, isErr, ok := grepRipgrep(ctx, r, rg, searchRoot, info.IsDir, p, limit); ok {
			return out, isErr
		}
	}

	expr := p.Pattern
	if p.Literal {
		expr = regexp.QuoteMeta(expr)
	}
	if p.IgnoreCase {
		expr = "(?i)" + expr
	}
	re, err := regexp.Compile(expr)
	if err != nil {
		return "invalid pattern: " + err.Error(), true
	}

	var out strings.Builder
	count := 0
	truncated := false
	linesTruncated := false

	searchFile := func(path, rel string) bool {
		data, readErr := r.ReadFile(path)
		if readErr != nil || bytes.IndexByte(data, 0) >= 0 { // skip unreadable/binary
			return true
		}
		lines := strings.Split(string(data), "\n")
		for i, line := range lines {
			if !re.MatchString(line) {
				continue
			}
			if p.Context > 0 {
				lo := max(0, i-p.Context)
				hi := min(len(lines)-1, i+p.Context)
				for j := lo; j <= hi; j++ {
					sep := "-"
					if j == i {
						sep = ":"
					}
					text, cut := TruncateLine(lines[j], GrepMaxLineLength)
					if cut {
						linesTruncated = true
					}
					fmt.Fprintf(&out, "%s:%d%s%s\n", rel, j+1, sep, text)
				}
				out.WriteString("--\n")
			} else {
				text, cut := TruncateLine(line, GrepMaxLineLength)
				if cut {
					linesTruncated = true
				}
				fmt.Fprintf(&out, "%s:%d:%s\n", rel, i+1, text)
			}
			count++
			if count >= limit {
				truncated = true
				return false
			}
		}
		return true
	}

	if !info.IsDir {
		searchFile(root, filepath.ToSlash(root))
	} else {
		_ = walkUnignored(r, root, ignoreGitRequired, func(path, rel string) error {
			if g != nil && !g.Match(rel) {
				return nil
			}
			if !searchFile(path, rel) {
				return fs.SkipAll
			}
			return nil
		})
	}

	text, isErr, _ := finishGrepResult(p.Pattern, out.String(), count, truncated, limit, linesTruncated)
	return text, isErr
}
