package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/version"
)

func TestRunSelfUpdateInstallsRelease(t *testing.T) {
	bin := []byte("#!/bin/sh\necho pigo-new\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "pigo", Mode: 0755, Size: int64(len(bin))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(bin); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	archive := buf.Bytes()

	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		name := "pigo_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v9.9.9",
			"assets": []map[string]string{
				{"name": name, "browser_download_url": "http://" + r.Host + "/asset"},
				{"name": "checksums.txt", "browser_download_url": "http://" + r.Host + "/checksums"},
			},
		})
	})
	mux.HandleFunc("/asset", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, _ *http.Request) {
		sum := sha256.Sum256(archive)
		name := "pigo_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
		fmt.Fprintf(w, "%x  %s\n", sum, name)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	oldAPI, oldHTTP := selfUpdateAPI, selfUpdateHTTP
	selfUpdateAPI = srv.URL + "/releases/latest"
	selfUpdateHTTP = srv.Client()
	t.Cleanup(func() {
		selfUpdateAPI, selfUpdateHTTP = oldAPI, oldHTTP
	})

	dest := filepath.Join(t.TempDir(), "pigo")
	if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runSelfUpdate(context.Background(), dest, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bin) {
		t.Fatalf("dest = %q", got)
	}
}

func TestRunSelfUpdateMissingRelease(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "not found")
	}))
	t.Cleanup(srv.Close)
	oldAPI, oldHTTP := selfUpdateAPI, selfUpdateHTTP
	selfUpdateAPI = srv.URL
	selfUpdateHTTP = srv.Client()
	t.Cleanup(func() {
		selfUpdateAPI, selfUpdateHTTP = oldAPI, oldHTTP
	})
	err := runSelfUpdate(context.Background(), filepath.Join(t.TempDir(), "pigo"), true)
	if err == nil || !strings.Contains(err.Error(), "self-update") {
		t.Fatalf("err=%v", err)
	}
}

