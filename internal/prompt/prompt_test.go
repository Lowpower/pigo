package prompt

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/skills"
)

func TestOverridePreferredOverAgentsAndClaude(t *testing.T) {
	root := t.TempDir()
	nested := filepath.Join(root, "svc")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("root-agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "AGENTS.md"), []byte("nested-agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "CLAUDE.md"), []byte("nested-claude"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "AGENTS.override.md"), []byte("nested-override"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: nested})
	if !strings.Contains(got, "nested-override") {
		t.Fatalf("missing override:\n%s", got)
	}
	if strings.Contains(got, "nested-agents") || strings.Contains(got, "nested-claude") {
		t.Fatalf("override should replace AGENTS.md/CLAUDE.md in the same dir:\n%s", got)
	}
	if !strings.Contains(got, "root-agents") {
		t.Fatalf("ancestor AGENTS.md should still layer:\n%s", got)
	}
}

func TestGlobalAgentDirAndCaseVariants(t *testing.T) {
	cwd := t.TempDir()
	agent := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "AGENTS.md"), []byte("global-agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.MD"), []byte("cwd-caps"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: cwd, AgentDir: agent})
	if !strings.Contains(got, "global-agents") {
		t.Fatalf("missing global:\n%s", got)
	}
	if !strings.Contains(got, "cwd-caps") {
		t.Fatalf("missing AGENTS.MD:\n%s", got)
	}
}

func TestProjectDotPigoAgentsIsNotContext(t *testing.T) {
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "AGENTS.md"), []byte("root-agents"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "AGENTS.md"), []byte("project-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, trusted := range []bool{false, true} {
		got := Build(Options{Cwd: cwd, ProjectTrusted: trusted})
		if !strings.Contains(got, "root-agents") {
			t.Fatalf("trusted=%v missing root AGENTS.md:\n%s", trusted, got)
		}
		if strings.Contains(got, "project-secret") {
			t.Fatalf("trusted=%v loaded .pigo/AGENTS.md:\n%s", trusted, got)
		}
	}
}

