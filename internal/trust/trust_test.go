package trust

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	cwd := t.TempDir()
	s := Open(dir)
	if _, ok := s.Get(cwd); ok {
		t.Fatal("expected no decision")
	}
	if err := s.Set(cwd, true); err != nil {
		t.Fatal(err)
	}
	v, ok := s.Get(cwd)
	if !ok || !v {
		t.Fatalf("got trusted=%v ok=%v", v, ok)
	}
	child := filepath.Join(cwd, "sub")
	if err := os.MkdirAll(child, 0o755); err != nil {
		t.Fatal(err)
	}
	v, ok = s.Get(child)
	if !ok || !v {
		t.Fatalf("child should inherit parent trust, got %v %v", v, ok)
	}
}

func TestHasProjectResourcesSandboxJSON(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "sandbox.json"), []byte(`{"enabled":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasProjectResources(cwd) {
		t.Fatal("expected .pigo/sandbox.json to require trust")
	}
}

func TestHasProjectResourcesMCPJSON(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "mcp.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if !HasProjectResources(cwd) {
		t.Fatal("expected .pigo/mcp.json to require trust")
	}
	if Decide(nil, cwd, Options{Default: "ask"}) {
		t.Fatal("ask with only .pigo/mcp.json and no saved decision should be untrusted")
	}
}

func TestHasProjectResources(t *testing.T) {
	cwd := t.TempDir()
	if HasProjectResources(cwd) {
		t.Fatal("empty cwd")
	}
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo", "extensions"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !HasProjectResources(cwd) {
		t.Fatal("expected .pigo/extensions to require trust")
	}
}

func TestHasProjectResourcesAgentsSkills(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, "sub", ".agents", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !HasProjectResources(filepath.Join(cwd, "sub")) {
		t.Fatal("expected ancestor .agents/skills to require trust")
	}
}

func TestResolveOverride(t *testing.T) {
	yes, no := true, false
	if !Resolve(nil, t.TempDir(), &yes) {
		t.Fatal("approve")
	}
	if Resolve(nil, t.TempDir(), &no) {
		t.Fatal("no-approve")
	}
}

func TestDecideNoResourcesIsTrusted(t *testing.T) {
	if !Decide(nil, t.TempDir(), Options{}) {
		t.Fatal("no project resources should be trusted")
	}
}

func TestDecideAskWithoutStoreIsUntrusted(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if Decide(nil, cwd, Options{Default: "ask"}) {
		t.Fatal("ask with no saved decision should be untrusted")
	}
	if Decide(nil, cwd, Options{Default: "never"}) {
		t.Fatal("never")
	}
	if !Decide(nil, cwd, Options{Default: "always"}) {
		t.Fatal("always")
	}
}

func TestLookupReportsMatchedPath(t *testing.T) {
	agent := t.TempDir()
	parent := t.TempDir()
	cwd := filepath.Join(parent, "child")
	if err := os.MkdirAll(cwd, 0o755); err != nil {
		t.Fatal(err)
	}
	s := Open(agent)
	if _, path, ok := s.Lookup(cwd); ok || path != "" {
		t.Fatalf("missing decision path=%q ok=%v", path, ok)
	}
	if err := s.Set(parent, true); err != nil {
		t.Fatal(err)
	}
	trusted, path, ok := s.Lookup(cwd)
	if !ok || !trusted || path != parent {
		t.Fatalf("inherited trusted=%v path=%q ok=%v", trusted, path, ok)
	}
}

func TestTrustParentClearsOnlyCwd(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	nested := filepath.Join(cwd, "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	s := Open(agent)
	if err := s.Set(cwd, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(nested, false); err != nil {
		t.Fatal(err)
	}
	if err := s.TrustParent(cwd); err != nil {
		t.Fatal(err)
	}
	parent := filepath.Dir(cwd)
	trusted, path, ok := s.Lookup(cwd)
	if !ok || !trusted || path != parent {
		t.Fatalf("cwd inherited trusted=%v path=%q ok=%v", trusted, path, ok)
	}
	trusted, path, ok = s.Lookup(nested)
	if !ok || trusted || path != nested {
		t.Fatalf("nested decision trusted=%v path=%q ok=%v", trusted, path, ok)
	}
}

func TestDeleteRemovesDecision(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	s := Open(agent)
	if err := s.Set(cwd, true); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(cwd); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get(cwd); ok {
		t.Fatal("deleted decision still present")
	}
}

func TestStoreSetKeepsConcurrentKeys(t *testing.T) {
	s := Open(t.TempDir())
	a := t.TempDir()
	b := t.TempDir()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := s.Set(a, true); err != nil {
			t.Error(err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := s.Set(b, false); err != nil {
			t.Error(err)
		}
	}()
	wg.Wait()
	if v, ok := s.Get(a); !ok || !v {
		t.Fatalf("a = %v %v", v, ok)
	}
	if v, ok := s.Get(b); !ok || v {
		t.Fatalf("b = %v %v", v, ok)
	}
}

func TestDecideUsesStore(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := Open(agent)
	if err := s.Set(cwd, true); err != nil {
		t.Fatal(err)
	}
	if !Decide(s, cwd, Options{Default: "ask"}) {
		t.Fatal("stored true")
	}
}
