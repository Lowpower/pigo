package session

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolveKind is how a --session or --fork argument was matched.
type ResolveKind string

const (
	// ResolvePath is a filesystem path (separator or .jsonl suffix).
	ResolvePath ResolveKind = "path"
	// ResolveLocal is an id or prefix in the current project.
	ResolveLocal ResolveKind = "local"
	// ResolveGlobal is an id or prefix in some other project.
	ResolveGlobal ResolveKind = "global"
	// ResolveMissing means no session matched the argument.
	ResolveMissing ResolveKind = "missing"
)

// Resolved is one session argument lookup.
type Resolved struct {
	Kind ResolveKind
	Path string
	Cwd  string // header cwd when Kind is ResolveGlobal
	Arg  string // original argument when Kind is ResolveMissing
}

// ResolveArg matches arg the way pi v1.3.0 resolveSessionPath does.
// A value with a path separator or a .jsonl suffix is a file path.
// Otherwise the current project is searched by exact id, then by prefix.
// A miss searches every project the same way. Filename stems are not ids.
func ResolveArg(cwd, agentDir, arg, sessionDir string) (Resolved, error) {
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return Resolved{Kind: ResolveMissing, Arg: arg}, nil
	}
	if looksLikeSessionPath(arg) {
		return Resolved{Kind: ResolvePath, Path: resolveSessionFile(cwd, arg)}, nil
	}
	local, err := listSessionFilesAt(cwd, agentDir, sessionDir)
	if err != nil {
		return Resolved{}, err
	}
	if hit, ok := matchSessionID(local, arg, true); ok {
		return Resolved{Kind: ResolveLocal, Path: hit}, nil
	}
	if hit, ok := matchSessionID(local, arg, false); ok {
		return Resolved{Kind: ResolveLocal, Path: hit}, nil
	}
	all, err := listGlobalFiles(agentDir, sessionDir)
	if err != nil {
		return Resolved{}, err
	}
	if hit, ok := matchSessionID(all, arg, true); ok {
		h, err := readHeader(hit)
		if err != nil {
			return Resolved{}, err
		}
		return Resolved{Kind: ResolveGlobal, Path: hit, Cwd: h.Cwd}, nil
	}
	if hit, ok := matchSessionID(all, arg, false); ok {
		h, err := readHeader(hit)
		if err != nil {
			return Resolved{}, err
		}
		return Resolved{Kind: ResolveGlobal, Path: hit, Cwd: h.Cwd}, nil
	}
	return Resolved{Kind: ResolveMissing, Arg: arg}, nil
}

func looksLikeSessionPath(arg string) bool {
	return strings.Contains(arg, "/") || strings.Contains(arg, `\`) || strings.HasSuffix(arg, ".jsonl")
}

func resolveSessionFile(cwd, arg string) string {
	if filepath.IsAbs(arg) {
		return arg
	}
	if cwd == "" {
		return arg
	}
	return filepath.Join(cwd, arg)
}

// matchSessionID returns the first path whose header id equals id, or, when
// exact is false, the first whose id has id as a prefix. paths is newest first.
func matchSessionID(paths []string, id string, exact bool) (string, bool) {
	if id == "" {
		return "", false
	}
	for _, pth := range paths {
		h, err := readHeader(pth)
		if err != nil || h.ID == "" {
			continue
		}
		if exact {
			if h.ID == id {
				return pth, true
			}
			continue
		}
		if strings.HasPrefix(h.ID, id) {
			return pth, true
		}
	}
	return "", false
}

func listGlobalFiles(agentDir, sessionDir string) ([]string, error) {
	if strings.TrimSpace(sessionDir) != "" {
		dir := sessionDir
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		return listDirJSONL(dir)
	}
	return ListAll(agentDir)
}

// CwdIssue is a session whose stored working directory is gone.
type CwdIssue struct {
	SessionFile string
	SessionCwd  string
	FallbackCwd string
}

// Error is the non-interactive failure text.
func (c CwdIssue) Error() string {
	msg := "Stored session working directory does not exist: " + c.SessionCwd
	if c.SessionFile != "" {
		msg += "\nSession file: " + c.SessionFile
	}
	return msg + "\nCurrent working directory: " + c.FallbackCwd
}

// FormatMissingCwdPrompt is the interactive explanation.
func FormatMissingCwdPrompt(c CwdIssue) string {
	return "cwd from session file does not exist\n" + c.SessionCwd + "\n\ncontinue in current cwd\n" + c.FallbackCwd
}

// MissingCwd reports a persisted session whose cwd path is non-empty and absent.
// An empty stored cwd is left alone.
func MissingCwd(sessionCwd, sessionFile, fallback string) (CwdIssue, bool) {
	if sessionFile == "" || sessionCwd == "" || pathExists(sessionCwd) {
		return CwdIssue{}, false
	}
	return CwdIssue{SessionFile: sessionFile, SessionCwd: sessionCwd, FallbackCwd: fallback}, true
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// SetRuntimeCwd changes the cwd used for this process. The jsonl header stays.
func (m *Manager) SetRuntimeCwd(cwd string) {
	if m == nil || strings.TrimSpace(cwd) == "" {
		return
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	m.cwd = cwd
}

// RuntimeCwd is the cwd for this process. It may differ from Header().Cwd.
func (m *Manager) RuntimeCwd() string {
	if m == nil {
		return ""
	}
	return m.cwd
}

func (m *Manager) forkStorageDir(agentDir string) string {
	if m == nil {
		return ""
	}
	if dirsEqual(m.dir, sessionDir(agentDir, m.header.Cwd)) {
		return ""
	}
	if abs, err := filepath.Abs(m.header.Cwd); err == nil && dirsEqual(m.dir, sessionDir(agentDir, abs)) {
		return ""
	}
	return m.dir
}

func dirsEqual(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, ea := filepath.Abs(a)
	bb, eb := filepath.Abs(b)
	if ea == nil {
		a = aa
	}
	if eb == nil {
		b = bb
	}
	return filepath.Clean(a) == filepath.Clean(b)
}
