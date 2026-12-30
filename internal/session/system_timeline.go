package session

// SystemPromptUpdate is one later prompt change in provider-transcript order.
// Before is the number of non-system model messages that precede it.
type SystemPromptUpdate struct {
	Before  int
	Content string
}

// MidConvoSystem returns the baseline prompt and later prompt updates.
// A compaction checkpoint becomes the new baseline. Tool-only patches are omitted.
func MidConvoSystem(entries []Entry) (string, []SystemPromptUpdate) {
	var checkpoint *Entry
	for i := range entries {
		if entries[i].Type == "compaction" && entries[i].SystemMessage != nil {
			checkpoint = &entries[i]
		}
	}
	var after map[string]bool
	if checkpoint != nil {
		after = entriesAfter(entries, checkpoint.ID)
	}

	var st systemState
	baseline := ""
	started := false
	nonSystem := 0
	prev := ""
	var updates []SystemPromptUpdate

	apply := func(msg SystemMessage, before int, asBaseline bool) {
		st.apply(msg)
		prompt := st.result().Prompt
		if asBaseline || !started {
			baseline = prompt
			prev = prompt
			started = true
			return
		}
		if prompt == "" || prompt == prev {
			return
		}
		updates = append(updates, SystemPromptUpdate{Before: before, Content: prompt})
		prev = prompt
	}

	for _, e := range entries {
		if e.Type == "compaction" && e.SystemMessage != nil {
			st = systemState{}
			apply(*e.SystemMessage, nonSystem, true)
			continue
		}
		if msg, ok := systemFromEntry(e); ok {
			if checkpoint != nil && !after[e.ID] {
				continue
			}
			apply(msg, nonSystem, false)
			continue
		}
		nonSystem += len(RestoreAIMessages([]Entry{e}))
	}
	return baseline, updates
}
