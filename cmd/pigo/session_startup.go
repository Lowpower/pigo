package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lowpower/pigo/internal/pkgmgr"
	"github.com/Lowpower/pigo/internal/session"
	"github.com/Lowpower/pigo/internal/tui"
)

// errStartupAbort stops the process with exit 0 (fork declined, or missing cwd cancelled).
var errStartupAbort = errors.New("aborted")

// promptMissingSessionCwd asks whether to continue in the current directory.
// Tests replace it.
var promptMissingSessionCwd = func(in io.Reader, out io.Writer, issue session.CwdIssue) (bool, error) {
	fmt.Fprintln(out, session.FormatMissingCwdPrompt(issue))
	fmt.Fprint(out, "1 Continue\n2 Cancel\n> ")
	line, err := readConsoleLine(in)
	if err != nil && line == "" {
		return false, nil
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "1", "y", "yes", "c", "continue":
		return true, nil
	default:
		return false, nil
	}
}

type startupPick struct {
	sess *session.Manager
	cwd  string
}

func selectStartupSession(in io.Reader, out, errOut io.Writer, f cliFlags, launch, agentDir, sessionDir, mode string) (startupPick, error) {
	pick := startupPick{cwd: launch}
	if err := validateStartupFlags(f); err != nil {
		return pick, err
	}
	if f.fork != "" && f.sessionID != "" {
		_, err := session.FindExactIDAt(launch, agentDir, f.sessionID, sessionDir)
		if err == nil {
			return pick, fmt.Errorf("Session already exists with id '%s'", f.sessionID) //nolint:revive,staticcheck // pi CLI text
		}
		if !errors.Is(err, os.ErrNotExist) {
			return pick, err
		}
	}
	var sess *session.Manager
	var err error
	switch {
	case f.noSession:
		if f.sessionID != "" {
			sess = session.InMemory(launch, f.sessionID)
		}
	case f.fork != "":
		sess, err = startupFromArg(in, out, errOut, launch, agentDir, f.fork, sessionDir, true, f.sessionID)
	case f.sessionPath != "":
		sess, err = startupFromArg(in, out, errOut, launch, agentDir, f.sessionPath, sessionDir, false, "")
	case f.sessionID != "":
		sess, err = session.FindExactIDAt(launch, agentDir, f.sessionID, sessionDir)
		if err != nil {
			fmt.Fprintf(errOut, "Warning: No project session found with id '%s'; creating a new session with that id.\n", f.sessionID)
			sess = session.NewWithID(launch, agentDir, f.sessionID, sessionDir)
			err = nil
		}
	case f.continueSession:
		sess, err = session.ContinueRecentAt(launch, agentDir, sessionDir)
		if err != nil {
			err = fmt.Errorf("continue session: %w", err)
		}
	case f.resume:
		if !tui.ShouldOpenResumePicker(mode, f.resume, f.sessionID, f.sessionPath, f.fork, f.noSession) {
			sess, err = session.ContinueRecentAt(launch, agentDir, sessionDir)
			if err != nil {
				err = fmt.Errorf("resume session: %w", err)
			}
		}
	default:
		sess = session.NewAt(launch, agentDir, sessionDir)
	}
	if err != nil {
		return pick, err
	}
	sess, cwd, err := placeStartupCwd(in, out, sess, launch, mode)
	if err != nil {
		return pick, err
	}
	if f.name != "" && sess != nil {
		sess.SetName(f.name)
	}
	if sess != nil {
		if w := sess.LoadWarningText(); w != "" {
			fmt.Fprintf(errOut, "%s\n", w)
		}
	}
	pick.sess = sess
	pick.cwd = cwd
	return pick, nil
}

func validateStartupFlags(f cliFlags) error {
	if f.fork != "" {
		var conflicts []string
		if f.sessionPath != "" {
			conflicts = append(conflicts, "--session")
		}
		if f.continueSession {
			conflicts = append(conflicts, "--continue")
		}
		if f.resume {
			conflicts = append(conflicts, "--resume")
		}
		if f.noSession {
			conflicts = append(conflicts, "--no-session")
		}
		if len(conflicts) > 0 {
			return fmt.Errorf("--fork cannot be combined with %s", strings.Join(conflicts, ", "))
		}
	}
	if f.sessionID != "" {
		var conflicts []string
		if f.sessionPath != "" {
			conflicts = append(conflicts, "--session")
		}
		if f.continueSession {
			conflicts = append(conflicts, "--continue")
		}
		if f.resume {
			conflicts = append(conflicts, "--resume")
		}
		if len(conflicts) > 0 {
			return fmt.Errorf("--session-id cannot be combined with %s", strings.Join(conflicts, ", "))
		}
		if err := session.ValidateSessionID(f.sessionID); err != nil {
			return err
		}
	}
	return nil
}