func TestRunSelfUpdateRejectsChecksumMismatch(t *testing.T) {
	archive := []byte("not-a-real-archive")
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		name := "pigo_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v9.9.9",
			"assets": []map[string]string{
				{"name": name, "browser_download_url": "http://" + r.Host + "/asset"},
				{"name": "checksums.txt", "browser_download_url": "http://" + r.Host + "/checksums"},
			},
		})
	})
	mux.HandleFunc("/asset", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte("other")), "pigo_9.9.9_"+runtime.GOOS+"_"+runtime.GOARCH+".tar.gz")
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oldAPI, oldHTTP := selfUpdateAPI, selfUpdateHTTP
	selfUpdateAPI = srv.URL + "/releases/latest"
	selfUpdateHTTP = srv.Client()
	t.Cleanup(func() {
		selfUpdateAPI, selfUpdateHTTP = oldAPI, oldHTTP
	})
	dir := t.TempDir()
	dest := filepath.Join(dir, "pigo")
	if err := os.WriteFile(dest, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(dir, "docs", "stale.md")
	if err := os.WriteFile(stale, []byte("stay"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runSelfUpdate(context.Background(), dest, true)
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") {
		t.Fatalf("err=%v", err)
	}
	got, readErr := os.ReadFile(dest)
	if readErr != nil || string(got) != "old" {
		t.Fatalf("binary = %q err=%v", got, readErr)
	}
	left, readErr := os.ReadFile(stale)
	if readErr != nil || string(left) != "stay" {
		t.Fatalf("docs changed on checksum failure: %q err=%v", left, readErr)
	}
}

func TestRunSelfUpdateReplacesDocsBesideBinary(t *testing.T) {
	bin := []byte("#!/bin/sh\necho pigo-new\n")
	archive := tarGzArchive(t, map[string][]byte{
		"pigo":                bin,
		"README.md":           []byte("# pigo\n"),
		"CHANGELOG.md":        []byte("# changes\n"),
		"docs/environment.md": []byte("env\n"),
		"docs/nested/note.md": []byte("note\n"),
		"examples/README.md":  []byte("samples\n"),
		"LICENSE":             []byte("nope\n"),
	})

	realDir := t.TempDir()
	realBin := filepath.Join(realDir, "pigo")
	if err := os.WriteFile(realBin, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(realDir, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "docs", "stale.md"), []byte("old-doc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realDir, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	linkDir := t.TempDir()
	link := filepath.Join(linkDir, "pigo")
	if err := os.Symlink(realBin, link); err != nil {
		t.Fatal(err)
	}
	serveSelfUpdate(t, archive)

	if err := runSelfUpdate(context.Background(), link, true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(realBin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, bin) {
		t.Fatalf("resolved binary = %q", got)
	}
	if target, err := os.Readlink(link); err != nil || target != realBin {
		t.Fatalf("symlink = %q err=%v", target, err)
	}
	assertFile(t, filepath.Join(realDir, "README.md"), "# pigo\n")
	assertFile(t, filepath.Join(realDir, "CHANGELOG.md"), "# changes\n")
	assertFile(t, filepath.Join(realDir, "docs", "environment.md"), "env\n")
	assertFile(t, filepath.Join(realDir, "docs", "nested", "note.md"), "note\n")
	assertFile(t, filepath.Join(realDir, "examples", "README.md"), "samples\n")
	if _, err := os.Stat(filepath.Join(realDir, "docs", "stale.md")); !os.IsNotExist(err) {
		t.Fatalf("stale docs file still present: %v", err)
	}
	assertFile(t, filepath.Join(realDir, "keep.txt"), "keep")
	if _, err := os.Stat(filepath.Join(realDir, "LICENSE")); !os.IsNotExist(err) {
		t.Fatalf("unrelated archive file was installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(linkDir, "README.md")); !os.IsNotExist(err) {
		t.Fatalf("docs written beside the symlink: %v", err)
	}
}

func TestExtractSelfUpdateRejectsTraversal(t *testing.T) {
	bin := []byte("bin")
	for _, name := range []string{"../README.md", `docs\..\..\outside.md`, "/etc/passwd", "docs/../../outside.md"} {
		archive := tarGzArchive(t, map[string][]byte{
			"pigo": bin,
			name:   []byte("nope"),
		})
		_, _, err := extractSelfUpdate(archive, false)
		if err == nil || !strings.Contains(err.Error(), "escapes") && !strings.Contains(err.Error(), "absolute") {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
	zipArchive := zipArchiveBytes(t, map[string][]byte{
		"pigo.exe":            bin,
		"docs/environment.md": []byte("env\n"),
		"../README.md":        []byte("nope"),
	})
	_, _, err := extractSelfUpdate(zipArchive, true)
	if err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatalf("zip err=%v", err)
	}
}

func TestExtractSelfUpdateZipReadsDocs(t *testing.T) {
	raw := zipArchiveBytes(t, map[string][]byte{
		"pigo.exe":           []byte("bin"),
		"README.md":          []byte("readme"),
		"examples/skills.md": []byte("skill"),
	})
	bin, shipped, err := extractSelfUpdate(raw, true)
	if err != nil {
		t.Fatal(err)
	}
	if string(bin) != "bin" {
		t.Fatalf("bin=%q", bin)
	}
	if string(shipped["README.md"]) != "readme" || string(shipped["examples/skills.md"]) != "skill" {
		t.Fatalf("shipped=%v", shipped)
	}
}

func TestResolveSelfUpdateArgvPrefersEnv(t *testing.T) {
	got := resolveSelfUpdateArgv("  nub   upgrade {installSpec} ", []string{"mise", "upgrade"})
	if strings.Join(got, " ") != "nub upgrade {installSpec}" {
		t.Fatalf("argv=%v", got)
	}
}

func TestResolveSelfUpdateArgvFallsBackToSetting(t *testing.T) {
	got := resolveSelfUpdateArgv(" ", []string{"mise", "upgrade", "pigo@{version}"})
	if strings.Join(got, " ") != "mise upgrade pigo@{version}" {
		t.Fatalf("argv=%v", got)
	}
	if resolveSelfUpdateArgv("", nil) != nil {
		t.Fatal("empty config should keep the built-in updater")
	}
}

func TestFillSelfUpdatePlaceholders(t *testing.T) {
	got := fillSelfUpdatePlaceholders(
		[]string{"wrapper", "install", "{installSpec}", "--name={packageName}", "--version", "{version}", "{unknown}"},
		"1.2.3",
	)
	want := []string{"wrapper", "install", "pigo@1.2.3", "--name=pigo", "--version", "1.2.3", "{unknown}"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestConfiguredSelfUpdateRunsFakeCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake command scripts use sh")
	}
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	t.Setenv(selfUpdateCommandEnv, "")
	record := filepath.Join(t.TempDir(), "args")
	cmd := writeFakeSelfUpdateCmd(t, record, 0)
	writeSelfUpdateSetting(t, agent, cmd, "{installSpec}", "--name={packageName}", "--version", "{version}", "{unknown}")
	serveLatestTag(t, "v9.9.9")
	putFakePigoOnPath(t, "9.9.9")

	if err := runPigoSelfUpdate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "pigo@9.9.9 --name=pigo --version 9.9.9 {unknown}" {
		t.Fatalf("args=%q", got)
	}
}

func TestConfiguredSelfUpdatePrefersEnvOverSetting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake command scripts use sh")
	}
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	record := filepath.Join(t.TempDir(), "args")
	settingRecord := filepath.Join(t.TempDir(), "setting")
	settingCmd := writeFakeSelfUpdateCmd(t, settingRecord, 0)
	writeSelfUpdateSetting(t, agent, settingCmd, "from-setting")
	envCmd := writeFakeSelfUpdateCmd(t, record, 0)
	t.Setenv(selfUpdateCommandEnv, envCmd+" from-env {version}")
	serveLatestTag(t, "v9.9.9")
	putFakePigoOnPath(t, "9.9.9")

	if err := runPigoSelfUpdate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "from-env 9.9.9" {
		t.Fatalf("args=%q", got)
	}
	if _, err := os.Stat(settingRecord); !os.IsNotExist(err) {
		t.Fatal("setting command ran")
	}
}

func TestConfiguredSelfUpdateCommandFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake command scripts use sh")
	}
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	record := filepath.Join(t.TempDir(), "args")
	cmd := writeFakeSelfUpdateCmd(t, record, 7)
	t.Setenv(selfUpdateCommandEnv, cmd+" {version}")
	serveLatestTag(t, "v9.9.9")

	err := runPigoSelfUpdate(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "exit status 7") {
		t.Fatalf("err=%v", err)
	}
}

func TestConfiguredSelfUpdateSkipsWhenCurrent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake command scripts use sh")
	}
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	record := filepath.Join(t.TempDir(), "args")
	cmd := writeFakeSelfUpdateCmd(t, record, 0)
	t.Setenv(selfUpdateCommandEnv, cmd+" {version}")
	serveLatestTag(t, "v"+version.Version)
	putFakePigoOnPath(t, version.Version)

	if err := runPigoSelfUpdate(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("command ran while current: %v", err)
	}
	if err := runPigoSelfUpdate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); err != nil {
		t.Fatal("force should run the command")
	}
}

