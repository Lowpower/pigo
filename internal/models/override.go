package models

import (
	"bytes"
	"encoding/json"
	"strings"
)

// modelOverride is one models.json modelOverrides value.
// Pointers and nil slices distinguish a missing key from an explicit zero.
type modelOverride struct {
	Name                          *string                   `json:"name"`
	Rank                          *int                      `json:"rank"`
	Label                         *string                   `json:"label"`
	Reasoning                     *bool                     `json:"reasoning"`
	ThinkingLevelMap              map[string]*string        `json:"thinkingLevelMap"`
	Input                         *[]string                 `json:"input"`
	InputLimits                   *InputLimits              `json:"inputLimits"`
	Cost                          *costOverride             `json:"cost"`
	PromptCache                   *promptCacheOverride      `json:"promptCache"`
	ContextWindow                 *int                      `json:"contextWindow"`
	MaxTokens                     *int                      `json:"maxTokens"`
	SamplingParams                map[string]any            `json:"samplingParams"`
	SamplingParamsByThinkingLevel map[string]map[string]any `json:"samplingParamsByThinkingLevel"`
	Headers                       map[string]string         `json:"headers"`
	Compat                        json.RawMessage           `json:"compat"`
}

type costOverride struct {
	Input      *float64   `json:"input"`
	Output     *float64   `json:"output"`
	CacheRead  *float64   `json:"cacheRead"`
	CacheWrite *float64   `json:"cacheWrite"`
	Tiers      []CostTier `json:"tiers"`
}

type promptCacheOverride struct {
	Short *int `json:"short"`
	Long  *int `json:"long"`
}

var nestedCompatKeys = []string{
	"openRouterRouting",
	"vercelGatewayRouting",
	"chatTemplateKwargs",
	"chatTemplateArgs",
}

