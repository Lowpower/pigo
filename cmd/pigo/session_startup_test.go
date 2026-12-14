package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/sandbox"
	"github.com/Lowpower/pigo/internal/session"
)

func TestStartupSessionForksOtherProject(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	src := flushStartupSession(t, there, agent, "other-project-id")

	var out bytes.Buffer
	pick, err := selectStartupSession(strings.NewReader("y\n"), &out, ioDiscard(), cliFlags{sessionPath: "other-project-id"}, here, agent, "", "text")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Session found in different project:") || !strings.Contains(out.String(), "Fork this session into current directory?") {
		t.Fatalf("out = %s", out.String())
	}
	if pick.sess == nil || pick.sess.ParentSession() != src.File() {
		t.Fatalf("parent = %+v", pick.sess)
	}
	if filepath.Clean(pick.sess.Header().Cwd) != absPath(t, here) {
		t.Fatalf("fork cwd = %s", pick.sess.Header().Cwd)
	}
	found, err := session.FindExactIDAt(here, agent, pick.sess.ID(), "")
	if err != nil || found.File() != pick.sess.File() {
		t.Fatalf("lookup = %v %v", found, err)
	}
}

func TestStartupSessionForkDeclineAndMissing(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	flushStartupSession(t, there, agent, "other-project-id")

	var out bytes.Buffer
	_, err := selectStartupSession(strings.NewReader("n\n"), &out, ioDiscard(), cliFlags{sessionPath: "other-project-id"}, here, agent, "", "text")
	if !errors.Is(err, errStartupAbort) {
		t.Fatalf("decline err = %v", err)
	}
	if !strings.Contains(out.String(), "Aborted.") {
		t.Fatalf("out = %s", out.String())
	}
	paths, err := session.List(here, agent)
	if err != nil || len(paths) != 0 {
		t.Fatalf("sessions = %v %v", paths, err)
	}

	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: "missing-id"}, here, agent, "", "text")
	if err == nil || !strings.Contains(err.Error(), "No session found matching 'missing-id'") {
		t.Fatalf("missing err = %v", err)
	}
}

func TestStartupForkOtherProjectWithoutPrompt(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	src := flushStartupSession(t, there, agent, "fork-source")
	pick, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{fork: "fork-source"}, here, agent, "", "text")
	if err != nil {
		t.Fatal(err)
	}
	if pick.sess.ParentSession() != src.File() || filepath.Clean(pick.sess.Header().Cwd) != absPath(t, here) {
		t.Fatalf("fork = cwd %s parent %s", pick.sess.Header().Cwd, pick.sess.ParentSession())
	}
}

func TestAbsFromLaunchKeepsPackageSpecs(t *testing.T) {
	got := absFromLaunch("/work", []string{"npm:left-pad", "builtin:mcp", "git:host/repo", "skill", "/abs/skill"})
	want := []string{"npm:left-pad", "builtin:mcp", "git:host/repo", "/work/skill", "/abs/skill"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("paths = %#v", got)
	}
}

func TestStartupFlagConflicts(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	cases := []struct {
		name string
		f    cliFlags
		want string
	}{
		{
			name: "fork and session",
			f:    cliFlags{fork: "src", sessionPath: "other"},
			want: "--fork cannot be combined with --session",
		},
		{
			name: "fork continue and no-session",
			f:    cliFlags{fork: "src", continueSession: true, noSession: true},
			want: "--fork cannot be combined with --continue, --no-session",
		},
		{
			name: "fork conflict wins over session-id",
			f:    cliFlags{fork: "src", sessionPath: "other", sessionID: "bad id", continueSession: true, resume: true, noSession: true},
			want: "--fork cannot be combined with --session, --continue, --resume, --no-session",
		},
		{
			name: "session-id and resume",
			f:    cliFlags{sessionID: "new-id", resume: true},
			want: "--session-id cannot be combined with --resume",
		},
		{
			name: "session-id session and continue",
			f:    cliFlags{sessionID: "new-id", sessionPath: "x", continueSession: true},
			want: "--session-id cannot be combined with --session, --continue",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), tc.f, here, agent, "", "text")
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestStartupRejectsInvalidSessionID(t *testing.T) {
	const want = "Session id must be non-empty, contain only alphanumeric characters, '-', '_', and '.', and start and end with an alphanumeric character"
	cases := []struct {
		name string
		f    func(srcID string) cliFlags
	}{
		{name: "session-id space", f: func(string) cliFlags { return cliFlags{sessionID: "bad id"} }},
		{name: "session-id leading dot", f: func(string) cliFlags { return cliFlags{sessionID: ".foo"} }},
		{name: "fork and space", f: func(srcID string) cliFlags { return cliFlags{fork: srcID, sessionID: "bad id"} }},
		{name: "fork and leading dot", f: func(srcID string) cliFlags { return cliFlags{fork: srcID, sessionID: ".foo"} }},
		{name: "no-session and space", f: func(string) cliFlags { return cliFlags{noSession: true, sessionID: "bad id"} }},
		{name: "no-session and leading dot", f: func(string) cliFlags { return cliFlags{noSession: true, sessionID: ".foo"} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agent := t.TempDir()
			here := t.TempDir()
			src := flushStartupSession(t, here, agent, "fork-source")
			before, err := os.ReadFile(src.File())
			if err != nil {
				t.Fatal(err)
			}
			_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), tc.f(src.ID()), here, agent, "", "text")
			if err == nil || err.Error() != want {
				t.Fatalf("err = %v", err)
			}
			paths, err := session.List(here, agent)
			if err != nil || len(paths) != 1 {
				t.Fatalf("sessions = %v %v", paths, err)
			}
			after, err := os.ReadFile(src.File())
			if err != nil || string(after) != string(before) {
				t.Fatal("source session changed")
			}
		})
	}
}

