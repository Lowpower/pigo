package tools

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolvePath(t *testing.T) {
	if got := resolvePath("", ""); got != "." {
		t.Fatalf("empty = %q", got)
	}
	if got := resolvePath("/tmp/work", ""); got != "/tmp/work" {
		t.Fatalf("cwd fallback = %q", got)
	}
	if got := resolvePath("/tmp/work", "rel.txt"); got != filepath.Join("/tmp/work", "rel.txt") {
		t.Fatalf("join = %q", got)
	}
	abs := "/abs/file"
	if runtime.GOOS == "windows" {
		abs = `C:\abs\file`
	}
	if got := resolvePath("/tmp/work", abs); got != abs {
		t.Fatalf("abs = %q", got)
	}
}

func setTestHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

func TestResolvePathExpandsHomeStripsAtAndSpaces(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	cwd := t.TempDir()

	if got := resolvePath(cwd, "~/x.txt"); got != filepath.Join(home, "x.txt") {
		t.Fatalf("tilde = %q", got)
	}
	if got := resolvePath(cwd, "~"); got != home {
		t.Fatalf("bare tilde = %q", got)
	}
	if got := resolvePath(cwd, "@note.txt"); got != filepath.Join(cwd, "note.txt") {
		t.Fatalf("at = %q", got)
	}
	if got := resolvePath(cwd, "@~/x.txt"); got != filepath.Join(home, "x.txt") {
		t.Fatalf("at tilde = %q", got)
	}
	if got := resolvePath(cwd, "@@x"); got != filepath.Join(cwd, "@x") {
		t.Fatalf("double at = %q", got)
	}
	if got := resolvePath(cwd, "~draft.md"); got != filepath.Join(cwd, "~draft.md") {
		t.Fatalf("tilde name = %q", got)
	}
	if got := resolvePath(cwd, "@~draft.md"); got != filepath.Join(cwd, "~draft.md") {
		t.Fatalf("at tilde name = %q", got)
	}
	if got := resolvePath(cwd, "@"); got != cwd {
		t.Fatalf("bare at = %q", got)
	}
	for _, r := range []rune{'\u00A0', '\u2000', '\u200A', '\u202F', '\u205F', '\u3000'} {
		in := "my" + string(r) + "file.txt"
		if got := resolvePath(cwd, in); got != filepath.Join(cwd, "my file.txt") {
			t.Fatalf("space %U = %q", r, got)
		}
	}
	if runtime.GOOS == "windows" {
		if got := resolvePath(cwd, `~\x.txt`); got != filepath.Join(home, "x.txt") {
			t.Fatalf("win tilde = %q", got)
		}
	} else if got := resolvePath(cwd, `~\x.txt`); got != filepath.Join(cwd, `~\x.txt`) {
		t.Fatalf("unix backslash tilde = %q", got)
	}
}

func TestFileToolsAcceptHomeAtAndUnicodeSpace(t *testing.T) {
	home := t.TempDir()
	setTestHome(t, home)
	cwd := t.TempDir()
	reg := NewBuiltins(Options{Cwd: cwd})

	out, isErr := reg.Execute(t.Context(), "write", map[string]any{
		"path":    "~/probe.txt",
		"content": "home\n",
	})
	if isErr {
		t.Fatalf("write home: %s", out)
	}
	data, err := os.ReadFile(filepath.Join(home, "probe.txt"))
	if err != nil || string(data) != "home\n" {
		t.Fatalf("home file = %q err=%v", data, err)
	}

	mustWrite(t, filepath.Join(cwd, "note.txt"), "alpha\n")
	out, isErr = reg.Execute(t.Context(), "edit", map[string]any{
		"path":    "@note.txt",
		"oldText": "alpha",
		"newText": "beta",
	})
	if isErr {
		t.Fatalf("edit at: %s", out)
	}
	data, err = os.ReadFile(filepath.Join(cwd, "note.txt"))
	if err != nil || string(data) != "beta\n" {
		t.Fatalf("edited = %q err=%v", data, err)
	}

	mustWrite(t, filepath.Join(cwd, "my file.txt"), "spaced\n")
	out, isErr = reg.Execute(t.Context(), "read", map[string]any{"path": "my\u00A0file.txt"})
	if isErr || out != "spaced\n" {
		t.Fatalf("read nbsp = %q isErr=%v", out, isErr)
	}

	sub := filepath.Join(cwd, "my dir")
	mustWrite(t, filepath.Join(sub, "listed.txt"), "x\n")
	out, isErr = reg.Execute(t.Context(), "ls", map[string]any{"path": "my\u00A0dir"})
	if isErr || !strings.Contains(out, "listed.txt") {
		t.Fatalf("ls nbsp = %q isErr=%v", out, isErr)
	}
}