func cleanModelOverrides(in map[string]modelOverride) map[string]modelOverride {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]modelOverride, len(in))
	for id, over := range in {
		if id == "" {
			continue
		}
		out[id] = over
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// applyModelOverrides patches chat models that already exist.
// Unknown ids are ignored. models[] headers win over override headers.
func applyModelOverrides(providerID string, list []Model) []Model {
	overs := userModelOverrides(providerID)
	if len(overs) == 0 {
		return list
	}
	out := append([]Model(nil), list...)
	for i, m := range out {
		if m.ModelType() != "chat" {
			continue
		}
		over, ok := overs[m.ID]
		if !ok {
			continue
		}
		out[i] = applyOneOverride(m, over)
	}
	return out
}

func applyOneOverride(m Model, over modelOverride) Model {
	if over.Name != nil {
		m.Name = *over.Name
	}
	if over.Rank != nil {
		m.Rank = *over.Rank
	}
	if over.Label != nil {
		m.Label = *over.Label
	}
	if over.Reasoning != nil {
		v := *over.Reasoning
		m.Reasoning = &v
	}
	if over.ContextWindow != nil {
		m.ContextWindow = *over.ContextWindow
	}
	if over.MaxTokens != nil {
		m.MaxTokens = *over.MaxTokens
	}
	if over.Input != nil {
		m.Input = append([]string(nil), (*over.Input)...)
	}
	if over.InputLimits != nil {
		m.InputLimits = mergeInputLimits(m.InputLimits, over.InputLimits)
	}
	if over.Cost != nil {
		m.Cost = applyCostOverride(m.Cost, over.Cost)
	}
	if over.PromptCache != nil {
		m.PromptCache = applyPromptCacheOverride(m.PromptCache, over.PromptCache)
	}
	if over.ThinkingLevelMap != nil {
		m.ThinkingLevelMap = mergeThinkingLevelMap(m.ThinkingLevelMap, over.ThinkingLevelMap)
	}
	if len(over.SamplingParams) > 0 {
		m.SamplingParams = MergeSamplingParams(m.SamplingParams, over.SamplingParams)
	}
	if len(over.SamplingParamsByThinkingLevel) > 0 {
		m.SamplingParamsByThinkingLevel = mergeSamplingByLevel(m.SamplingParamsByThinkingLevel, over.SamplingParamsByThinkingLevel)
	}
	if len(over.Headers) > 0 {
		m.Headers = layerHeaders(over.Headers, m.Headers)
	}
	if !rawNull(over.Compat) {
		m.Compat = applyCompatOverride(m.Compat, over.Compat)
	}
	return m
}

func applyCostOverride(base *Cost, over *costOverride) *Cost {
	out := &Cost{}
	if base != nil {
		*out = *base
		out.Tiers = append([]CostTier(nil), base.Tiers...)
	}
	if over.Input != nil {
		out.Input = *over.Input
	}
	if over.Output != nil {
		out.Output = *over.Output
	}
	if over.CacheRead != nil {
		out.CacheRead = *over.CacheRead
	}
	if over.CacheWrite != nil {
		out.CacheWrite = *over.CacheWrite
	}
	if over.Tiers != nil {
		out.Tiers = append([]CostTier(nil), over.Tiers...)
	}
	return out
}

func applyPromptCacheOverride(base *PromptCache, over *promptCacheOverride) *PromptCache {
	out := PromptCache{}
	if base != nil {
		out = *base
	}
	if over.Short != nil {
		out.Short = *over.Short
	}
	if over.Long != nil {
		out.Long = *over.Long
	}
	return &out
}

func mergeThinkingLevelMap(base, extra map[string]*string) map[string]*string {
	out := make(map[string]*string, len(base)+len(extra))
	for k, v := range base {
		out[k] = cloneStringPtr(v)
	}
	for k, v := range extra {
		out[k] = cloneStringPtr(v)
	}
	return out
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	s := *v
	return &s
}

// layerHeaders puts over on top of under. Empty values are skipped.
// Names match without regard to letter case, and the winning layer's spelling is kept.
func layerHeaders(under, over map[string]string) map[string]string {
	out := make(map[string]string)
	write := func(name, value string) {
		if value == "" {
			return
		}
		for existing := range out {
			if strings.EqualFold(existing, name) && existing != name {
				delete(out, existing)
			}
		}
		out[name] = value
	}
	for name, value := range under {
		write(name, value)
	}
	for name, value := range over {
		write(name, value)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyCompatOverride(base *Compat, raw json.RawMessage) *Compat {
	if rawNull(raw) {
		return base
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || len(fields) == 0 {
		return base
	}
	nested := map[string]json.RawMessage{}
	for _, key := range nestedCompatKeys {
		if value, ok := fields[key]; ok {
			nested[key] = value
			delete(fields, key)
		}
	}
	out := cloneCompat(base)
	for key, value := range fields {
		one, err := json.Marshal(map[string]json.RawMessage{key: value})
		if err != nil {
			continue
		}
		if err := json.Unmarshal(one, out); err != nil {
			continue
		}
	}
	if value, ok := nested["openRouterRouting"]; ok {
		out.OpenRouterRouting = mergeRoutingOverride(out.OpenRouterRouting, value)
	}
	if value, ok := nested["vercelGatewayRouting"]; ok {
		out.VercelGatewayRouting = mergeVercelOverride(out.VercelGatewayRouting, value)
	}
	if value, ok := nested["chatTemplateKwargs"]; ok {
		out.ChatTemplateKwargs = mergeTemplateValue(out.ChatTemplateKwargs, value)
	}
	if value, ok := nested["chatTemplateArgs"]; ok {
		out.ChatTemplateArgs = mergeTemplateValue(out.ChatTemplateArgs, value)
	}
	return out
}

func cloneCompat(in *Compat) *Compat {
	if in == nil {
		return &Compat{}
	}
	out := *in
	cloneCompatPointers(&out, in)
	return &out
}

func mergeRoutingOverride(base map[string]any, raw json.RawMessage) map[string]any {
	if rawNull(raw) {
		return base
	}
	var extra map[string]any
	if err := json.Unmarshal(raw, &extra); err != nil || len(extra) == 0 {
		return base
	}
	return shallowMergeAnyMap(base, extra)
}

func mergeTemplateValue(base any, raw json.RawMessage) any {
	if rawNull(raw) {
		return base
	}
	var extra any
	if err := json.Unmarshal(raw, &extra); err != nil {
		return base
	}
	obj, ok := extra.(map[string]any)
	if !ok {
		return extra
	}
	if len(obj) == 0 {
		return base
	}
	current, ok := base.(map[string]any)
	if !ok || current == nil {
		return obj
	}
	return shallowMergeAnyMap(current, obj)
}

func mergeVercelOverride(base *VercelGatewayRouting, raw json.RawMessage) *VercelGatewayRouting {
	if rawNull(raw) {
		return base
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return base
	}
	if _, ok := fields["only"]; !ok {
		if _, ok := fields["order"]; !ok {
			return base
		}
	}
	out := cloneVercelRouting(base)
	if out == nil {
		out = &VercelGatewayRouting{}
	}
	if value, ok := fields["only"]; ok {
		out.Only = overrideStringList(out.Only, value)
	}
	if value, ok := fields["order"]; ok {
		out.Order = overrideStringList(out.Order, value)
	}
	return out
}

func overrideStringList(base []string, raw json.RawMessage) []string {
	if rawNull(raw) {
		return nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return base
	}
	return out
}

func shallowMergeAnyMap(base, extra map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(extra))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func rawNull(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || string(trimmed) == "null"
}
