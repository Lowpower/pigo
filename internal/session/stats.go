package session

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/compaction"
)

// Stats is the RPC get_session_stats payload.
type Stats struct {
	SessionFile       string          `json:"sessionFile,omitempty"`
	SessionID         string          `json:"sessionId"`
	UserMessages      int             `json:"userMessages"`
	AssistantMessages int             `json:"assistantMessages"`
	ToolCalls         int             `json:"toolCalls"`
	ToolResults       int             `json:"toolResults"`
	TotalMessages     int             `json:"totalMessages"`
	Tokens            TokenTotals     `json:"tokens"`
	Cost              float64         `json:"cost"`
	CostBreakdown     []CostBreakdown `json:"costBreakdown,omitempty"`
	CacheWaste        *CacheWaste     `json:"cacheWaste,omitempty"`
	ContextUsage      *ContextUsage   `json:"contextUsage,omitempty"`
	CacheWarming      string          `json:"cacheWarming,omitempty"`
}

// CostBreakdown is one provider/model (or Tools/summaries) bucket.
type CostBreakdown struct {
	Key    string  `json:"key"`
	Cost   float64 `json:"cost"`
	Tokens int     `json:"tokens"`
}

// CacheWaste is prompt tokens re-billed instead of served from cache.
type CacheWaste struct {
	MissedTokens int     `json:"missedTokens"`
	MissedCost   float64 `json:"missedCost"`
	MissCount    int     `json:"missCount"`
}

// TokenTotals aggregates billed token counts across the session.
type TokenTotals struct {
	Input        int `json:"input"`
	Output       int `json:"output"`
	CacheRead    int `json:"cacheRead"`
	CacheWrite   int `json:"cacheWrite"`
	CacheWrite1h int `json:"cacheWrite1h,omitempty"`
	Total        int `json:"total"`
}

// ContextUsage is current-window token usage.
type ContextUsage struct {
	Tokens        *int     `json:"tokens"`
	ContextWindow int      `json:"contextWindow"`
	Percent       *float64 `json:"percent"`
}

// CollectStats walks session entries. contextMsgs is the live branch used for
// contextUsage (typically the model-facing transcript). contextWindow 0 omits
// contextUsage. system and tools are counted when the transcript has no valid
// assistant usage, and when that usage is older than the latest context_edit
// or compaction on the session. Pass them from the engine. Callers without a
// prompt pass "" and nil.
func CollectStats(m *Manager, contextMsgs []ai.Message, contextWindow int, system string, tools []ai.Tool) Stats {
	s := Stats{}
	if m != nil {
		s.SessionFile = m.File()
		s.SessionID = m.ID()
		for _, e := range m.Entries() {
			if e.Type == "compaction" || e.Type == "branch_summary" || e.Type == "usage" {
				if e.Usage != nil {
					addUsage(&s, *e.Usage)
				}
				continue
			}
			if e.Type != "message" && e.Type != "" {
				continue
			}
			s.TotalMessages++
			var payload map[string]any
			if err := json.Unmarshal(e.Message, &payload); err != nil {
				continue
			}
			role, _ := payload["role"].(string)
			switch role {
			case "user":
				s.UserMessages++
			case "toolResult", "tool":
				s.ToolResults++
				var tr struct {
					Usage *ai.Usage `json:"usage"`
				}
				if json.Unmarshal(e.Message, &tr) == nil && tr.Usage != nil {
					addUsage(&s, *tr.Usage)
				}
			case "assistant":
				s.AssistantMessages++
				var am ai.AssistantMessage
				if err := json.Unmarshal(e.Message, &am); err == nil {
					for _, c := range am.Content {
						if c != nil && c.Type == ai.KindToolCall {
							s.ToolCalls++
						}
					}
					addUsage(&s, am.Usage)
				}
			}
		}
	}
	s.Tokens.Total = s.Tokens.Input + s.Tokens.Output + s.Tokens.CacheRead + s.Tokens.CacheWrite
	if m != nil {
		s.CostBreakdown = usageCostBreakdown(m.Entries())
		if w := computeCacheWaste(m.Entries()); w.MissCount > 0 || w.MissedTokens > 0 {
			s.CacheWaste = &w
		}
	}
	if contextWindow > 0 {
		var tok int
		if m != nil {
			tok = ContextOccupancy(m.GetBranch(""), contextMsgs, system, tools)
		} else {
			tok = compaction.ContextTokens(contextMsgs, system, tools)
		}
		pct := 0.0
		if contextWindow > 0 {
			pct = float64(tok) / float64(contextWindow) * 100
		}
		s.ContextUsage = &ContextUsage{Tokens: &tok, ContextWindow: contextWindow, Percent: &pct}
	}
	return s
}