func TestContextFilePathsMatchesLoadedFiles(t *testing.T) {
	cwd := t.TempDir()
	agent := t.TempDir()
	nested := filepath.Join(cwd, "svc")
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(agent, "AGENTS.md")
	root := filepath.Join(cwd, "AGENTS.md")
	override := filepath.Join(nested, "AGENTS.override.md")
	project := filepath.Join(cwd, ".pigo", "AGENTS.md")
	for _, item := range []struct {
		path, body string
	}{
		{global, "global-agents"},
		{root, "root-agents"},
		{override, "nested-override"},
		{project, "project-secret"},
	} {
		if err := os.WriteFile(item.path, []byte(item.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := filterUnder(ContextFilePaths(nested, agent), cwd, agent)
	want := []string{global, root, override}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestOneContextFilePerDirectory(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte("agents-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("claude-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: dir})
	if !strings.Contains(got, "agents-body") || strings.Contains(got, "claude-body") {
		t.Fatalf("want only AGENTS.md:\n%s", got)
	}
}

func TestAgentsMDPreferredOverClaude(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.MD"), []byte("caps-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("claude-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: dir})
	if !strings.Contains(got, "caps-body") || strings.Contains(got, "claude-body") {
		t.Fatalf("want AGENTS.MD:\n%s", got)
	}
}

func TestDirectoryCandidateFallsThrough(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "AGENTS.md"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("claude-body"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: dir})
	if !strings.Contains(got, "claude-body") {
		t.Fatalf("directory AGENTS.md should fall through:\n%s", got)
	}
}

func TestContextFilesWalkAboveGitInRootOrder(t *testing.T) {
	base := t.TempDir()
	agent := t.TempDir()
	repo := filepath.Join(base, "repo")
	nested := filepath.Join(repo, "svc")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	above := filepath.Join(base, "AGENTS.md")
	repoFile := filepath.Join(repo, "AGENTS.md")
	nestedFile := filepath.Join(nested, "CLAUDE.md")
	global := filepath.Join(agent, "AGENTS.md")
	for _, item := range []struct{ path, body string }{
		{above, "above"},
		{repoFile, "repo"},
		{nestedFile, "nested"},
		{global, "global"},
	} {
		if err := os.WriteFile(item.path, []byte(item.body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := filterUnder(ContextFilePaths(nested, agent), base, agent)
	want := []string{global, above, repoFile, nestedFile}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestContextFilesBeyondTwelveAncestors(t *testing.T) {
	root := t.TempDir()
	dir := root
	for i := 0; i < 14; i++ {
		dir = filepath.Join(dir, "d")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	top := filepath.Join(root, "AGENTS.md")
	leaf := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(top, []byte("top"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(leaf, []byte("leaf"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(dir, ""), root)
	want := []string{top, leaf}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestAgentDirContextFileOnce(t *testing.T) {
	dir := t.TempDir()
	agents := filepath.Join(dir, "AGENTS.md")
	if err := os.WriteFile(agents, []byte("once"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(dir, dir), dir)
	if len(got) != 1 || got[0] != agents {
		t.Fatalf("paths=%v", got)
	}
}

func TestAgentDirSymlinkToAncestorLoadsOnce(t *testing.T) {
	temp := t.TempDir()
	shared := filepath.Join(temp, "shared")
	project := filepath.Join(shared, "project")
	linkedAgent := filepath.Join(temp, "linked-agent")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shared, "AGENTS.md"), []byte("shared instructions"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, linkedAgent); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(project, linkedAgent), shared, linkedAgent)
	want := []string{filepath.Join(linkedAgent, "AGENTS.md")}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
	built := Build(Options{Cwd: project, AgentDir: linkedAgent})
	if n := strings.Count(built, "shared instructions"); n != 1 {
		t.Fatalf("injected %d times:\n%s", n, built)
	}
}

func TestAncestorSymlinkToGlobalContextLoadsOnce(t *testing.T) {
	cwd := t.TempDir()
	agent := t.TempDir()
	global := filepath.Join(agent, "AGENTS.md")
	if err := os.WriteFile(global, []byte("global instructions"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(global, filepath.Join(cwd, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(cwd, agent), cwd, agent)
	want := []string{global}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
	built := Build(Options{Cwd: cwd, AgentDir: agent})
	if n := strings.Count(built, "global instructions"); n != 1 {
		t.Fatalf("injected %d times:\n%s", n, built)
	}
}

func TestDistinctContextFilesWithSameContentStayOrdered(t *testing.T) {
	cwd := t.TempDir()
	agent := t.TempDir()
	global := filepath.Join(agent, "AGENTS.md")
	local := filepath.Join(cwd, "AGENTS.md")
	if err := os.WriteFile(global, []byte("same instructions"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("same instructions"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(cwd, agent), cwd, agent)
	want := []string{global, local}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestWindowsCaseAliasLoadsContextOnce(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows paths are case-insensitive")
	}
	temp := t.TempDir()
	demo := filepath.Join(temp, "Demo")
	project := filepath.Join(demo, "proj")
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(demo, "AGENTS.md"), []byte("demo instructions"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(project, filepath.Join(temp, "demo")), demo, filepath.Join(temp, "demo"))
	if len(got) != 1 {
		t.Fatalf("paths=%v", got)
	}
	built := Build(Options{Cwd: project, AgentDir: filepath.Join(temp, "demo")})
	if n := strings.Count(built, "demo instructions"); n != 1 {
		t.Fatalf("injected %d times:\n%s", n, built)
	}
}

func TestPathComparisonKeyFoldsCaseOnlyWhenAsked(t *testing.T) {
	raw := `C:\Temp\Demo\AGENTS.md`
	if got := pathComparisonKey(raw, true); got != `c:\temp\demo\agents.md` {
		t.Fatalf("folded=%q", got)
	}
	if got := pathComparisonKey(raw, false); got != raw {
		t.Fatalf("unfolded=%q", got)
	}
	if got := pathComparisonKey(`/tmp/Demo/AGENTS.md`, false); got != `/tmp/Demo/AGENTS.md` {
		t.Fatalf("unix=%q", got)
	}
}

func TestNestedWorktreeSkipsMainContextFile(t *testing.T) {
	repo := t.TempDir()
	wtGit := filepath.Join(repo, ".git", "worktrees", "feat")
	feat := filepath.Join(repo, "nested", "feat")
	sub := filepath.Join(feat, "sub")
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeGitFile(t, filepath.Join(wtGit, "HEAD"), "ref: refs/heads/feat\n")
	writeGitFile(t, filepath.Join(wtGit, "commondir"), "../..\n")
	writeGitFile(t, filepath.Join(feat, ".git"), "gitdir: "+wtGit+"\n")
	mainAgents := filepath.Join(repo, "AGENTS.md")
	wtAgents := filepath.Join(feat, "AGENTS.md")
	writeGitFile(t, mainAgents, "main-agents")
	writeGitFile(t, wtAgents, "wt-agents")

	got := filterUnder(ContextFilePaths(sub, ""), repo)
	if strings.Join(got, "\n") != wtAgents {
		t.Fatalf("paths=%v want %s", got, wtAgents)
	}
}

func TestNestedWorktreeSymlinkSkipsMainContextFile(t *testing.T) {
	repo := t.TempDir()
	wtGit := filepath.Join(repo, ".git", "worktrees", "feat")
	feat := filepath.Join(repo, "nested", "feat")
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feat, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeGitFile(t, filepath.Join(wtGit, "HEAD"), "ref: refs/heads/feat\n")
	writeGitFile(t, filepath.Join(wtGit, "commondir"), "../..\n")
	writeGitFile(t, filepath.Join(feat, ".git"), "gitdir: "+wtGit+"\n")
	mainAgents := filepath.Join(repo, "AGENTS.md")
	wtAgents := filepath.Join(feat, "AGENTS.md")
	writeGitFile(t, mainAgents, "shared-agents")
	if err := os.Symlink(mainAgents, wtAgents); err != nil {
		t.Fatal(err)
	}
	got := filterUnder(ContextFilePaths(feat, ""), repo)
	if strings.Join(got, "\n") != wtAgents {
		t.Fatalf("paths=%v want %s", got, wtAgents)
	}
}

func TestNestedWorktreeKeepsDifferentBasename(t *testing.T) {
	repo := t.TempDir()
	wtGit := filepath.Join(repo, ".git", "worktrees", "feat")
	feat := filepath.Join(repo, "nested", "feat")
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feat, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeGitFile(t, filepath.Join(wtGit, "HEAD"), "ref: refs/heads/feat\n")
	writeGitFile(t, filepath.Join(wtGit, "commondir"), "../..\n")
	writeGitFile(t, filepath.Join(feat, ".git"), "gitdir: "+wtGit+"\n")
	mainAgents := filepath.Join(repo, "AGENTS.md")
	wtClaude := filepath.Join(feat, "CLAUDE.md")
	writeGitFile(t, mainAgents, "main-agents")
	writeGitFile(t, wtClaude, "wt-claude")
	got := filterUnder(ContextFilePaths(feat, ""), repo)
	want := []string{mainAgents, wtClaude}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestOrdinaryRepoKeepsAncestorContext(t *testing.T) {
	repo := t.TempDir()
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	root := filepath.Join(repo, "AGENTS.md")
	nested := filepath.Join(sub, "AGENTS.md")
	writeGitFile(t, root, "root")
	writeGitFile(t, nested, "nested")
	got := filterUnder(ContextFilePaths(sub, ""), repo)
	want := []string{root, nested}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestSiblingWorktreeKeepsAncestorContext(t *testing.T) {
	parent := t.TempDir()
	main := filepath.Join(parent, "main")
	feat := filepath.Join(parent, "feat")
	wtGit := filepath.Join(main, ".git", "worktrees", "feat")
	if err := os.MkdirAll(wtGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(feat, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(main, ".git", "HEAD"), "ref: refs/heads/main\n")
	writeGitFile(t, filepath.Join(wtGit, "HEAD"), "ref: refs/heads/feat\n")
	writeGitFile(t, filepath.Join(wtGit, "commondir"), "../..\n")
	writeGitFile(t, filepath.Join(feat, ".git"), "gitdir: "+wtGit+"\n")
	parentFile := filepath.Join(parent, "AGENTS.md")
	mainFile := filepath.Join(main, "AGENTS.md")
	featFile := filepath.Join(feat, "AGENTS.md")
	writeGitFile(t, parentFile, "parent")
	writeGitFile(t, mainFile, "main-body")
	writeGitFile(t, featFile, "feat-body")
	got := filterUnder(ContextFilePaths(feat, ""), parent)
	want := []string{parentFile, featFile}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestBareLayoutKeepsAncestorContext(t *testing.T) {
	proj := t.TempDir()
	bare := filepath.Join(proj, ".bare")
	main := filepath.Join(proj, "main")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(bare, "HEAD"), "ref: refs/heads/main\n")
	writeGitFile(t, filepath.Join(main, ".git"), "gitdir: "+bare+"\n")
	outer := filepath.Join(proj, "AGENTS.md")
	inner := filepath.Join(main, "AGENTS.md")
	writeGitFile(t, outer, "outer")
	writeGitFile(t, inner, "inner")
	got := filterUnder(ContextFilePaths(main, ""), proj)
	want := []string{outer, inner}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func TestSubmoduleKeepsAncestorContext(t *testing.T) {
	repo := t.TempDir()
	modGit := filepath.Join(repo, ".git", "modules", "sub")
	sub := filepath.Join(repo, "sub")
	if err := os.MkdirAll(modGit, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	writeGitFile(t, filepath.Join(modGit, "HEAD"), "ref: refs/heads/main\n")
	writeGitFile(t, filepath.Join(sub, ".git"), "gitdir: "+modGit+"\n")
	root := filepath.Join(repo, "AGENTS.md")
	nested := filepath.Join(sub, "AGENTS.md")
	writeGitFile(t, root, "root")
	writeGitFile(t, nested, "nested")
	got := filterUnder(ContextFilePaths(sub, ""), repo)
	want := []string{root, nested}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("paths=%v want %v", got, want)
	}
}

func writeGitFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func filterUnder(paths []string, roots ...string) []string {
	var out []string
	for _, p := range paths {
		for _, root := range roots {
			rel, err := filepath.Rel(root, p)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			out = append(out, p)
			break
		}
	}
	return out
}

func TestDiscoverTemplates(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	dir := filepath.Join(agent, "prompts")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	body := "---\ndescription: Review a path\n---\n\nReview $1\n"
	if err := os.WriteFile(filepath.Join(dir, "review.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, diags := DiscoverTemplates(cwd, agent, nil, true, true)
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %+v", diags)
	}
	if len(got) != 1 || got[0].Name != "review" {
		t.Fatalf("%+v", got)
	}
	expanded, ok := ExpandTemplate("/review src/", got)
	if !ok || !strings.Contains(expanded, "Review src/") {
		t.Fatalf("expanded=%q ok=%v", expanded, ok)
	}

	proj := filepath.Join(cwd, ".pigo", "prompts")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "secret.md"), []byte("---\ndescription: Secret\n---\n\nhidden\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	skipped, _ := DiscoverTemplates(cwd, agent, nil, true, false)
	if len(skipped) != 1 || skipped[0].Name != "review" {
		t.Fatalf("untrusted templates = %+v", skipped)
	}
	withProj, _ := DiscoverTemplates(cwd, agent, nil, true, true)
	if len(withProj) != 2 {
		t.Fatalf("trusted templates = %+v", withProj)
	}
}

func TestSystemPromptFileReplacesDefault(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "SYSTEM.md"), []byte("global-system"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: cwd, AgentDir: agent})
	if !strings.Contains(got, "global-system") {
		t.Fatalf("missing SYSTEM.md:\n%s", got)
	}
	if strings.Contains(got, "expert coding assistant") {
		t.Fatalf("default prompt should be replaced:\n%s", got)
	}
}

func TestProjectSystemPromptBeatsGlobalWhenTrusted(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, "SYSTEM.md"), []byte("global-system"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "SYSTEM.md"), []byte("project-system"), 0o644); err != nil {
		t.Fatal(err)
	}
	untrusted := Build(Options{Cwd: cwd, AgentDir: agent})
	if !strings.Contains(untrusted, "global-system") || strings.Contains(untrusted, "project-system") {
		t.Fatalf("untrusted should use global SYSTEM.md:\n%s", untrusted)
	}
	trusted := Build(Options{Cwd: cwd, AgentDir: agent, ProjectTrusted: true})
	if !strings.Contains(trusted, "project-system") || strings.Contains(trusted, "global-system") {
		t.Fatalf("trusted should use project SYSTEM.md:\n%s", trusted)
	}
}

func TestCLICustomBeatsSystemPromptFile(t *testing.T) {
	agent := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "SYSTEM.md"), []byte("file-system"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{AgentDir: agent, Custom: "cli-system"})
	if !strings.Contains(got, "cli-system") {
		t.Fatalf("missing CLI prompt:\n%s", got)
	}
	if strings.Contains(got, "file-system") {
		t.Fatalf("CLI custom should win:\n%s", got)
	}
}

func TestAppendSystemPromptFile(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "APPEND_SYSTEM.md"), []byte("global-append"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{Cwd: cwd, AgentDir: agent})
	if !strings.Contains(got, "expert coding assistant") {
		t.Fatalf("default prompt should remain:\n%s", got)
	}
	if !strings.Contains(got, "global-append") {
		t.Fatalf("missing APPEND_SYSTEM.md:\n%s", got)
	}
}

func TestCLIAppendBeatsAppendSystemFile(t *testing.T) {
	agent := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "APPEND_SYSTEM.md"), []byte("file-append"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{AgentDir: agent, Append: []string{"cli-append"}})
	if !strings.Contains(got, "cli-append") {
		t.Fatalf("missing CLI append:\n%s", got)
	}
	if strings.Contains(got, "file-append") {
		t.Fatalf("CLI append should skip discovered file:\n%s", got)
	}
}

func TestSystemPromptPathsForStartup(t *testing.T) {
	agent := t.TempDir()
	cwd := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	sys := filepath.Join(cwd, ".pigo", "SYSTEM.md")
	appendPath := filepath.Join(agent, "APPEND_SYSTEM.md")
	if err := os.WriteFile(sys, []byte("sys"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(appendPath, []byte("append"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := SystemPromptFilePaths(cwd, agent, true)
	if len(got) != 2 || got[0] != sys || got[1] != appendPath {
		t.Fatalf("paths=%v want [%s %s]", got, sys, appendPath)
	}
	untrusted := SystemPromptFilePaths(cwd, agent, false)
	if len(untrusted) != 1 || untrusted[0] != appendPath {
		t.Fatalf("untrusted paths=%v", untrusted)
	}
}

var testSnippets = map[string]string{
	"read":  "Read file contents",
	"bash":  "Execute bash commands (ls, grep, find, etc.)",
	"write": "Create or overwrite files",
	"grep":  "Search file contents for patterns (respects .gitignore)",
}

var testGuidelines = map[string][]string{
	"read":  {"Use read to examine files instead of cat or sed."},
	"bash":  {"You can inspect PIGO_* environment variables for current model and session details."},
	"write": {"Use write only for new files or complete rewrites.", "Use read to examine files instead of cat or sed."},
}

func toolsNamed(names ...string) []ai.Tool {
	out := make([]ai.Tool, len(names))
	for i, n := range names {
		out[i] = ai.Tool{Name: n, Description: "full " + n + " description"}
	}
	return out
}

func TestCollectDefaultPromptLayout(t *testing.T) {
	cwd := t.TempDir()
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	agentsPath := filepath.Join(cwd, "AGENTS.md")
	if err := os.WriteFile(agentsPath, []byte("Use tabs."), 0o644); err != nil {
		t.Fatal(err)
	}
	opts := Options{
		Cwd:            cwd,
		PackageDir:     `C:\missing\pigo-pkg`,
		Append:         []string{"extra rules"},
		Tools:          toolsNamed("read", "custom", "bash", "write"),
		ToolSnippets:   testSnippets,
		ToolGuidelines: testGuidelines,
		Skills:         []skills.Skill{{Name: "demo", Description: "Do the demo", FilePath: "/tmp/SKILL.md"}},
		MCPServers:     "- docs: Search the docs",
	}
	got := Collect(opts)
	want := map[string]string{
		SectionPreamble: "You are an expert coding assistant operating inside pigo, a coding agent harness. " +
			"You help users by reading files, executing commands, editing code, and writing new files.",
		SectionTools: "<tools>\n" +
			"- read: Read file contents\n" +
			"- bash: Execute bash commands (ls, grep, find, etc.)\n" +
			"- write: Create or overwrite files\n\n" +
			"In addition to the tools above, you may have access to other custom tools depending on the project.\n" +
			"</tools>",
		SectionRules: "<rules>\n" +
			"- Use bash for file operations like ls, rg, find\n" +
			"- Use read to examine files instead of cat or sed.\n" +
			"- You can inspect PIGO_* environment variables for current model and session details.\n" +
			"- Use write only for new files or complete rewrites.\n" +
			"- Be concise in your responses\n" +
			"- Show file paths clearly when working with files\n" +
			"</rules>",
		SectionDocs:     "<docs>\n" + docsSectionText("C:/missing/pigo-pkg") + "\n</docs>",
		SectionAddendum: "<addendum>\nextra rules\n</addendum>",
		SectionProjectContext: "<project_context>\n" +
			"Project-specific instructions and guidelines:\n\n" +
			`<project_instructions path="` + agentsPath + `">` + "\nUse tabs.\n</project_instructions>\n" +
			"</project_context>",
		SectionSkills:     "<skills>\n" + skills.FormatForPrompt(opts.Skills, "read") + "\n</skills>",
		SectionCwd:        "<cwd>\n" + cwd + "\n</cwd>",
		SectionMCPServers: "<mcp_servers>\n- docs: Search the docs\n</mcp_servers>",
	}
	gotMap := got.Map()
	if len(gotMap) != len(want) {
		t.Fatalf("sections = %v", gotMap)
	}
	for name, text := range want {
		if gotMap[name] != text {
			t.Fatalf("section %s:\n%s\nwant:\n%s", name, gotMap[name], text)
		}
	}
	order := []string{SectionPreamble, SectionTools, SectionRules, SectionDocs, SectionAddendum, SectionProjectContext, SectionSkills, SectionCwd, SectionMCPServers}
	parts := make([]string, len(order))
	for i, name := range order {
		parts[i] = want[name]
	}
	if text := Build(opts); text != strings.Join(parts, "\n\n") {
		t.Fatalf("render:\n%s", text)
	}
	if strings.Contains(got.Render(), "Current date") || got.Get(SectionDate) != "" || got.Get(SectionAppend) != "" {
		t.Fatalf("legacy sections emitted: %v", gotMap)
	}
}

func TestCollectToolsNoneAndShellFallbackRules(t *testing.T) {
	none := Collect(Options{Tools: toolsNamed("custom")})
	if !strings.HasPrefix(none.Get(SectionTools), "<tools>\n(none)\n\nIn addition to the tools above") {
		t.Fatalf("tools = %q", none.Get(SectionTools))
	}
	if none.Get(SectionRules) != "<rules>\n- Be concise in your responses\n- Show file paths clearly when working with files\n</rules>" {
		t.Fatalf("rules = %q", none.Get(SectionRules))
	}
	cases := []struct {
		tools []string
		want  string
	}{
		{[]string{"bash"}, "- Use bash for file operations like ls, rg, find\n"},
		{[]string{"powershell"}, "- Use PowerShell for file operations like listing, searching, and finding files\n"},
		{[]string{"bash", "powershell"}, "- Use bash or PowerShell for file operations like listing, searching, and finding files\n"},
		{[]string{"bash", "grep"}, ""},
	}
	for _, c := range cases {
		rules := Collect(Options{Tools: toolsNamed(c.tools...)}).Get(SectionRules)
		if c.want == "" {
			if strings.Contains(rules, "for file operations") {
				t.Fatalf("%v: unexpected fallback rule in %q", c.tools, rules)
			}
			continue
		}
		if !strings.HasPrefix(rules, "<rules>\n"+c.want) {
			t.Fatalf("%v: rules = %q", c.tools, rules)
		}
	}
}

func TestCollectOnlyDeclaredToolsContribute(t *testing.T) {
	got := Collect(Options{
		Tools:          toolsNamed("bash"),
		ToolSnippets:   testSnippets,
		ToolGuidelines: testGuidelines,
	})
	text := got.Render()
	if strings.Contains(text, "- read:") || strings.Contains(text, "Use read to examine") {
		t.Fatalf("undeclared read leaked into prompt:\n%s", text)
	}
	if strings.Contains(text, "full bash description") {
		t.Fatalf("tools section should list snippets, not descriptions:\n%s", text)
	}
}

func TestCollectCustomPromptSkipsToolsAndRules(t *testing.T) {
	custom := Collect(Options{
		Custom:         "only custom",
		Cwd:            `C:\work\repo`,
		Tools:          toolsNamed("read"),
		ToolSnippets:   testSnippets,
		ToolGuidelines: testGuidelines,
	})
	if custom.Get(SectionPreamble) != "only custom" {
		t.Fatalf("preamble = %q", custom.Get(SectionPreamble))
	}
	if custom.Get(SectionTools) != "" || custom.Get(SectionRules) != "" || custom.Get(SectionDocs) != "" {
		t.Fatalf("custom prompt should not grow tools, rules, or docs: %v", custom.Map())
	}
	if custom.Get(SectionCwd) != "<cwd>\nC:/work/repo\n</cwd>" {
		t.Fatalf("cwd = %q", custom.Get(SectionCwd))
	}
}

func TestCollectIncludesGuidelines(t *testing.T) {
	got := Collect(Options{
		Tools:      toolsNamed("direct"),
		Guidelines: "USE THE DIRECT TOOL",
		Skills:     []skills.Skill{{Name: "demo", Description: "Do the demo", FilePath: "/tmp/SKILL.md"}},
	})
	if got.Get(SectionGuidelines) != "<guidelines>\nUSE THE DIRECT TOOL\n</guidelines>" {
		t.Fatalf("guidelines = %q", got.Get(SectionGuidelines))
	}
	if got.Get(SectionSkills) != "" {
		t.Fatalf("skills should be absent without read or bash: %q", got.Get(SectionSkills))
	}
}

func TestSystemPromptFileOmitsDocsSection(t *testing.T) {
	agent := t.TempDir()
	if err := os.WriteFile(filepath.Join(agent, "SYSTEM.md"), []byte("global-system"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := Build(Options{AgentDir: agent, PackageDir: "/pkg"})
	if !strings.Contains(got, "global-system") {
		t.Fatalf("missing SYSTEM.md:\n%s", got)
	}
	if strings.Contains(got, "<docs>") || strings.Contains(got, "Main documentation:") {
		t.Fatalf("SYSTEM.md should omit the docs section:\n%s", got)
	}
}

func TestPackageDirPrefersEnv(t *testing.T) {
	t.Setenv("PIGO_PACKAGE_DIR", ` /from-env `)
	if got := PackageDir(); got != "/from-env" {
		t.Fatalf("PackageDir=%q", got)
	}
}

func TestPackageDirUsesResolvedExecutable(t *testing.T) {
	t.Setenv("PIGO_PACKAGE_DIR", "  ")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	if got := PackageDir(); got != filepath.Dir(exe) {
		t.Fatalf("PackageDir=%q want %q", got, filepath.Dir(exe))
	}
}

func docsSectionText(dir string) string {
	return strings.Join([]string{
		"pigo documentation (read only when the user asks about pigo itself, its extensions, themes, skills, or TUI):",
		"- Main documentation: " + dir + "/README.md",
		"- Additional docs: " + dir + "/docs",
		"- Examples: " + dir + "/examples (extensions, skills, prompt templates, themes)",
		"- When reading pigo docs or examples, resolve docs/... under Additional docs and examples/... under Examples, not the current working directory",
		"- When asked about: extensions (docs/extensions.md, examples/extensions/), themes (docs/themes.md), skills (docs/skills.md), prompt templates (docs/prompt-templates.md), TUI (docs/usage.md), keybindings (docs/keybindings.md), providers (docs/providers.md), adding models (docs/models.md), pigo packages (docs/packages.md), environment variables (docs/environment.md), MCP servers (docs/mcp.md), codemode scripts and non-LLM models such as classifiers and image models (docs/codemode.md)",
		"- When working on pigo topics, read the docs and examples, and follow .md cross-references before implementing",
		"- Always read pigo .md files completely and follow links to related docs (e.g., docs/README.md)",
	}, "\n")
}

func TestCollectHiddenReadersKeepSkills(t *testing.T) {
	skill := []skills.Skill{{Name: "demo", Description: "Do the demo", FilePath: "/tmp/SKILL.md"}}

	both := Collect(Options{
		Tools:    toolsNamed("bash", "read"),
		Selected: []string{"bash", "read"},
		Skills:   skill,
	})
	if !strings.Contains(both.Get(SectionSkills), "Use the read tool to load a skill's file") {
		t.Fatalf("declared read should be named:\n%s", both.Get(SectionSkills))
	}

	bashNamed := Collect(Options{
		Tools:    toolsNamed("bash", "codemode"),
		Selected: []string{"read", "bash", "codemode"},
		Skills:   skill,
	})
	if !strings.Contains(bashNamed.Get(SectionSkills), "Use bash to load a skill's file") {
		t.Fatalf("visible bash should be named:\n%s", bashNamed.Get(SectionSkills))
	}
	if strings.Contains(bashNamed.Get(SectionSkills), "Use the read tool") {
		t.Fatalf("hidden read was named:\n%s", bashNamed.Get(SectionSkills))
	}

	hidden := Collect(Options{
		Tools:    toolsNamed("codemode"),
		Selected: []string{"read", "bash", "codemode"},
		Skills:   skill,
	})
	text := hidden.Get(SectionSkills)
	if !strings.Contains(text, "Load a skill's file when the task matches its description.") {
		t.Fatalf("hidden readers dropped skills:\n%s", text)
	}
	if strings.Contains(text, "Use the read tool") || strings.Contains(text, "Use bash to load") {
		t.Fatalf("hidden readers were named:\n%s", text)
	}

	none := Collect(Options{
		Tools:    toolsNamed("edit"),
		Selected: []string{"edit"},
		Skills:   skill,
	})
	if none.Get(SectionSkills) != "" {
		t.Fatalf("skills without readers: %q", none.Get(SectionSkills))
	}
}

func TestBuildInjectsSkillsWithBashOnly(t *testing.T) {
	got := Build(Options{
		Skills: []skills.Skill{{Name: "demo", Description: "Do the demo", FilePath: "/tmp/SKILL.md"}},
		Tools:  []ai.Tool{{Name: "bash"}},
	})
	if !strings.Contains(got, "Use bash to load a skill") || !strings.Contains(got, "<name>demo</name>") {
		t.Fatalf("bash skills missing:\n%s", got)
	}
	none := Build(Options{
		Skills: []skills.Skill{{Name: "demo", Description: "Do the demo", FilePath: "/tmp/SKILL.md"}},
		Tools:  []ai.Tool{{Name: "edit"}},
	})
	if strings.Contains(none, "<available_skills>") {
		t.Fatalf("skills leaked without read/bash:\n%s", none)
	}
}