// startupFromArg resolves a --session or --fork argument.
// mustFork copies the match into launch. --session opens a local path or id,
// and asks before forking a session that lives in another project.
// forkID is the new session id when mustFork is set; otherwise it is ignored.
func startupFromArg(in io.Reader, out, errOut io.Writer, launch, agentDir, arg, sessionDir string, mustFork bool, forkID string) (*session.Manager, error) {
	resolved, err := session.ResolveArg(launch, agentDir, arg, sessionDir)
	if err != nil {
		return nil, err
	}
	switch resolved.Kind {
	case session.ResolveMissing:
		return nil, fmt.Errorf("No session found matching '%s'", resolved.Arg) //nolint:revive,staticcheck // pi CLI text
	case session.ResolveGlobal:
		if !mustFork {
			fmt.Fprintf(out, "Session found in different project: %s\n", resolved.Cwd)
			ok, err := promptYesNo(in, out, "Fork this session into current directory?")
			if err != nil {
				return nil, err
			}
			if !ok {
				fmt.Fprintln(out, "Aborted.")
				return nil, errStartupAbort
			}
		}
		return forkSessionFile(errOut, resolved.Path, launch, agentDir, forkID)
	default:
		if mustFork {
			return forkSessionFile(errOut, resolved.Path, launch, agentDir, forkID)
		}
		opened, err := session.Open(resolved.Path)
		if err != nil {
			return nil, fmt.Errorf("open session: %w", err)
		}
		return opened, nil
	}
}

func forkSessionFile(errOut io.Writer, path, cwd, agentDir, id string) (*session.Manager, error) {
	src, err := session.Open(path)
	if err != nil {
		return nil, fmt.Errorf("fork: %w", err)
	}
	if w := src.LoadWarningText(); w != "" {
		fmt.Fprintf(errOut, "%s\n", w)
	}
	child, err := src.ForkWithID(cwd, agentDir, id)
	if err != nil {
		return nil, fmt.Errorf("fork session: %w", err)
	}
	return child, nil
}

func placeStartupCwd(in io.Reader, out io.Writer, sess *session.Manager, launch, mode string) (*session.Manager, string, error) {
	cwd := launch
	if sess == nil || !sess.Persisting() {
		return sess, cwd, nil
	}
	stored := strings.TrimSpace(sess.Header().Cwd)
	if stored != "" {
		cwd = stored
	}
	issue, missing := session.MissingCwd(stored, sess.File(), launch)
	if !missing {
		return sess, cwd, nil
	}
	if mode != "interactive" {
		return nil, "", issue
	}
	cont, err := promptMissingSessionCwd(in, out, issue)
	if err != nil {
		return nil, "", err
	}
	if !cont {
		return nil, "", errStartupAbort
	}
	sess.SetRuntimeCwd(launch)
	return sess, launch, nil
}

func promptYesNo(in io.Reader, out io.Writer, message string) (bool, error) {
	fmt.Fprintf(out, "%s [y/N] ", message)
	line, err := readConsoleLine(in)
	if err != nil && line == "" {
		return false, nil
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	return answer == "y" || answer == "yes", nil
}

func readConsoleLine(r io.Reader) (string, error) {
	if r == nil {
		return "", io.EOF
	}
	var buf []byte
	var b [1]byte
	for {
		n, err := r.Read(b[:])
		if n == 1 {
			if b[0] == '\n' {
				return string(buf), nil
			}
			if b[0] != '\r' {
				buf = append(buf, b[0])
			}
		}
		if n == 0 && err == nil {
			return string(buf), io.EOF
		}
		if err != nil {
			return string(buf), err
		}
	}
}

func absFromLaunch(launch string, paths []string) []string {
	if len(paths) == 0 {
		return paths
	}
	out := make([]string, len(paths))
	for i, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" || filepath.IsAbs(p) || pkgmgr.IsBuiltinPath(p) || pkgmgr.IsCLIPackageSource(p) {
			out[i] = p
			continue
		}
		if launch == "" {
			out[i] = p
			continue
		}
		out[i] = filepath.Join(launch, p)
	}
	return out
}
