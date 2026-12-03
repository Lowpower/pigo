package tools

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Unicode spaces pi v1.3.0 rewrites to a regular space before resolving.
func isToolUnicodeSpace(r rune) bool {
	switch r {
	case '\u00A0', '\u202F', '\u205F', '\u3000':
		return true
	default:
		return r >= '\u2000' && r <= '\u200A'
	}
}

func replaceUnicodeSpaces(p string) string {
	return strings.Map(func(r rune) rune {
		if isToolUnicodeSpace(r) {
			return ' '
		}
		return r
	}, p)
}

// expandToolHome expands a bare "~" or "~/" prefix. "~draft.md" stays literal.
// Windows also accepts "~\\". A home lookup failure leaves p unchanged.
func expandToolHome(p string) string {
	winSlash := runtime.GOOS == "windows" && strings.HasPrefix(p, `~\`)
	if p != "~" && !strings.HasPrefix(p, "~/") && !winSlash {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	return filepath.Join(home, p[2:])
}

func normalizeToolPath(p string) string {
	if p == "" {
		return ""
	}
	p = replaceUnicodeSpaces(p)
	p = strings.TrimPrefix(p, "@")
	return expandToolHome(p)
}

func resolvePath(cwd, p string) string {
	p = normalizeToolPath(p)
	if p == "" {
		if cwd != "" {
			return cwd
		}
		return "."
	}
	if filepath.IsAbs(p) || cwd == "" {
		return p
	}
	return filepath.Join(cwd, p)
}

var ampmPattern = regexp.MustCompile(`(?i) (AM|PM)\.`)

// resolveReadPath resolves p the same way as resolvePath. When that path is
// missing, it tries the macOS filename variants from pi v1.3.0, in order:
// narrow no-break space before AM/PM, NFD, a curly apostrophe, then both.
func resolveReadPath(cwd, p string, exists func(string) bool) string {
	resolved := resolvePath(cwd, p)
	if exists != nil && exists(resolved) {
		return resolved
	}
	for _, variant := range readPathVariants(resolved) {
		if variant != resolved && exists != nil && exists(variant) {
			return variant
		}
	}
	return resolved
}

func readPathVariants(resolved string) []string {
	nfd := norm.NFD.String(resolved)
	return []string{
		tryMacOSScreenshotPath(resolved),
		nfd,
		tryCurlyQuote(resolved),
		tryCurlyQuote(nfd),
	}
}

func tryMacOSScreenshotPath(filePath string) string {
	return ampmPattern.ReplaceAllStringFunc(filePath, func(match string) string {
		return "\u202F" + match[1:]
	})
}

func tryCurlyQuote(filePath string) string {
	return strings.ReplaceAll(filePath, "'", "\u2019")
}
