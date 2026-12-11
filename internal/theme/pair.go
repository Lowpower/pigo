package theme

import (
	"os"
	"strings"
)

// ParseThemePair splits a "<light>/<dark>" theme setting.
// pair is true when both sides are non-empty and the value has one slash.
// invalid is true when a slash is present but the value is not a pair.
// A value with no slash is neither.
func ParseThemePair(setting string) (light, dark string, pair, invalid bool) {
	setting = strings.TrimSpace(setting)
	light, dark, found := strings.Cut(setting, "/")
	if !found {
		return "", "", false, false
	}
	light = strings.TrimSpace(light)
	dark = strings.TrimSpace(dark)
	if light == "" || dark == "" || strings.Contains(dark, "/") {
		return "", "", false, true
	}
	return light, dark, true, false
}

// TerminalAppearance reports whether the terminal is light or dark.
// A reported background and foreground win, then AppearanceHint, then the
// light/dark report, then COLORFGBG, then dark. This is the system theme's
// order, and theme pairs use it to pick a side.
func TerminalAppearance(in SystemInput) string {
	if in.Background != nil {
		return terminalAppearance(*in.Background, in.Foreground)
	}
	switch in.AppearanceHint {
	case "light", "dark":
		return in.AppearanceHint
	}
	switch in.ReportedAppearance {
	case "light", "dark":
		return in.ReportedAppearance
	}
	if appearance := ColorFgBgAppearance(os.Getenv("COLORFGBG")); appearance != "" {
		return appearance
	}
	return "dark"
}
