package models

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// CLIModelRequest is one --model lookup against a catalog.
// Credentials only break ties. A unique match resolves even when nobody is authenticated.
type CLIModelRequest struct {
	// Text is the --model flag, including an optional :thinking suffix.
	Text string
	// Provider limits the search to one provider (--provider). Empty searches the whole list.
	Provider string
	// Authenticated providers currently have usable credentials.
	Authenticated []string
	// InlineAPIKey means --api-key was set. Stored credentials do not choose a provider.
	InlineAPIKey bool
	// Models is the catalog to search. Nil uses Catalog.
	Models []Model
}

// CLIModelCustom is an id that is not in the catalog, with a known provider.
// The caller warns and keeps this id.
type CLIModelCustom struct {
	Provider string
	// ModelID is ModelText without a valid thinking suffix.
	ModelID string
	// ModelText is the id as typed, including a :level suffix.
	ModelText string
	// Thinking is set when ModelText ends in a valid thinking level.
	Thinking string
}

// CLIModelResult is the catalog row selected for --model.
// Found is false when nothing in the catalog matched.
// Custom is set only when a provider is known, so the caller can keep that id.
type CLIModelResult struct {
	Model Model
	Found bool
	// Thinking is set when a trailing :level selected this catalog model.
	Thinking string
	Custom   *CLIModelCustom
}

// datedModelID matches a trailing -YYYYMMDD version stamp.
var datedModelID = regexp.MustCompile(`-\d{8}$`)

// ResolveCLIModel selects one catalog model for a --model flag.
// Exact ids are tried first. A miss then matches id or name substrings.
// Several providers offering the same id resolve to the single authenticated provider.
// Zero or several authenticated providers is an error that lists every provider/id.
// A provider/id prefix is only a hint: the whole string may be another provider's id.
// An unknown --provider, or a miss that names no provider, is an error.
func ResolveCLIModel(req CLIModelRequest) (CLIModelResult, error) {
	original := strings.TrimSpace(req.Text)
	if original == "" {
		return CLIModelResult{}, nil
	}
	list := req.Models
	if list == nil {
		list = Catalog()
	}
	pool := list
	constrained := false
	if constraint := strings.TrimSpace(req.Provider); constraint != "" {
		constrained = true
		var filtered []Model
		for _, m := range list {
			if strings.EqualFold(m.Provider, constraint) {
				filtered = append(filtered, m)
			}
		}
		if len(filtered) == 0 {
			return CLIModelResult{}, unknownProvider(constraint)
		}
		pool = filtered
	}

	usable := map[string]bool{}
	if !req.InlineAPIKey {
		for _, id := range req.Authenticated {
			usable[strings.ToLower(id)] = true
		}
	}
	isUsable := func(provider string) bool {
		return usable[strings.ToLower(provider)]
	}

	res, err := resolveCLIText(original, original, pool, isUsable, req.InlineAPIKey)
	if err != nil || res.Found {
		return res, err
	}
	custom := customCLIModel(original, pool, constrained)
	if custom == nil {
		return CLIModelResult{}, modelNotFound(original)
	}
	return CLIModelResult{Custom: custom}, nil
}

// resolveCLIText matches text, then a trailing :thinking level.
// original is the flag text used in errors.
func resolveCLIText(text, original string, pool []Model, isUsable func(string) bool, inline bool) (CLIModelResult, error) {
	if strings.TrimSpace(text) == "" {
		return CLIModelResult{}, nil
	}
	if res, ok, err := selectCLIReference(text, original, pool, isUsable, inline); ok || err != nil {
		return res, err
	}
	if res, ok, err := selectCLIFuzzy(fuzzyMatches(text, pool), original, isUsable, inline); ok || err != nil {
		return res, err
	}
	base, level, ok := splitThinking(text)
	if !ok {
		return CLIModelResult{}, nil
	}
	inner, err := resolveCLIText(base, original, pool, isUsable, inline)
	if err != nil || !inner.Found {
		return CLIModelResult{}, err
	}
	inner.Thinking = level
	return inner, nil
}

// selectCLIReference resolves an exact id, or a provider/rest hint.
// The named provider may fuzzy-match within its own models.
func selectCLIReference(text, original string, pool []Model, isUsable func(string) bool, inline bool) (CLIModelResult, bool, error) {
	lowerText := strings.ToLower(text)
	var raw []Model
	for _, m := range pool {
		if strings.ToLower(m.ID) == lowerText {
			raw = append(raw, m)
		}
	}
	named, hasNamed := namedModel(text, pool, raw)
	return tieBreakCLI(original, named, hasNamed, raw, isUsable, inline)
}

