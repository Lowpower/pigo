// Package trust stores project-trust decisions in agentDir/trust.json.
package trust

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Store is a thin project-trust map stored as agentDir/trust.json.
type Store struct {
	path string
}

// Open reads (or will create) trust.json under agentDir.
func Open(agentDir string) *Store {
	return &Store{path: filepath.Join(agentDir, "trust.json")}
}

// Get walks cwd and its parents for a saved true/false decision.
// ok is false when nothing is stored.
func (s *Store) Get(cwd string) (trusted bool, ok bool) {
	trusted, _, ok = s.Lookup(cwd)
	return trusted, ok
}

// Lookup walks cwd and its parents. path is the directory that stored the decision.
func (s *Store) Lookup(cwd string) (trusted bool, path string, ok bool) {
	data := s.read()
	cur := absPath(cwd)
	for {
		if v, exists := data[cur]; exists {
			return v, cur, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false, "", false
		}
		cur = parent
	}
}

// Set records a decision for cwd.
func (s *Store) Set(cwd string, trusted bool) error {
	cur := absPath(cwd)
	return s.mutate(func(data map[string]bool) {
		data[cur] = trusted
	})
}

// Delete removes the decision stored for cwd itself. Parent decisions stay.
func (s *Store) Delete(cwd string) error {
	cur := absPath(cwd)
	return s.mutate(func(data map[string]bool) {
		delete(data, cur)
	})
}

// TrustParent writes true for cwd's parent and removes the decision stored for cwd.
// Other descendant decisions stay. A filesystem root has no parent.
func (s *Store) TrustParent(cwd string) error {
	cur := absPath(cwd)
	parent := filepath.Dir(cur)
	if parent == cur {
		return fmt.Errorf("trust: %s has no parent", cur)
	}
	return s.mutate(func(data map[string]bool) {
		delete(data, cur)
		data[parent] = true
	})
}

func absPath(cwd string) string {
	cur, err := filepath.Abs(cwd)
	if err != nil {
		return cwd
	}
	return cur
}

func (s *Store) read() map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(s.path)
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	if err := lockExclusive(f); err != nil {
		return out
	}
	defer func() { _ = unlockFile(f) }()
	b, err := io.ReadAll(f)
	if err != nil || len(bytes.TrimSpace(b)) == 0 {
		return out
	}
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]bool{}
	}
	return out
}

// mutate reads trust.json, applies fn, and writes it back under an exclusive lock.
func (s *Store) mutate(fn func(map[string]bool)) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(s.path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := lockExclusive(f); err != nil {
		return err
	}
	defer func() { _ = unlockFile(f) }()
	b, err := io.ReadAll(f)
	if err != nil {
		return err
	}
	data := map[string]bool{}
	if len(bytes.TrimSpace(b)) > 0 {
		if err := json.Unmarshal(b, &data); err != nil {
			return err
		}
	}
	if data == nil {
		data = map[string]bool{}
	}
	fn(data)
	out, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err = f.Write(out)
	return err
}

var trustRequiring = []string{
	"settings.json", "mcp.json", "extensions", "skills", "prompts", "themes",
	"SYSTEM.md", "APPEND_SYSTEM.md", "npm", "git", "sandbox.json",
}

// HasProjectResources reports whether cwd has project-local resources that
// require a trust decision: entries under cwd/.pigo, or .agents/skills in cwd
// or an ancestor (never ~/.agents/skills).
func HasProjectResources(cwd string) bool {
	root := filepath.Join(cwd, ".pigo")
	for _, n := range trustRequiring {
		if _, err := os.Stat(filepath.Join(root, n)); err == nil {
			return true
		}
	}
	home, _ := os.UserHomeDir()
	userAgents := filepath.Join(home, ".agents", "skills")
	cur, err := filepath.Abs(cwd)
	if err != nil {
		cur = cwd
	}
	for {
		agents := filepath.Join(cur, ".agents", "skills")
		if agents != userAgents {
			if _, err := os.Stat(agents); err == nil {
				return true
			}
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return false
		}
		cur = parent
	}
}

// Options controls Decide besides the saved store and CLI override.
type Options struct {
	Override *bool
	Default  string // ask (default), always, never
}

// Resolve combines an optional CLI override with the saved store.
func Resolve(store *Store, cwd string, override *bool) bool {
	return Decide(store, cwd, Options{Override: override})
}

// Decide is the project-trust resolution order:
// override → no project resources → saved store → defaultProjectTrust (ask/always/never).
// "ask" without a saved decision is untrusted (print/json/rpc, or TUI until /trust).
func Decide(store *Store, cwd string, opts Options) bool {
	if opts.Override != nil {
		return *opts.Override
	}
	if !HasProjectResources(cwd) {
		return true
	}
	if store != nil {
		if v, ok := store.Get(cwd); ok {
			return v
		}
	}
	switch opts.Default {
	case "always":
		return true
	case "never":
		return false
	default:
		return false
	}
}

// UntrustedHint is shown in the TUI when project resources exist but are gated.
const UntrustedHint = "project is not trusted"
