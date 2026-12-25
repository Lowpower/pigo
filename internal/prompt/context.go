// Package prompt builds the system prompt and discovers project context files.
package prompt

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

var contextFileNames = []string{
	"AGENTS.override.md",
	"AGENTS.md",
	"AGENTS.MD",
	"CLAUDE.md",
	"CLAUDE.MD",
}

func contextFileInDir(dir string) string {
	for _, name := range contextFileNames {
		p := filepath.Join(dir, name)
		if fileExists(p) {
			return p
		}
	}
	return ""
}

// shadowedContextFile is the main-repo context file hidden by a linked
// worktree nested inside that repo. pi v1.3.0 skips it so the same
// instructions are not applied twice. Other layouts return "".
func shadowedContextFile(cwd string) string {
	git, ok := findGitPaths(cwd)
	if !ok {
		return ""
	}
	common := canonicalize(git.commonGitDir)
	worktreeRoot := canonicalize(git.repoDir)
	mainRepoRoot := filepath.Dir(common)
	if !strings.HasPrefix(worktreeRoot, mainRepoRoot+string(filepath.Separator)) {
		return ""
	}
	if canonicalize(filepath.Join(mainRepoRoot, ".git")) != common {
		return ""
	}
	wt := contextFileInDir(worktreeRoot)
	if wt == "" {
		return ""
	}
	return filepath.Join(mainRepoRoot, filepath.Base(wt))
}

func contextFileShadowed(dir, file, shadowed string) bool {
	if shadowed == "" || file == "" {
		return false
	}
	return filepath.Join(canonicalize(dir), filepath.Base(file)) == shadowed
}

type gitPaths struct {
	repoDir      string
	commonGitDir string
}

// findGitPaths walks up from cwd. A .git file is a linked worktree; a .git
// directory is an ordinary checkout. Missing HEAD means this is not a repo.
func findGitPaths(start string) (gitPaths, bool) {
	dir := start
	for {
		gitPath := filepath.Join(dir, ".git")
		st, err := os.Stat(gitPath)
		if err == nil {
			if st.Mode().IsRegular() {
				b, readErr := os.ReadFile(gitPath)
				if readErr != nil {
					return gitPaths{}, false
				}
				content := strings.TrimSpace(string(b))
				const prefix = "gitdir: "
				if strings.HasPrefix(content, prefix) {
					gitDir := resolveFrom(dir, strings.TrimSpace(content[len(prefix):]))
					if _, statErr := os.Stat(filepath.Join(gitDir, "HEAD")); statErr != nil {
						return gitPaths{}, false
					}
					common := gitDir
					commonFile := filepath.Join(gitDir, "commondir")
					if b, readErr := os.ReadFile(commonFile); readErr == nil {
						common = resolveFrom(gitDir, strings.TrimSpace(string(b)))
					} else if !os.IsNotExist(readErr) {
						return gitPaths{}, false
					}
					return gitPaths{repoDir: dir, commonGitDir: common}, true
				}
			} else if st.IsDir() {
				if _, statErr := os.Stat(filepath.Join(gitPath, "HEAD")); statErr != nil {
					return gitPaths{}, false
				}
				return gitPaths{repoDir: dir, commonGitDir: gitPath}, true
			}
		} else if !os.IsNotExist(err) {
			return gitPaths{}, false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return gitPaths{}, false
		}
		dir = parent
	}
}

func resolveFrom(base, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Clean(filepath.Join(base, p))
}

func canonicalize(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}

// contextPathKey identifies a context file for dedupe: real path, then
// Windows case folding. Display and reads still use the discovered path.
func contextPathKey(path string) string {
	return pathComparisonKey(canonicalize(path), runtime.GOOS == "windows")
}

func pathComparisonKey(path string, foldCase bool) string {
	if foldCase {
		return strings.ToLower(path)
	}
	return path
}