func TestStartupForkUsesSessionID(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	src := flushStartupSession(t, here, agent, "local-source")
	pick, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{fork: src.ID(), sessionID: "forked-id"}, here, agent, "", "text")
	if err != nil {
		t.Fatal(err)
	}
	if pick.sess.ID() != "forked-id" || pick.sess.ParentSession() != src.File() {
		t.Fatalf("fork id = %s parent = %s", pick.sess.ID(), pick.sess.ParentSession())
	}
	if !strings.HasSuffix(filepath.Base(pick.sess.File()), "_forked-id.jsonl") {
		t.Fatalf("file = %s", pick.sess.File())
	}
	opened, err := session.Open(pick.sess.File())
	if err != nil {
		t.Fatal(err)
	}
	if opened.ID() != "forked-id" || opened.ParentSession() != src.File() {
		t.Fatalf("reopen id = %s parent = %s", opened.ID(), opened.ParentSession())
	}
}

func TestStartupForkSessionIDAlreadyExists(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	src := flushStartupSession(t, here, agent, "source-id")
	taken := flushStartupSession(t, here, agent, "taken-id")
	beforeSrc, err := os.ReadFile(src.File())
	if err != nil {
		t.Fatal(err)
	}
	beforeTaken, err := os.ReadFile(taken.File())
	if err != nil {
		t.Fatal(err)
	}
	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{fork: src.ID(), sessionID: "taken-id"}, here, agent, "", "text")
	if err == nil || err.Error() != "Session already exists with id 'taken-id'" {
		t.Fatalf("err = %v", err)
	}
	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{fork: "missing-source", sessionID: "taken-id"}, here, agent, "", "text")
	if err == nil || err.Error() != "Session already exists with id 'taken-id'" {
		t.Fatalf("missing source err = %v", err)
	}
	afterSrc, err := os.ReadFile(src.File())
	if err != nil || string(afterSrc) != string(beforeSrc) {
		t.Fatal("source session changed")
	}
	afterTaken, err := os.ReadFile(taken.File())
	if err != nil || string(afterTaken) != string(beforeTaken) {
		t.Fatal("existing session changed")
	}
	paths, err := session.List(here, agent)
	if err != nil || len(paths) != 2 {
		t.Fatalf("sessions = %v %v", paths, err)
	}
}

func TestStartupNoSessionKeepsSessionID(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	pick, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{noSession: true, sessionID: "mem-id"}, here, agent, "", "text")
	if err != nil {
		t.Fatal(err)
	}
	if pick.sess == nil || pick.sess.ID() != "mem-id" || pick.sess.Persisting() {
		t.Fatalf("session = %+v", pick.sess)
	}
	paths, err := session.List(here, agent)
	if err != nil || len(paths) != 0 {
		t.Fatalf("sessions = %v %v", paths, err)
	}
}

func TestStartupForkLocalCopies(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	src := flushStartupSession(t, here, agent, "local-source")
	pick, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{fork: src.File()}, here, agent, "", "text")
	if err != nil {
		t.Fatal(err)
	}
	if pick.sess.ID() == src.ID() || pick.sess.ParentSession() != src.File() {
		t.Fatalf("fork id = %s parent = %s", pick.sess.ID(), pick.sess.ParentSession())
	}
}

