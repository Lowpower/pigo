package bugreport

import "strings"

// Args is the /bug description and the choices collected by the TUI.
// ParseArgs fills Hint only. Transcript and Summary come from the consent flow.
type Args struct {
	Hint       string
	Transcript bool
	Summary    bool
}

// ParseArgs reads the /bug description. The whole remainder is the hint.
func ParseArgs(rest string) (Args, error) {
	return Args{Hint: strings.TrimSpace(rest)}, nil
}