func TestUnconfiguredSelfUpdateKeepsGitHubPath(t *testing.T) {
	t.Setenv("PIGO_CODING_AGENT_DIR", t.TempDir())
	t.Setenv(selfUpdateCommandEnv, "")
	serveLatestTag(t, "v9.9.9")
	err := runPigoSelfUpdate(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "no asset") {
		t.Fatalf("err=%v", err)
	}
}

func TestUpdateIgnoresProjectSelfUpdateCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake command scripts use sh")
	}
	agent := t.TempDir()
	cwd := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	t.Setenv(selfUpdateCommandEnv, "")
	t.Chdir(cwd)
	record := filepath.Join(t.TempDir(), "args")
	globalCmd := writeFakeSelfUpdateCmd(t, record, 0)
	writeSelfUpdateSetting(t, agent, globalCmd, "from-global")
	if err := os.MkdirAll(filepath.Join(cwd, ".pigo"), 0o755); err != nil {
		t.Fatal(err)
	}
	projectCmd := writeFakeSelfUpdateCmd(t, filepath.Join(t.TempDir(), "project"), 0)
	body := fmt.Sprintf(`{"selfUpdateCommand":[%q,"from-project"]}`, projectCmd)
	if err := os.WriteFile(filepath.Join(cwd, ".pigo", "settings.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	serveLatestTag(t, "v9.9.9")
	putFakePigoOnPath(t, "9.9.9")

	root := newRootCmd()
	root.SetArgs([]string{"update", "--force"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "from-global" {
		t.Fatalf("args=%q", got)
	}
}

func TestUpdateExtensionsDoesNotRunSelfUpdateCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake command scripts use sh")
	}
	agent := t.TempDir()
	t.Setenv("PIGO_CODING_AGENT_DIR", agent)
	record := filepath.Join(t.TempDir(), "args")
	cmd := writeFakeSelfUpdateCmd(t, record, 0)
	t.Setenv(selfUpdateCommandEnv, cmd+" {version}")
	serveLatestTag(t, "v9.9.9")

	root := newRootCmd()
	root.SetArgs([]string{"update", "--extensions"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(record); !os.IsNotExist(err) {
		t.Fatalf("extension update ran self-update command: %v", err)
	}
}

func serveLatestTag(t *testing.T, tag string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"tag_name": tag})
	}))
	t.Cleanup(srv.Close)
	oldAPI, oldHTTP := selfUpdateAPI, selfUpdateHTTP
	selfUpdateAPI = srv.URL
	selfUpdateHTTP = srv.Client()
	t.Cleanup(func() {
		selfUpdateAPI, selfUpdateHTTP = oldAPI, oldHTTP
	})
}

