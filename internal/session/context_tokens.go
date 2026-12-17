package session

import (
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/compaction"
)

// ContextOccupancy is the projected context size for msgs on branch.
// Provider usage is kept when the message that reported it is newer than the
// latest context_edit or compaction. Otherwise the system prompt, tool
// definitions, and non-system messages are estimated at ceil(chars/4).
func ContextOccupancy(branch []Entry, msgs []ai.Message, system string, tools []ai.Tool) int {
	if UsageStale(branch, msgs) {
		return compaction.ReestimateContextTokens(msgs, system, tools)
	}
	return compaction.ContextTokens(msgs, system, tools)
}

// UsageStale reports whether the newest valid assistant usage in msgs comes
// from an entry at or before the latest context_edit or compaction on branch.
// A usage past the projected transcript is not written yet, so it stays fresh.
func UsageStale(branch []Entry, msgs []ai.Message) bool {
	usageIdx := compaction.LastValidUsageIndex(msgs)
	if usageIdx < 0 {
		return false
	}
	invalid := latestInvalidatingIndex(branch)
	if invalid < 0 {
		return false
	}
	sources := projectedBranchIndexes(branch)
	if usageIdx >= len(sources) {
		return false
	}
	return sources[usageIdx] <= invalid
}

func latestInvalidatingIndex(branch []Entry) int {
	for i := len(branch) - 1; i >= 0; i-- {
		switch branch[i].Type {
		case "context_edit", "compaction":
			return i
		}
	}
	return -1
}

// projectedBranchIndexes maps each model-facing message to the index of its
// source entry on branch. The message order matches ModelMessages of the
// context entries.
func projectedBranchIndexes(branch []Entry) []int {
	idIndex := make(map[string]int, len(branch))
	for i, e := range branch {
		if e.ID != "" {
			idIndex[e.ID] = i
		}
	}
	proj := projectContext(BuildContextEntries(branch))
	out := make([]int, len(proj))
	for i, p := range proj {
		idx, ok := idIndex[p.id]
		if !ok {
			// An unmapped source cannot prove the usage is newer than the edit.
			idx = -1
		}
		out[i] = idx
	}
	return out
}
