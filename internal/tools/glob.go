package tools

import (
	"strings"

	"github.com/gobwas/glob"
)

// globMatcher matches slash-separated paths against a fast-glob-style pattern,
// including `**` (globstar: matches zero or more path segments). gobwas/glob has
// no globstar, so segments are matched individually (a non-`**` segment matches a
// single path component; `*` within a segment does not cross `/`).
//
// Patterns are anchored to the full relative path: `*.go` matches only a
// top-level name. find and grep rewrite patterns in compileFindGlob and
// compileGrepGlob before calling compileGlob. Gitignore rules are rewritten
// in parseGitignore.
type globMatcher struct {
	segs []globSeg
}

type globSeg struct {
	doubleStar bool
	g          glob.Glob
}

// compileFindGlob matches fd --glob against a search-root-relative path.
// A pattern with no slash matches the basename at any depth. A pattern with a
// slash matches the relative path and gains a "**/" prefix unless it already
// starts with "/" or "**/". One leading "/" is stripped and the rest stays
// anchored at the search root.
func compileFindGlob(pattern string) (*globMatcher, error) {
	return compileGlob(rewriteToolGlob(pattern, true))
}

// compileGrepGlob matches ripgrep --glob (gitignore style) against a
// search-root-relative path. A pattern with no slash matches the basename at
// any depth. A pattern with a slash is anchored and is not given a "**/" prefix.
// One leading "/" is stripped.
func compileGrepGlob(pattern string) (*globMatcher, error) {
	return compileGlob(rewriteToolGlob(pattern, false))
}

func rewriteToolGlob(pattern string, find bool) string {
	if strings.HasPrefix(pattern, "/") {
		return strings.TrimPrefix(pattern, "/")
	}
	if !strings.Contains(pattern, "/") || (find && !strings.HasPrefix(pattern, "**/")) {
		return "**/" + pattern
	}
	return pattern
}

func compileGlob(pattern string) (*globMatcher, error) {
	m := &globMatcher{}
	for _, part := range strings.Split(pattern, "/") {
		if part == "**" {
			m.segs = append(m.segs, globSeg{doubleStar: true})
			continue
		}
		g, err := glob.Compile(part) // no separators: matches a single segment
		if err != nil {
			return nil, err
		}
		m.segs = append(m.segs, globSeg{g: g})
	}
	return m, nil
}

// Match reports whether the slash-separated path matches the pattern.
func (m *globMatcher) Match(path string) bool {
	return matchSegments(m.segs, strings.Split(path, "/"))
}

func matchSegments(segs []globSeg, parts []string) bool {
	if len(segs) == 0 {
		return len(parts) == 0
	}
	seg := segs[0]
	if seg.doubleStar {
		for i := 0; i <= len(parts); i++ {
			if matchSegments(segs[1:], parts[i:]) {
				return true
			}
		}
		return false
	}
	if len(parts) == 0 || !seg.g.Match(parts[0]) {
		return false
	}
	return matchSegments(segs[1:], parts[1:])
}