func tieBreakCLI(original string, named Model, hasNamed bool, raw []Model, isUsable func(string) bool, inline bool) (CLIModelResult, bool, error) {
	var others []Model
	for _, m := range raw {
		if hasNamed && m.Provider == named.Provider && m.ID == named.ID {
			continue
		}
		others = append(others, m)
	}
	candidates := others
	if hasNamed {
		candidates = append([]Model{named}, others...)
	}
	if len(candidates) == 0 {
		return CLIModelResult{}, false, nil
	}
	if oneProvider(candidates) {
		return CLIModelResult{Model: candidates[0], Found: true}, true, nil
	}
	if hasNamed && isUsable(named.Provider) {
		return CLIModelResult{Model: named, Found: true}, true, nil
	}
	var usableOthers []Model
	for _, m := range others {
		if isUsable(m.Provider) {
			usableOthers = append(usableOthers, m)
		}
	}
	if len(usableOthers) == 1 {
		return CLIModelResult{Model: usableOthers[0], Found: true}, true, nil
	}
	if len(usableOthers) == 0 && hasNamed {
		return CLIModelResult{Model: named, Found: true}, true, nil
	}
	return CLIModelResult{}, true, ambiguousCLIModel(original, candidates, len(usableOthers), inline)
}

func selectCLIFuzzy(matches []Model, original string, isUsable func(string) bool, inline bool) (CLIModelResult, bool, error) {
	if len(matches) == 0 {
		return CLIModelResult{}, false, nil
	}
	var usableMatches []Model
	if !oneProvider(matches) {
		for _, m := range matches {
			if isUsable(m.Provider) {
				usableMatches = append(usableMatches, m)
			}
		}
	}
	pool := matches
	if len(usableMatches) > 0 {
		pool = usableMatches
	}
	best, ok := bestFuzzyMatch(pool)
	if !ok {
		return CLIModelResult{}, false, nil
	}
	var tied []Model
	for _, m := range pool {
		if m.ID == best.ID {
			tied = append(tied, m)
		}
	}
	if oneProvider(tied) {
		return CLIModelResult{Model: best, Found: true}, true, nil
	}
	usableCount := 0
	if len(usableMatches) > 0 {
		usableCount = len(tied)
	}
	return CLIModelResult{}, true, ambiguousCLIModel(original, tied, usableCount, inline)
}

func fuzzyMatches(text string, models []Model) []Model {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return nil
	}
	var out []Model
	for _, m := range models {
		if strings.Contains(strings.ToLower(m.ID), lower) || strings.Contains(strings.ToLower(m.Name), lower) {
			out = append(out, m)
		}
	}
	return out
}

// bestFuzzyMatch prefers the lowest rank, then an alias over a dated id, then the greatest id.
func bestFuzzyMatch(matches []Model) (Model, bool) {
	if len(matches) == 0 {
		return Model{}, false
	}
	lowest := matches[0].Rank
	for _, m := range matches[1:] {
		if m.Rank < lowest {
			lowest = m.Rank
		}
	}
	ranked := make([]Model, 0, len(matches))
	for _, m := range matches {
		if m.Rank == lowest {
			ranked = append(ranked, m)
		}
	}
	var aliases []Model
	for _, m := range ranked {
		if isModelAlias(m.ID) {
			aliases = append(aliases, m)
		}
	}
	pool := ranked
	if len(aliases) > 0 {
		pool = aliases
	}
	best := pool[0]
	for _, m := range pool[1:] {
		if m.ID > best.ID {
			best = m
		}
	}
	return best, true
}

func isModelAlias(id string) bool {
	return strings.HasSuffix(id, "-latest") || !datedModelID.MatchString(id)
}

func customCLIModel(text string, pool []Model, constrained bool) *CLIModelCustom {
	provider, modelText, named := splitProviderPrefix(text, pool)
	var anchor Model
	var ok bool
	if constrained {
		if len(pool) == 0 {
			return nil
		}
		anchor, ok = pool[0], true
	} else if named {
		for _, m := range pool {
			if m.Provider == provider {
				anchor, ok = m, true
				break
			}
		}
	}
	if !ok {
		return nil
	}
	if !named {
		modelText = text
	}
	modelID, thinking := modelText, ""
	if base, level, stripped := splitThinking(modelText); stripped {
		modelID = base
		thinking = level
	}
	return &CLIModelCustom{
		Provider:  anchor.Provider,
		ModelID:   modelID,
		ModelText: modelText,
		Thinking:  thinking,
	}
}

