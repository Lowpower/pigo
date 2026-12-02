package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
)

// editTool replaces text in a file. Each oldText must match a unique,
// non-overlapping region of the original file. Matching ignores a leading
// BOM and the file's newline style, and falls back to the pi v1.3.0 fuzzy
// normalization when the exact text is absent. All edits are applied against
// the original file, not incrementally.
type editTool struct {
	cwd string
	fs  Runner
}

type editReplace struct {
	OldText string `json:"oldText" jsonschema:"description=Exact text for one replacement. Must be unique in the original file and not overlap other edits."`
	NewText string `json:"newText" jsonschema:"description=Replacement text for this edit."`
}

type editParams struct {
	Path  string        `json:"path" jsonschema:"description=Path to the file to edit (relative or absolute)"`
	Edits []editReplace `json:"edits" jsonschema:"description=One or more exact-text replacements, each matched against the original file."`
}

func (editTool) Name() string { return "edit" }

func (editTool) PromptSnippet() string {
	return "Make precise file edits with exact text replacement, including multiple disjoint edits in one call"
}

func (editTool) PromptGuidelines() []string {
	return []string{
		"Use edit for precise changes (edits[].oldText must match exactly)",
		"When changing multiple separate locations in one file, use one edit call with multiple entries in edits[] instead of multiple edit calls",
		"Each edits[].oldText is matched against the original file, not after earlier edits are applied. Do not emit overlapping or nested edits. Merge nearby changes into one edit.",
		"Keep edits[].oldText as small as possible while still being unique in the file. Do not pad with large unchanged regions.",
	}
}

func (editTool) Description() string {
	return "Edit a file using exact text replacement. Every edit's oldText must match a unique, non-overlapping region of the original file. Merge nearby changes into one edit instead of overlapping edits."
}

func (editTool) Schema() map[string]any { return schemaFor(&editParams{}) }

func (t editTool) Execute(ctx context.Context, args map[string]any) (string, bool) {
	var p editParams
	if err := decodeArgs(normalizeEditArgs(args), &p); err != nil {
		return "invalid arguments: " + err.Error(), true
	}
	if p.Path == "" {
		return "path is required", true
	}
	if len(p.Edits) == 0 {
		return "edits must contain at least one replacement", true
	}
	displayPath := p.Path
	path := resolvePath(t.cwd, p.Path)
	return withFileMutation(path, func() (string, bool) {
		return t.applyEdits(ctx, path, displayPath, p.Edits)
	})
}

func splitBOM(raw []byte) (bom, text string) {
	prefix := []byte("\uFEFF")
	if bytes.HasPrefix(raw, prefix) {
		return "\uFEFF", string(raw[len(prefix):])
	}
	return "", string(raw)
}

func (t editTool) applyEdits(ctx context.Context, path, displayPath string, edits []editReplace) (string, bool) {
	r := useRunner(t.fs)
	raw, err := r.ReadFile(path)
	if err != nil {
		return err.Error(), true
	}
	bom, text := splitBOM(raw)
	ending := detectLineEnding(text)
	normalized := normalizeToLF(text)
	base, updated, errMsg := applyEditsToNormalizedContent(normalized, edits, displayPath)
	if errMsg != "" {
		return errMsg, true
	}
	final := bom + restoreLineEndings(updated, ending)
	if err := r.WriteFile(path, []byte(final), 0o644); err != nil {
		return err.Error(), true
	}
	diff, first := generateDiffString(base, updated, 4)
	storeDetails(ctx, editDetails{
		Diff:             diff,
		Patch:            generateUnifiedPatch(displayPath, base, updated, 4),
		FirstChangedLine: first,
	})
	return fmt.Sprintf("Successfully replaced %d block(s) in %s.", len(edits), displayPath), false
}

func (editTool) normalizeArgs(args map[string]any) map[string]any {
	return normalizeEditArgs(args)
}

func normalizeEditArgs(args map[string]any) map[string]any {
	if args == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(args)+1)
	for k, v := range args {
		out[k] = v
	}
	if s, ok := out["edits"].(string); ok {
		var parsed any
		if json.Unmarshal([]byte(s), &parsed) == nil {
			out["edits"] = parsed
		}
	}
	switch edits := out["edits"].(type) {
	case map[string]any:
		if isSingleEdit(edits) {
			out["edits"] = []any{edits}
		}
	}
	oldText, hasOld := out["oldText"].(string)
	newText, hasNew := out["newText"].(string)
	if hasOld && hasNew {
		edits, _ := out["edits"].([]any)
		edits = append(append([]any{}, edits...), map[string]any{"oldText": oldText, "newText": newText})
		out["edits"] = edits
		delete(out, "oldText")
		delete(out, "newText")
	}
	return out
}

func isSingleEdit(m map[string]any) bool {
	_, hasOld := m["oldText"].(string)
	_, hasNew := m["newText"].(string)
	return hasOld && hasNew
}
