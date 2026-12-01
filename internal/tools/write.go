package tools

import (
	"context"
	"fmt"
	"path/filepath"
)

// writeTool creates or overwrites a file.
type writeTool struct {
	cwd string
	fs  Runner
}

type writeParams struct {
	Path    string `json:"path" jsonschema:"description=Path to the file to write (relative or absolute)"`
	Content string `json:"content" jsonschema:"description=Content to write to the file"`
}

func (writeTool) Name() string { return "write" }

func (writeTool) PromptSnippet() string { return "Create or overwrite files" }

func (writeTool) PromptGuidelines() []string {
	return []string{"Use write only for new files or complete rewrites."}
}

func (writeTool) Description() string {
	return "Write content to a file, creating it (and parent directories) or overwriting it if it exists."
}

func (writeTool) Schema() map[string]any { return schemaFor(&writeParams{}) }

func (t writeTool) Execute(_ context.Context, args map[string]any) (string, bool) {
	var p writeParams
	if err := decodeArgs(args, &p); err != nil {
		return "invalid arguments: " + err.Error(), true
	}
	if p.Path == "" {
		return "path is required", true
	}
	path := resolvePath(t.cwd, p.Path)
	r := useRunner(t.fs)
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := r.MkdirAll(dir, 0o755); err != nil {
			return err.Error(), true
		}
	}
	return withFileMutation(path, func() (string, bool) {
		if err := r.WriteFile(path, []byte(p.Content), 0o644); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("Wrote %d bytes to %s.", len(p.Content), path), false
	})
}