func writeFakeSelfUpdateCmd(t *testing.T, record string, exitCode int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-update")
	body := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" > %q\nexit %d\n", record, exitCode)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeSelfUpdateSetting(t *testing.T, agent string, argv ...string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"selfUpdateCommand": argv})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agent, "settings.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
}

func putFakePigoOnPath(t *testing.T, ver string) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "pigo")
	body := "#!/bin/sh\necho pigo " + ver + "\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func serveSelfUpdate(t *testing.T, archive []byte) {
	t.Helper()
	name := "pigo_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v9.9.9",
			"assets": []map[string]string{
				{"name": name, "browser_download_url": "http://" + r.Host + "/asset"},
				{"name": "checksums.txt", "browser_download_url": "http://" + r.Host + "/checksums"},
			},
		})
	})
	mux.HandleFunc("/asset", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive)
	})
	mux.HandleFunc("/checksums", func(w http.ResponseWriter, _ *http.Request) {
		sum := sha256.Sum256(archive)
		fmt.Fprintf(w, "%x  %s\n", sum, name)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	oldAPI, oldHTTP := selfUpdateAPI, selfUpdateHTTP
	selfUpdateAPI = srv.URL + "/releases/latest"
	selfUpdateHTTP = srv.Client()
	t.Cleanup(func() {
		selfUpdateAPI, selfUpdateHTTP = oldAPI, oldHTTP
	})
}

func tarGzArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		mode := int64(0o644)
		if name == "pigo" || name == "pigo.exe" {
			mode = 0o755
		}
		hdr := &tar.Header{Name: name, Mode: mode, Size: int64(len(body))}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipArchiveBytes(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func assertFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Fatalf("%s = %q", path, got)
	}
}