func TestReadTriesMacOSNameVariants(t *testing.T) {
	dir := t.TempDir()
	fs := &fakeRunner{Cwd: dir}
	put := func(name, body string) {
		t.Helper()
		fs.putFile(filepath.Join(dir, name), []byte(body))
	}
	readName := func(name string) (string, bool) {
		t.Helper()
		return run(t, readTool{cwd: dir, fs: fs}, map[string]any{"path": name})
	}

	put("Screenshot 2024-01-01 at 10.00.00\u202FAM.png", "mac-am\n")
	out, isErr := readName("Screenshot 2024-01-01 at 10.00.00 AM.png")
	if isErr || out != "mac-am\n" {
		t.Fatalf("AM = %q isErr=%v", out, isErr)
	}
	put("Screenshot 2024-01-01 at 10.00.00\u202Fam.png", "mac-am-lower\n")
	out, isErr = readName("Screenshot 2024-01-01 at 10.00.00 am.png")
	if isErr || out != "mac-am-lower\n" {
		t.Fatalf("am = %q isErr=%v", out, isErr)
	}

	put("file\u0065\u0301.txt", "nfd\n")
	out, isErr = readName("file\u00e9.txt")
	if isErr || out != "nfd\n" {
		t.Fatalf("nfd = %q isErr=%v", out, isErr)
	}

	put("Capture d\u2019cran.txt", "curly\n")
	out, isErr = readName("Capture d'cran.txt")
	if isErr || out != "curly\n" {
		t.Fatalf("curly = %q isErr=%v", out, isErr)
	}

	put("Capture d\u2019e\u0301cran.txt", "nfd-curly\n")
	out, isErr = readName("Capture d'\u00e9cran.txt")
	if isErr || out != "nfd-curly\n" {
		t.Fatalf("nfd curly = %q isErr=%v", out, isErr)
	}

	put("Screenshot 2024-01-01 at 10.00.00 AM.png", "exact\n")
	put("Screenshot 2024-01-01 at 10.00.00\u202FAM.png", "mac-am\n")
	out, isErr = readName("Screenshot 2024-01-01 at 10.00.00 AM.png")
	if isErr || out != "exact\n" {
		t.Fatalf("prefer exact = %q isErr=%v", out, isErr)
	}
}

func TestCwdResolvesRelativeToolPaths(t *testing.T) {
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "note.txt"), "hello cwd\n")
	reg := NewBuiltins(Options{Cwd: dir})
	out, isErr := reg.Execute(t.Context(), "read", map[string]any{"path": "note.txt"})
	if isErr || out != "hello cwd\n" {
		t.Fatalf("read relative = %q isErr=%v", out, isErr)
	}
	out, isErr = reg.Execute(t.Context(), "ls", map[string]any{})
	if isErr || !strings.Contains(out, "note.txt") {
		t.Fatalf("ls cwd = %q isErr=%v", out, isErr)
	}
}

func TestBashInjectsExtraEnvAndCwd(t *testing.T) {
	dir := t.TempDir()
	tool := bashTool{cwd: dir, env: map[string]string{"PIGO_SESSION_ID": "sess-1", "AI_AGENT": "pigo"}}
	out, isErr := tool.Execute(t.Context(), map[string]any{
		"command": "printf '%s %s %s' \"$PIGO_SESSION_ID\" \"$AI_AGENT\" \"$(basename \"$PWD\")\"",
	})
	if isErr {
		t.Fatalf("bash error: %s", out)
	}
	if !strings.Contains(out, "sess-1") || !strings.Contains(out, "pigo") || !strings.Contains(out, filepath.Base(dir)) {
		t.Fatalf("env/cwd = %q", out)
	}
}

func TestEditAcceptsLegacyAndSingleObject(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")
	mustWrite(t, file, "alpha beta\n")
	out, isErr := run(t, editTool{}, map[string]any{
		"path":    file,
		"oldText": "alpha",
		"newText": "ALPHA",
	})
	if isErr || !strings.Contains(out, "Successfully replaced 1 block") {
		t.Fatalf("legacy edit = %q isErr=%v", out, isErr)
	}
	mustWrite(t, file, "alpha beta\n")
	out, isErr = run(t, editTool{}, map[string]any{
		"path":  file,
		"edits": map[string]any{"oldText": "beta", "newText": "BETA"},
	})
	if isErr {
		t.Fatalf("single object edit = %q", out)
	}
	data, _ := os.ReadFile(file)
	if string(data) != "alpha BETA\n" {
		t.Fatalf("file = %q", data)
	}
	mustWrite(t, file, "one two\n")
	out, isErr = run(t, editTool{}, map[string]any{
		"path":  file,
		"edits": `[{"oldText":"one","newText":"ONE"}]`,
	})
	if isErr {
		t.Fatalf("json-string edits = %q", out)
	}
}

func TestConstrainedSamplingOnBuiltins(t *testing.T) {
	reg := Default()
	want := map[string]bool{"read": true, "bash": true, "edit": true, "write": true, "grep": false, "find": false, "ls": false}
	for _, tl := range reg.AITools() {
		expect := want[tl.Name]
		got := tl.ConstrainedSampling != nil
		if got != expect {
			t.Errorf("%s constrained = %v want %v", tl.Name, got, expect)
		}
		if got && (tl.ConstrainedSampling.Type != "json_schema" || tl.ConstrainedSampling.Strict != "prefer") {
			t.Errorf("%s sampling = %+v", tl.Name, tl.ConstrainedSampling)
		}
	}
}
