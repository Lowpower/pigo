package runtime

import (
	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/models"
	"github.com/Lowpower/pigo/internal/session"
)

// withMidConvoSystem keeps later prompt updates in place for models that
// accept mid-conversation system messages. Other models still receive the
// folded prompt as the single leading system string.
func (e *Engine) withMidConvoSystem(req ai.Context, opts ai.Options) ai.Context {
	if e == nil || e.Opts.Session == nil {
		return req
	}
	provider := opts.Provider
	if provider == "" {
		provider = e.Provider
	}
	model, ok := models.Lookup(provider, opts.Model)
	if !ok || model.Compat == nil || !model.Compat.SupportsMidConvoSystemMessages {
		return req
	}
	if models.APIFor(provider, opts.Model) != "openai-completions" {
		return req
	}
	baseline, updates := session.MidConvoSystem(session.ContextEntries(e.Opts.Session))
	if len(updates) == 0 || baseline == "" {
		return req
	}
	latest := session.ReplaySystem(e.Opts.Session.GetBranch("")).Prompt
	if req.System != "" && latest != "" && req.System != latest {
		return req
	}
	req.System = baseline
	req.Messages = mergeSystemUpdates(updates, req.Messages)
	return req
}

func mergeSystemUpdates(updates []session.SystemPromptUpdate, live []ai.Message) []ai.Message {
	out := append([]ai.Message(nil), live...)
	shift := 0
	for _, up := range updates {
		msg := ai.Message{Role: ai.RoleSystem, Content: up.Content}
		at := up.Before + shift
		if at > len(out) {
			at = len(out)
		}
		if at < len(out) && out[at].Role == ai.RoleSystem && out[at].Content == up.Content {
			shift++
			continue
		}
		out = insertAIMessage(out, at, msg)
		shift++
	}
	return out
}