func splitProviderPrefix(text string, models []Model) (provider, modelText string, ok bool) {
	slash := strings.Index(text, "/")
	if slash < 0 {
		return "", "", false
	}
	prefix := strings.TrimSpace(text[:slash])
	modelText = strings.TrimSpace(text[slash+1:])
	if prefix == "" || modelText == "" {
		return "", "", false
	}
	for _, m := range models {
		if strings.EqualFold(m.Provider, prefix) {
			return m.Provider, modelText, true
		}
	}
	return "", "", false
}

func splitThinking(text string) (base, level string, ok bool) {
	i := strings.LastIndex(text, ":")
	if i < 0 || !IsThinkingLevel(text[i+1:]) {
		return "", "", false
	}
	return strings.TrimSpace(text[:i]), strings.ToLower(strings.TrimSpace(text[i+1:])), true
}

func unknownProvider(provider string) error {
	// Message text matches pi v1.3.0 resolveCliModel.
	return fmt.Errorf("Unknown provider %q. Use --list-models to see available providers/models.", provider) //nolint:revive,staticcheck // pi CLI text
}

func modelNotFound(text string) error {
	// Message text matches pi v1.3.0 resolveCliModel.
	return fmt.Errorf("Model %q not found. Use --list-models to see available models.", text) //nolint:revive,staticcheck // pi CLI text
}

// AmbiguousExactPatterns reports patterns whose exact model id is offered by
// more than one provider in list. Glob patterns stay on ResolvePatternsIn and
// do not warn here. The match set is not changed.
func AmbiguousExactPatterns(patterns []string, list []Model) []string {
	var out []string
	for _, raw := range patterns {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		pattern := stripThinkingSuffix(raw)
		if pattern == "" || strings.ContainsAny(pattern, "*?[]") {
			continue
		}
		seen := map[string]bool{}
		var names []string
		lower := strings.ToLower(pattern)
		for _, m := range list {
			if strings.ToLower(m.ID) != lower || seen[m.Provider] {
				continue
			}
			seen[m.Provider] = true
			names = append(names, m.Provider)
		}
		if len(names) < 2 {
			continue
		}
		sort.Strings(names)
		out = append(out, fmt.Sprintf("Pattern %q matches several providers: %s. Use provider/id to choose one.", raw, strings.Join(names, ", ")))
	}
	return out
}

func stripThinkingSuffix(text string) string {
	i := strings.LastIndex(text, ":")
	if i < 0 || !IsThinkingLevel(text[i+1:]) {
		return strings.TrimSpace(text)
	}
	return strings.TrimSpace(text[:i])
}

// namedModel is the provider/rest hint when the prefix is a provider in pool.
// The provider's own id wins, then a raw id equal to the whole text on that
// provider, then the best fuzzy match among that provider's models.
func namedModel(text string, pool, raw []Model) (Model, bool) {
	provider, modelText, ok := splitProviderPrefix(text, pool)
	if !ok {
		return Model{}, false
	}
	var providerModels []Model
	for _, m := range pool {
		if m.Provider == provider {
			providerModels = append(providerModels, m)
		}
	}
	lowerModel := strings.ToLower(modelText)
	for _, m := range providerModels {
		if strings.ToLower(m.ID) == lowerModel {
			return m, true
		}
	}
	for _, m := range raw {
		if m.Provider == provider {
			return m, true
		}
	}
	if m, ok := bestFuzzyMatch(fuzzyMatches(modelText, providerModels)); ok {
		return m, true
	}
	return Model{}, false
}

func oneProvider(list []Model) bool {
	if len(list) == 0 {
		return false
	}
	first := list[0].Provider
	for _, m := range list[1:] {
		if m.Provider != first {
			return false
		}
	}
	return true
}

func ambiguousCLIModel(text string, candidates []Model, usableCount int, inline bool) error {
	seen := map[string]bool{}
	matches := make([]string, 0, len(candidates))
	for _, m := range candidates {
		label := m.Provider + "/" + m.ID
		if seen[label] {
			continue
		}
		seen[label] = true
		matches = append(matches, label)
	}
	sort.Strings(matches)
	hint := "More than one matching provider is authenticated."
	if inline {
		hint = "--api-key does not choose a provider."
	} else if usableCount == 0 {
		hint = "No matching provider is authenticated."
	}
	// Message text matches pi v1.3.0 resolveCliModel, including the capital and period.
	return fmt.Errorf("Model %q is ambiguous across providers: %s. %s Use --provider or provider/model.", text, strings.Join(matches, ", "), hint) //nolint:revive,staticcheck // pi CLI text
}