// FormatInfo is the /session command text.
func FormatInfo(s Stats, name string) string {
	var b strings.Builder
	b.WriteString("Session Info\n\n")
	if strings.TrimSpace(name) != "" {
		b.WriteString("Name: " + name + "\n")
	}
	file := s.SessionFile
	if file == "" {
		file = "In-memory"
	}
	b.WriteString("File: " + file + "\n")
	b.WriteString("ID: " + s.SessionID + "\n\n")
	b.WriteString("Messages\n")
	fmt.Fprintf(&b, "Total: %d\n", s.TotalMessages)
	fmt.Fprintf(&b, "User: %d\n", s.UserMessages)
	fmt.Fprintf(&b, "Assistant: %d\n", s.AssistantMessages)
	fmt.Fprintf(&b, "Tools: %d calls, %d results\n\n", s.ToolCalls, s.ToolResults)
	b.WriteString("Tokens\n")
	promptTokens := s.Tokens.Input + s.Tokens.CacheRead + s.Tokens.CacheWrite
	fmt.Fprintf(&b, "Input: %d\n", promptTokens)
	if promptTokens > 0 && (s.Tokens.CacheRead > 0 || s.Tokens.CacheWrite > 0) {
		hit := float64(s.Tokens.CacheRead) / float64(promptTokens) * 100
		fmt.Fprintf(&b, "  Cached: %d (%.1f%%)\n", s.Tokens.CacheRead, hit)
		uncached := s.Tokens.Input + s.Tokens.CacheWrite
		fmt.Fprintf(&b, "  Uncached: %d", uncached)
		if s.Tokens.CacheWrite > 0 {
			fmt.Fprintf(&b, " (%d written to cache)", s.Tokens.CacheWrite)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "Output: %d\n", s.Tokens.Output)
	fmt.Fprintf(&b, "Total: %d\n", s.Tokens.Total)
	waste := CacheWaste{}
	if s.CacheWaste != nil {
		waste = *s.CacheWaste
	}
	if s.Cost > 0 || waste.MissedTokens > 0 {
		fmt.Fprintf(&b, "\nCost\nTotal: $%.3f\n", s.Cost)
		if len(s.CostBreakdown) > 1 {
			for _, row := range s.CostBreakdown {
				fmt.Fprintf(&b, "  %s: $%.3f (%d tokens)\n", row.Key, row.Cost, row.Tokens)
			}
		}
		if waste.MissedTokens > 0 {
			missLabel := "1 miss"
			if waste.MissCount != 1 {
				missLabel = fmt.Sprintf("%d misses", waste.MissCount)
			}
			detail := fmt.Sprintf("%d tokens, %s", waste.MissedTokens, missLabel)
			if waste.MissedCost >= 0.0001 {
				fmt.Fprintf(&b, "Cache Re-billed: $%.3f (%s)\n", waste.MissedCost, detail)
			} else {
				fmt.Fprintf(&b, "Cache Re-billed: %s\n", detail)
			}
		}
	}
	if s.ContextUsage != nil {
		tok := 0
		if s.ContextUsage.Tokens != nil {
			tok = *s.ContextUsage.Tokens
		}
		pct := 0.0
		if s.ContextUsage.Percent != nil {
			pct = *s.ContextUsage.Percent
		}
		fmt.Fprintf(&b, "\nContext\nTokens: %d / %d (%.1f%%)\n", tok, s.ContextUsage.ContextWindow, pct)
	}
	if s.CacheWarming != "" {
		fmt.Fprintf(&b, "\nCache warming\n%s\n", s.CacheWarming)
	}
	return b.String()
}

func addUsage(s *Stats, u ai.Usage) {
	s.Tokens.Input += u.Input
	s.Tokens.Output += u.Output
	s.Tokens.CacheRead += u.CacheRead
	s.Tokens.CacheWrite += u.CacheWrite
	s.Tokens.CacheWrite1h += u.CacheWrite1h
	s.Cost += u.Cost.Total
}
