package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/version"
)

const (
	selfUpdateRepo        = "Lowpower/pigo"
	selfUpdatePackageName = "pigo"
	selfUpdateCommandEnv  = "PIGO_SELF_UPDATE_COMMAND"
)

var (
	selfUpdateAPI  = "https://api.github.com/repos/" + selfUpdateRepo + "/releases/latest"
	selfUpdateHTTP = http.DefaultClient
)

type githubRelease struct {
	TagName string `json:"tag_name"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func runPigoSelfUpdate(ctx context.Context, force bool) error {
	argv, err := configuredSelfUpdateArgv()
	if err != nil {
		return err
	}
	if len(argv) > 0 {
		return runConfiguredSelfUpdate(ctx, argv, force)
	}
	return runSelfUpdate(ctx, "", force)
}

func configuredSelfUpdateArgv() ([]string, error) {
	cfg, err := config.Load(config.DefaultConfigDir())
	if err != nil {
		return nil, err
	}
	return resolveSelfUpdateArgv(os.Getenv(selfUpdateCommandEnv), cfg.SelfUpdateCommand), nil
}

func resolveSelfUpdateArgv(env string, setting []string) []string {
	if fields := strings.Fields(env); len(fields) > 0 {
		return fields
	}
	if len(setting) > 0 {
		return append([]string(nil), setting...)
	}
	return nil
}

func fillSelfUpdatePlaceholders(argv []string, ver string) []string {
	out := make([]string, len(argv))
	installSpec := selfUpdatePackageName + "@" + ver
	for i, arg := range argv {
		arg = strings.ReplaceAll(arg, "{packageName}", selfUpdatePackageName)
		arg = strings.ReplaceAll(arg, "{version}", ver)
		arg = strings.ReplaceAll(arg, "{installSpec}", installSpec)
		out[i] = arg
	}
	return out
}

func runConfiguredSelfUpdate(ctx context.Context, argv []string, force bool) error {
	rel, _, err := fetchLatestRelease(ctx)
	if err != nil {
		return err
	}
	tag, err := releaseVersion(rel)
	if err != nil {
		return err
	}
	if !force && sameRelease(version.Version, tag) {
		fmt.Fprintf(os.Stderr, "pigo is already at %s\n", tag)
		return nil
	}
	filled := fillSelfUpdatePlaceholders(argv, tag)
	if err := runSelfUpdateCommand(ctx, filled); err != nil {
		return err
	}
	installed := readPigoVersionOnPath()
	if installed == tag {
		fmt.Printf("Updated pigo from %s to %s\n", version.Version, tag)
		return nil
	}
	reported := installed
	if reported == "" {
		reported = "no version"
	}
	fmt.Fprintf(os.Stderr, "Ran %s, but pigo --version reports %s, not %s.\n", strings.Join(filled, " "), reported, tag)
	return nil
}

func runSelfUpdateCommand(ctx context.Context, argv []string) error {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return fmt.Errorf("self-update command is empty")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s: %w", strings.Join(argv, " "), err)
	}
	return nil
}

func readPigoVersionOnPath() string {
	out, err := exec.Command("pigo", "--version").Output()
	if err != nil {
		return ""
	}
	return parsePigoVersion(string(out))
}

func parsePigoVersion(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "pigo ")
	return strings.TrimPrefix(strings.TrimSpace(s), "v")
}

func fetchLatestRelease(ctx context.Context) (githubRelease, *http.Client, error) {
	var rel githubRelease
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, selfUpdateAPI, nil)
	if err != nil {
		return rel, nil, err
	}
	req.Header.Set("accept", "application/vnd.github+json")
	req.Header.Set("user-agent", "pigo")
	client := selfUpdateHTTP
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return rel, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		return rel, nil, fmt.Errorf("pigo cannot self-update this installation: github %d %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if err := json.NewDecoder(resp.Body).Decode(&rel); err != nil {
		return rel, nil, fmt.Errorf("decode release: %w", err)
	}
	return rel, client, nil
}

func releaseVersion(rel githubRelease) (string, error) {
	tag := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if tag == "" {
		return "", fmt.Errorf("pigo cannot self-update this installation: missing release tag")
	}
	return tag, nil
}

func runSelfUpdate(ctx context.Context, dest string, force bool) error {
	if dest == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate pigo binary: %w", err)
		}
		dest = exe
	}
	rel, client, err := fetchLatestRelease(ctx)
	if err != nil {
		return err
	}
	tag, err := releaseVersion(rel)
	if err != nil {
		return err
	}
	if !force && sameRelease(version.Version, tag) {
		fmt.Fprintf(os.Stderr, "pigo is already at %s\n", tag)
		return nil
	}
	asset, url := pickSelfUpdateAsset(rel, tag)
	if url == "" {
		return fmt.Errorf("pigo cannot self-update this installation: no asset for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	sumURL := pickChecksumsURL(rel)
	if sumURL == "" {
		return fmt.Errorf("pigo cannot self-update this installation: release is missing checksums.txt")
	}
	raw, err := downloadSelfUpdateBytes(ctx, client, url)
	if err != nil {
		return err
	}
	sums, err := downloadSelfUpdateBytes(ctx, client, sumURL)
	if err != nil {
		return fmt.Errorf("download checksums: %w", err)
	}
	if err := verifySelfUpdateChecksum(string(sums), asset, raw); err != nil {
		return err
	}
	bin, shipped, err := extractSelfUpdate(raw, strings.HasSuffix(strings.ToLower(asset), ".zip"))
	if err != nil {
		return err
	}
	resolved := dest
	if link, err := filepath.EvalSymlinks(dest); err == nil {
		resolved = link
	}
	if err := installShippedFiles(filepath.Dir(resolved), shipped); err != nil {
		return err
	}
	if err := installSelfUpdateBinary(resolved, bin); err != nil {
		return err
	}
	fmt.Printf("Updated pigo from %s to %s\n", version.Version, tag)
	return nil
}

func sameRelease(current, tag string) bool {
	return strings.TrimPrefix(current, "v") == strings.TrimPrefix(tag, "v")
}

func pickSelfUpdateAsset(rel githubRelease, tag string) (name, url string) {
	wantTar := fmt.Sprintf("pigo_%s_%s_%s.tar.gz", tag, runtime.GOOS, runtime.GOARCH)
	wantZip := fmt.Sprintf("pigo_%s_%s_%s.zip", tag, runtime.GOOS, runtime.GOARCH)
	for _, a := range rel.Assets {
		switch a.Name {
		case wantTar, wantZip:
			return a.Name, a.BrowserDownloadURL
		}
	}
	return "", ""
}

func pickChecksumsURL(rel githubRelease) string {
	for _, a := range rel.Assets {
		if a.Name == "checksums.txt" {
			return a.BrowserDownloadURL
		}
	}
	return ""
}

func downloadSelfUpdateBytes(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("user-agent", "pigo")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download asset: %s", resp.Status)
	}
	return io.ReadAll(resp.Body)
}

func verifySelfUpdateChecksum(sums, asset string, raw []byte) error {
	want := ""
	for _, line := range strings.Split(sums, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[len(fields)-1] == asset {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if want == "" {
		return fmt.Errorf("pigo cannot self-update this installation: checksums.txt has no entry for %s", asset)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("pigo cannot self-update this installation: checksum mismatch for %s", asset)
	}
	return nil
}

func extractSelfUpdate(raw []byte, zipArchive bool) ([]byte, map[string][]byte, error) {
	if zipArchive {
		return extractSelfUpdateZip(raw)
	}
	return extractSelfUpdateTarGz(raw)
}

func extractSelfUpdateTarGz(raw []byte) ([]byte, map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = gz.Close() }()
	tr := tar.NewReader(gz)
	var bin []byte
	shipped := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, nil, err
		}
		rel, err := classifyArchivePath(hdr.Name)
		if err != nil {
			return nil, nil, err
		}
		if rel == "" {
			continue
		}
		regular := hdr.Typeflag == tar.TypeReg || hdr.Typeflag == 0
		if !regular {
			continue
		}
		keepBin := bin == nil && isBinaryPath(rel)
		if !keepBin && !isShippedPath(rel) {
			continue
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, nil, err
		}
		if keepBin {
			bin = data
			continue
		}
		shipped[rel] = data
	}
	if bin == nil {
		return nil, nil, fmt.Errorf("archive missing pigo binary")
	}
	return bin, shipped, nil
}

func extractSelfUpdateZip(raw []byte) ([]byte, map[string][]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return nil, nil, err
	}
	var bin []byte
	shipped := map[string][]byte{}
	for _, f := range zr.File {
		rel, err := classifyArchivePath(f.Name)
		if err != nil {
			return nil, nil, err
		}
		if rel == "" || f.FileInfo().IsDir() {
			continue
		}
		keepBin := bin == nil && isBinaryPath(rel)
		if !keepBin && !isShippedPath(rel) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return nil, nil, err
		}
		if keepBin {
			bin = data
			continue
		}
		shipped[rel] = data
	}
	if bin == nil {
		return nil, nil, fmt.Errorf("archive missing pigo binary")
	}
	return bin, shipped, nil
}

func classifyArchivePath(name string) (string, error) {
	name = strings.ReplaceAll(name, `\`, "/")
	if strings.HasPrefix(name, "/") || (len(name) >= 2 && name[1] == ':') {
		return "", fmt.Errorf("pigo cannot self-update this installation: absolute archive path %q", name)
	}
	trimmed := strings.TrimPrefix(name, "./")
	if trimmed == "" || strings.HasSuffix(trimmed, "/") {
		return "", nil
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("pigo cannot self-update this installation: archive path %q escapes the package directory", name)
		}
	}
	clean := path.Clean(trimmed)
	if clean == "." {
		return "", nil
	}
	return clean, nil
}

func isShippedPath(rel string) bool {
	switch rel {
	case "README.md", "CHANGELOG.md":
		return true
	}
	return strings.HasPrefix(rel, "docs/") || strings.HasPrefix(rel, "examples/")
}

func isBinaryPath(rel string) bool {
	base := path.Base(rel)
	return (base == "pigo" || base == "pigo.exe") && !isShippedPath(rel)
}

func installShippedFiles(dir string, shipped map[string][]byte) error {
	if len(shipped) == 0 {
		return nil
	}
	for _, tree := range []string{"docs", "examples"} {
		if !archiveHasTree(shipped, tree) {
			continue
		}
		if err := replaceArchiveTree(dir, tree, shipped); err != nil {
			return err
		}
	}
	for _, name := range []string{"README.md", "CHANGELOG.md"} {
		data, ok := shipped[name]
		if !ok {
			continue
		}
		if err := installPlainFile(dir, name, data); err != nil {
			return err
		}
	}
	return nil
}

func archiveHasTree(shipped map[string][]byte, tree string) bool {
	prefix := tree + "/"
	for rel := range shipped {
		if strings.HasPrefix(rel, prefix) {
			return true
		}
	}
	return false
}

func replaceArchiveTree(parent, tree string, shipped map[string][]byte) error {
	dest := filepath.Join(parent, tree)
	staging, err := os.MkdirTemp(parent, "."+tree+"-new-*")
	if err != nil {
		return err
	}
	cleanupStaging := true
	defer func() {
		if cleanupStaging {
			_ = os.RemoveAll(staging)
		}
	}()
	prefix := tree + "/"
	for rel, data := range shipped {
		if !strings.HasPrefix(rel, prefix) {
			continue
		}
		out, err := pathWithin(staging, strings.TrimPrefix(rel, prefix))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(out, data, 0o644); err != nil {
			return err
		}
	}
	backup := dest + ".old"
	if err := removeAllNoFollow(backup); err != nil {
		return err
	}
	moved := false
	if _, err := os.Lstat(dest); err == nil {
		if err := os.Rename(dest, backup); err != nil {
			return err
		}
		moved = true
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(staging, dest); err != nil {
		if moved {
			_ = os.Rename(backup, dest)
		}
		return err
	}
	cleanupStaging = false
	if moved {
		return removeAllNoFollow(backup)
	}
	return nil
}

func installPlainFile(dir, name string, data []byte) error {
	dest, err := pathWithin(dir, name)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".pigo-doc-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}

func pathWithin(dir, rel string) (string, error) {
	dest := filepath.Join(dir, filepath.FromSlash(rel))
	back, err := filepath.Rel(dir, dest)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("pigo cannot self-update this installation: refusing to write %s", rel)
	}
	return dest, nil
}

func removeAllNoFollow(target string) error {
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return os.Remove(target)
	}
	return os.RemoveAll(target)
}

func installSelfUpdateBinary(dest string, bin []byte) error {
	dir := filepath.Dir(dest)
	tmp, err := os.CreateTemp(dir, "pigo-update-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(bin); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, dest); err != nil {
		backup := dest + ".old"
		_ = os.Remove(backup)
		if err2 := os.Rename(dest, backup); err2 != nil {
			_ = os.Remove(tmpName)
			return err
		}
		if err2 := os.Rename(tmpName, dest); err2 != nil {
			_ = os.Rename(backup, dest)
			_ = os.Remove(tmpName)
			return err2
		}
		_ = os.Remove(backup)
	}
	return nil
}
