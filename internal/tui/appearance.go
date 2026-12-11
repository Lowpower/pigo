package tui

import (
	"os"
	"regexp"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/theme"
)

const (
	terminalColorSchemeEnable = "\x1b[?2031h"
	terminalFgBgQuery         = "\x1b]10;?\x07\x1b]11;?\x07"
)

// appearanceTimeoutMsg fires when a follow-up color query does not answer.
type appearanceTimeoutMsg struct {
	gen int
}

func themeSettingPair(setting string) bool {
	_, _, ok, _ := theme.ParseThemePair(setting)
	return ok
}

// syncSchemeNotify enables mode 2031 while the setting is a theme pair and
// disables it otherwise. Enabling also asks for the current foreground and
// background. The returned command writes that sequence once.
func (m *Model) syncSchemeNotify(next string) tea.Cmd {
	seq, tick := m.prepareScheme(next, true)
	if seq == "" && tick == nil {
		return nil
	}
	return tea.Batch(writeTermSeq(seq), tick)
}

func (m *Model) prepareScheme(next string, query bool) (string, tea.Cmd) {
	m.termOSC = ""
	if themeSettingPair(next) {
		if m.schemeNotify {
			return "", nil
		}
		m.schemeNotify = true
		seq := terminalColorSchemeEnable
		var tick tea.Cmd
		if query {
			seq += terminalFgBgQuery
			tick = m.armAppearanceWait("")
		}
		m.termOSC = seq
		return seq, tick
	}
	if !m.schemeNotify {
		return "", nil
	}
	m.schemeNotify = false
	m.appearanceWait = 0
	m.termOSC = terminalColorSchemeDisable
	return m.termOSC, nil
}

func (m *Model) armAppearanceWait(reported string) tea.Cmd {
	m.appearanceWait++
	m.appearanceReported = reported
	gen := m.appearanceWait
	return tea.Tick(terminalColorQueryTimeout, func(time.Time) tea.Msg {
		return appearanceTimeoutMsg{gen: gen}
	})
}

func writeTermSeq(seq string) tea.Cmd {
	if seq == "" {
		return nil
	}
	return func() tea.Msg {
		_, _ = os.Stdout.Write([]byte(seq))
		return nil
	}
}

func (m *Model) handleTerminalReport(msg tea.KeyMsg) (bool, tea.Cmd) {
	if msg.Paste || len(msg.Runes) == 0 {
		return false, nil
	}
	s := string(msg.Runes)
	if reported, ok := schemeReportIn(s); ok {
		var cmd tea.Cmd
		if themeSettingPair(m.cfg.Theme) {
			m.termOSC = terminalFgBgQuery
			cmd = tea.Batch(writeTermSeq(m.termOSC), m.armAppearanceWait(reported))
			fg, bg := oscColorsIn(s)
			if fg != nil || bg != nil {
				m.absorbColorReply(fg, bg)
			}
		}
		return true, cmd
	}
	if m.appearanceWait == 0 {
		return false, nil
	}
	fg, bg := oscColorsIn(s)
	if fg == nil && bg == nil {
		return false, nil
	}
	m.absorbColorReply(fg, bg)
	return true, nil
}

func (m *Model) absorbColorReply(fg, bg *theme.RGB) {
	if m.appearanceWait == 0 {
		return
	}
	if fg != nil {
		m.termColors.Foreground = fg
	}
	if bg == nil {
		return
	}
	m.termColors.Background = bg
	m.termColors.AppearanceHint = ""
	m.termColors.ReportedAppearance = ""
	m.termColors = finishSystemInput(m.termColors)
	m.termColorsOK = true
	m.appearanceWait = 0
	if themeSettingPair(m.cfg.Theme) {
		m.loadTheme(m.cfg.Theme)
	}
}

func (m *Model) expireAppearanceQuery(msg appearanceTimeoutMsg) {
	if msg.gen == 0 || msg.gen != m.appearanceWait {
		return
	}
	reported := m.appearanceReported
	m.appearanceWait = 0
	if reported != "light" && reported != "dark" {
		return
	}
	if !themeSettingPair(m.cfg.Theme) {
		return
	}
	m.termColors = finishSystemInput(theme.SystemInput{ReportedAppearance: reported})
	m.termColorsOK = true
	m.loadTheme(m.cfg.Theme)
}

var (
	schemeReportRE = regexp.MustCompile(`(?:\x1b)?\[\?997;([12])n`)
	oscFieldRE     = regexp.MustCompile(`\](10|11);([^\x1b\\\x07]*)`)
)

func schemeReportIn(s string) (string, bool) {
	match := schemeReportRE.FindStringSubmatch(s)
	if match == nil {
		return "", false
	}
	if match[1] == "2" {
		return "light", true
	}
	return "dark", true
}

func oscColorsIn(s string) (fg, bg *theme.RGB) {
	for _, match := range oscFieldRE.FindAllStringSubmatch(s, -1) {
		rgb, ok := parseOscColorValue(match[2])
		if !ok {
			continue
		}
		color := rgb
		if match[1] == "10" {
			fg = &color
		} else {
			bg = &color
		}
	}
	return fg, bg
}
