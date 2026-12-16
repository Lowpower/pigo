package session

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
)

func TestWriteShareJSONLAddsShareEntry(t *testing.T) {
	dir := t.TempDir()
	m := New(t.TempDir(), dir)
	_, _ = m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	_, _ = m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "yo"})
	path := dir + "/session.jsonl"
	err := WriteShareJSONL(m, path, "sys", []ai.Tool{{Name: "bash", Description: "run", Parameters: map[string]any{"type": "object"}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) < 4 {
		t.Fatalf("lines=%d %s", len(lines), b)
	}
	var last map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if last["type"] != "custom" || last["customType"] != "pigo.share" {
		t.Fatalf("last=%v", last)
	}
	data, _ := last["data"].(map[string]any)
	if data["systemPrompt"] != "sys" {
		t.Fatalf("data=%v", data)
	}
}

func TestWriteShareJSONLOmitsOtherBranches(t *testing.T) {
	dir := t.TempDir()
	m := New(t.TempDir(), dir)
	user, err := m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	if err != nil {
		t.Fatal(err)
	}
	side, err := m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "side"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Branch(user.ID); err != nil {
		t.Fatal(err)
	}
	current, err := m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "current"})
	if err != nil {
		t.Fatal(err)
	}
	path := dir + "/session.jsonl"
	if err := WriteShareJSONL(m, path, "sys", nil); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	if strings.Contains(text, side.ID) {
		t.Fatalf("share includes other branch %s\n%s", side.ID, text)
	}
	if !strings.Contains(text, current.ID) {
		t.Fatalf("share missing current branch\n%s", text)
	}
	lines := strings.Split(strings.TrimSpace(text), "\n")
	var last map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &last); err != nil {
		t.Fatal(err)
	}
	if last["customType"] != "pigo.share" || last["parentId"] != current.ID {
		t.Fatalf("last=%v", last)
	}
}

func TestRedactSecretsStripsKeys(t *testing.T) {
	in := []byte(`{"text":"sk-ant-api03-abcdefghijklmnop","hdr":"Bearer abcdefghijklmnop","apiKey":"secret-value-here"}`)
	got := string(redactSecrets(in))
	if strings.Contains(got, "sk-ant") || strings.Contains(got, "abcdefghijklmnop") || strings.Contains(got, "secret-value-here") {
		t.Fatalf("not redacted: %s", got)
	}
}

func TestShareViewerURLEnvOverride(t *testing.T) {
	t.Setenv("PIGO_SHARE_VIEWER_URL", "https://example.test/s/")
	got := ShareViewerURL("abc123")
	if got != "https://example.test/s/#abc123" {
		t.Fatalf("got %q", got)
	}
}

