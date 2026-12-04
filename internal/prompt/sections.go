package prompt

import (
	"sort"
	"strings"
)

// Section names written into session system messages. Order is the render order.
const (
	SectionPreamble       = "preamble"
	SectionTools          = "tools"
	SectionRules          = "rules"
	SectionDocs           = "docs"
	SectionAddendum       = "addendum"
	SectionGuidelines     = "guidelines"
	SectionProjectContext = "project_context"
	SectionSkills         = "skills"
	SectionCwd            = "cwd"
	SectionMCPServers     = "mcp_servers"
)

// Legacy section names that older sessions wrote. Collect no longer emits
// them, but they stay known so old sessions replay in their original order
// and a resumed session removes them instead of carrying them forward.
const (
	SectionAppend = "append"
	SectionDate   = "date"
)

// SectionOrder is the stable order for known sections. Unknown names follow it.
var SectionOrder = []string{
	SectionPreamble,
	SectionAppend,
	SectionTools,
	SectionRules,
	SectionDocs,
	SectionAddendum,
	SectionGuidelines,
	SectionProjectContext,
	SectionSkills,
	SectionCwd,
	SectionMCPServers,
	SectionDate,
}

// IsKnownSection reports whether name is one of SectionOrder.
func IsKnownSection(name string) bool {
	for _, n := range SectionOrder {
		if n == name {
			return true
		}
	}
	return false
}

// SectionSet is the named pieces of a system prompt.
type SectionSet struct {
	text map[string]string
}

// Get returns the text of a section.
func (s SectionSet) Get(name string) string {
	return s.text[name]
}

// Set replaces one section. Blank text removes it.
func (s *SectionSet) Set(name, text string) {
	if strings.TrimSpace(text) == "" {
		delete(s.text, name)
		return
	}
	if s.text == nil {
		s.text = map[string]string{}
	}
	s.text[name] = text
}

// setTagged sets a section wrapped in a tag of the same name, so the model
// can match a later update to it. Blank text removes it.
func (s *SectionSet) setTagged(name, text string) {
	if strings.TrimSpace(text) == "" {
		s.Set(name, "")
		return
	}
	s.Set(name, "<"+name+">\n"+text+"\n</"+name+">")
}

// Map returns a copy of the section texts.
func (s SectionSet) Map() map[string]string {
	out := make(map[string]string, len(s.text))
	for k, v := range s.text {
		out[k] = v
	}
	return out
}

// Render joins content and sections. Known sections stay in SectionOrder.
// unknown lists extra names in first-seen order. Remaining names are sorted.
func Render(content string, sections map[string]string, unknown []string) string {
	var parts []string
	if strings.TrimSpace(content) != "" {
		parts = append(parts, content)
	}
	emitted := map[string]bool{}
	emit := func(name string) {
		if emitted[name] {
			return
		}
		emitted[name] = true
		text := sections[name]
		if strings.TrimSpace(text) == "" {
			return
		}
		parts = append(parts, text)
	}
	for _, name := range SectionOrder {
		emit(name)
	}
	for _, name := range unknown {
		emit(name)
	}
	var rest []string
	for name := range sections {
		if !emitted[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	for _, name := range rest {
		emit(name)
	}
	return strings.Join(parts, "\n\n")
}

// Render returns the prompt text for this set.
func (s SectionSet) Render() string {
	return Render("", s.text, nil)
}