func TestStartupSessionPathUsesHeaderCwd(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	src := flushStartupSession(t, there, agent, "path-id")
	pick, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: src.File()}, here, agent, "", "text")
	if err != nil {
		t.Fatal(err)
	}
	if pick.sess.ID() != src.ID() || filepath.Clean(pick.cwd) != absPath(t, there) {
		t.Fatalf("pick cwd = %s id = %s", pick.cwd, pick.sess.ID())
	}
}

func TestStartupMissingCwd(t *testing.T) {
	agent := t.TempDir()
	here := t.TempDir()
	gone := t.TempDir()
	src := flushStartupSession(t, gone, agent, "gone-id")
	before, err := os.ReadFile(src.File())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(gone); err != nil {
		t.Fatal(err)
	}

	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: src.File()}, here, agent, "", "text")
	if err == nil || !strings.Contains(err.Error(), "Stored session working directory does not exist") {
		t.Fatalf("text err = %v", err)
	}
	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: src.File()}, here, agent, "", "json")
	if err == nil || !strings.Contains(err.Error(), "Current working directory:") {
		t.Fatalf("json err = %v", err)
	}
	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: src.File()}, here, agent, "", "rpc")
	if err == nil || !strings.Contains(err.Error(), src.File()) {
		t.Fatalf("rpc err = %v", err)
	}

	prev := promptMissingSessionCwd
	t.Cleanup(func() { promptMissingSessionCwd = prev })
	promptMissingSessionCwd = func(_ io.Reader, _ io.Writer, _ session.CwdIssue) (bool, error) {
		return false, nil
	}
	_, err = selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: src.File()}, here, agent, "", "interactive")
	if !errors.Is(err, errStartupAbort) {
		t.Fatalf("cancel err = %v", err)
	}
	promptMissingSessionCwd = func(_ io.Reader, _ io.Writer, _ session.CwdIssue) (bool, error) {
		return true, nil
	}
	pick, err := selectStartupSession(strings.NewReader(""), ioDiscard(), ioDiscard(), cliFlags{sessionPath: src.File()}, here, agent, "", "interactive")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(pick.cwd) != absPath(t, here) {
		t.Fatalf("continue cwd = %s", pick.cwd)
	}
	after, err := os.ReadFile(src.File())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatal("continuing rewrote the session file")
	}
	opened, err := session.Open(src.File())
	if err != nil {
		t.Fatal(err)
	}
	if opened.Header().Cwd != src.Header().Cwd {
		t.Fatalf("header cwd = %s", opened.Header().Cwd)
	}
}

func flushStartupSession(t *testing.T, cwd, agent, id string) *session.Manager {
	t.Helper()
	m := session.NewWithID(cwd, agent, id, "")
	if _, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"}); err != nil {
		t.Fatal(err)
	}
	return m
}

func absPath(t *testing.T, p string) string {
	t.Helper()
	abs, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(abs)
}

func ioDiscard() *bytes.Buffer { return &bytes.Buffer{} }

func TestRunRootSessionOutcomes(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(wd)
		sandbox.SetProjectTrusted(true)
		_ = os.Unsetenv("PIGO_OFFLINE")
	})
	agent := t.TempDir()
	here := t.TempDir()
	there := t.TempDir()
	if err := os.WriteFile(filepath.Join(there, "AGENTS.md"), []byte("context-from-b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	src := flushStartupSession(t, there, agent, "path-session")
	if err := os.Chdir(here); err != nil {
		t.Fatal(err)
	}

	missing := newRootCmd()
	var miss bytes.Buffer
	missing.SetOut(&miss)
	missing.SetErr(&miss)
	missing.SetArgs([]string{"--config-dir", agent, "--session", "no-such-id", "--print", "--offline", "--no-extensions", "--no-mcp"})
	err = missing.Execute()
	if err == nil || !strings.Contains(err.Error(), "No session found matching 'no-such-id'") {
		t.Fatalf("missing = %v\n%s", err, miss.String())
	}

	opened := newRootCmd()
	var out bytes.Buffer
	opened.SetOut(&out)
	opened.SetErr(&out)
	opened.SetArgs([]string{"--config-dir", agent, "--session", src.File(), "--print", "--offline", "--no-extensions", "--no-mcp"})
	if err := opened.Execute(); err != nil {
		t.Fatal(err)
	}
	got, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(got) != absPath(t, there) {
		t.Fatalf("cwd = %s want %s\n%s", got, there, out.String())
	}
}