func TestShareFallsBackToGist(t *testing.T) {
	dir := t.TempDir()
	m := New(t.TempDir(), dir)
	_, _ = m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
	_, _ = m.AppendMessage("assistant", map[string]any{"role": "assistant", "content": "yo"})

	origRadius, origLook, origAuth, origGist := shareRadius, shareLookPath, shareGHAuthStatus, shareGistCreate
	t.Cleanup(func() {
		shareRadius, shareLookPath, shareGHAuthStatus, shareGistCreate = origRadius, origLook, origAuth, origGist
	})
	shareRadius = func(string, string) (string, bool, error) { return "", false, nil }
	shareLookPath = func(string) (string, error) { return "/bin/gh", nil }
	shareGHAuthStatus = func() error { return nil }
	shareGistCreate = func(string) (string, error) { return "https://gist.github.com/u/deadbeef", nil }

	res, err := Share(ShareOptions{Session: m, ThemeName: "dark", AgentDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.ViewerURL != "https://gist.github.com/u/deadbeef" {
		t.Fatalf("viewer=%q", res.ViewerURL)
	}
	if !strings.Contains(res.String(), "Gist:") {
		t.Fatalf("status=%q", res.String())
	}
}

func TestShareRequiresGH(t *testing.T) {
	tests := []struct {
		name     string
		lookPath func(string) (string, error)
		auth     func() error
		check    func(error) bool
	}{
		{"gh missing", func(string) (string, error) { return "", errors.New("not found") }, nil,
			func(err error) bool { return strings.Contains(err.Error(), "gh") }},
		{"gh not authenticated", func(string) (string, error) { return "/bin/gh", nil }, func() error { return errors.New(errGHAuth) },
			func(err error) bool { return err.Error() == errGHAuth }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			m := New(t.TempDir(), dir)
			origRadius, origLook, origAuth := shareRadius, shareLookPath, shareGHAuthStatus
			t.Cleanup(func() { shareRadius, shareLookPath, shareGHAuthStatus = origRadius, origLook, origAuth })
			shareRadius = func(string, string) (string, bool, error) { return "", false, nil }
			shareLookPath = tt.lookPath
			if tt.auth != nil {
				shareGHAuthStatus = tt.auth
			}
			_, err := Share(ShareOptions{Session: m, AgentDir: dir})
			if err == nil || !tt.check(err) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestSharePrefersRadius(t *testing.T) {
	dir := t.TempDir()
	m := New(t.TempDir(), dir)
	orig := shareRadius
	t.Cleanup(func() { shareRadius = orig })
	shareRadius = func(string, string) (string, bool, error) {
		return "https://radius.example/a/1", true, nil
	}
	res, err := Share(ShareOptions{Session: m, AgentDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if res.RadiusURL != "https://radius.example/a/1" {
		t.Fatalf("%+v", res)
	}
}

func TestShareDestinationBranches(t *testing.T) {
	const loginErr = "Radius authentication is not configured. Run '/login radius' first."
	tests := []struct {
		name      string
		dest      string
		radiusURL string
		radiusOK  bool
		radiusErr error
		wantURL   string
		wantGist  bool
		wantRad   bool
		wantErr   string
	}{
		{name: "auto radius", dest: "auto", radiusURL: "https://radius.example/a/1", radiusOK: true, wantURL: "https://radius.example/a/1", wantRad: true},
		{name: "auto gist", dest: "auto", wantGist: true, wantRad: true},
		{name: "unset is auto gist", wantGist: true, wantRad: true},
		{name: "gist skips radius", dest: "gist", radiusURL: "https://radius.example/a/1", radiusOK: true, wantGist: true},
		{name: "radius missing auth", dest: "radius", wantRad: true, wantErr: loginErr},
		{name: "radius success", dest: "radius", radiusURL: "https://radius.example/a/2", radiusOK: true, wantURL: "https://radius.example/a/2", wantRad: true},
		{name: "auto upload error", dest: "auto", radiusOK: true, radiusErr: errors.New("Failed to upload Radius artifact: 500"), wantRad: true, wantErr: "Failed to upload Radius artifact"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			m := New(t.TempDir(), dir)
			_, _ = m.AppendMessage("user", map[string]any{"role": "user", "content": "hi"})
			var radiusCalls, gistCalls int
			origRadius, origLook, origAuth, origGist := shareRadius, shareLookPath, shareGHAuthStatus, shareGistCreate
			t.Cleanup(func() {
				shareRadius, shareLookPath, shareGHAuthStatus, shareGistCreate = origRadius, origLook, origAuth, origGist
			})
			shareRadius = func(string, string) (string, bool, error) {
				radiusCalls++
				return tt.radiusURL, tt.radiusOK, tt.radiusErr
			}
			shareLookPath = func(string) (string, error) { return "/bin/gh", nil }
			shareGHAuthStatus = func() error { return nil }
			shareGistCreate = func(string) (string, error) {
				gistCalls++
				return "https://gist.github.com/u/deadbeef", nil
			}
			res, err := Share(ShareOptions{Session: m, AgentDir: dir, Destination: tt.dest})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err=%v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if (radiusCalls > 0) != tt.wantRad {
				t.Fatalf("radius calls=%d", radiusCalls)
			}
			if (gistCalls > 0) != tt.wantGist {
				t.Fatalf("gist calls=%d", gistCalls)
			}
			if tt.wantURL != "" && res.RadiusURL != tt.wantURL {
				t.Fatalf("radius url=%q", res.RadiusURL)
			}
			if tt.wantGist && res.GistURL == "" {
				t.Fatalf("missing gist result %+v", res)
			}
		})
	}
}

func TestTryShareViaRadiusHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/artifacts" {
			t.Errorf("path=%s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("auth=%s", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"artifact":{"canonical_url":"https://radius.example/a"}}`))
	}))
	t.Cleanup(srv.Close)

	origClient, origToken := shareHTTPClient, shareRadiusToken
	t.Cleanup(func() {
		shareHTTPClient = origClient
		shareRadiusToken = origToken
	})
	shareHTTPClient = srv.Client()
	shareRadiusToken = func(string) (string, string, bool) { return "tok", srv.URL, true }

	jsonl := t.TempDir() + "/s.jsonl"
	if err := os.WriteFile(jsonl, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	url, ok, err := tryShareViaRadius(jsonl, t.TempDir())
	if err != nil || !ok {
		t.Fatalf("ok=%v err=%v", ok, err)
	}
	if url != "https://radius.example/a" {
		t.Fatalf("url=%q", url)
	}
}
