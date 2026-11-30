package tui

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"regexp"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Lowpower/pigo/internal/agent"
	"github.com/Lowpower/pigo/internal/ai"
)

// 1×1 PNG (89 bytes).
const png1x1 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetectImageProtocol(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{name: "unknown", env: map[string]string{}, want: ""},
		{name: "tmux blocks kitty", env: map[string]string{"TMUX": "/tmp/tmux", "KITTY_WINDOW_ID": "1"}, want: ""},
		{name: "term tmux", env: map[string]string{"TERM": "tmux-256color", "TERM_PROGRAM": "iterm.app"}, want: ""},
		{name: "screen", env: map[string]string{"TERM": "screen-256color", "KITTY_WINDOW_ID": "1"}, want: ""},
		{name: "kitty env", env: map[string]string{"KITTY_WINDOW_ID": "1"}, want: protoKitty},
		{name: "kitty program", env: map[string]string{"TERM_PROGRAM": "kitty"}, want: protoKitty},
		{name: "ghostty", env: map[string]string{"TERM_PROGRAM": "ghostty"}, want: protoKitty},
		{name: "ghostty term", env: map[string]string{"TERM": "xterm-ghostty"}, want: protoKitty},
		{name: "wezterm", env: map[string]string{"WEZTERM_PANE": "0"}, want: protoKitty},
		{name: "warp program", env: map[string]string{"TERM_PROGRAM": "WarpTerminal"}, want: protoKitty},
		{name: "warp session", env: map[string]string{"WARP_SESSION_ID": "abc"}, want: protoKitty},
		{name: "iterm session", env: map[string]string{"ITERM_SESSION_ID": "w0t0p0:x"}, want: protoITerm},
		{name: "iterm program", env: map[string]string{"TERM_PROGRAM": "iTerm.app"}, want: protoITerm},
		{name: "vscode", env: map[string]string{"TERM_PROGRAM": "vscode"}, want: ""},
		{name: "windows terminal", env: map[string]string{"WT_SESSION": "s", "TERM": "xterm-256color"}, want: ""},
		{name: "herdr", env: map[string]string{"TERM_PROGRAM": "herdr", "TERM": "xterm-256color"}, want: protoKitty},
		{name: "herdr mixed case", env: map[string]string{"TERM_PROGRAM": "Herdr"}, want: protoKitty},
		{name: "herdr leaked kitty", env: map[string]string{"TERM_PROGRAM": "herdr", "KITTY_WINDOW_ID": "1"}, want: protoKitty},
		{name: "herdr leaked ghostty", env: map[string]string{"TERM_PROGRAM": "herdr", "GHOSTTY_RESOURCES_DIR": "/usr/share/ghostty"}, want: protoKitty},
		{name: "herdr in tmux", env: map[string]string{"TERM_PROGRAM": "herdr", "TMUX": "/tmp/tmux"}, want: ""},
		{name: "herdr term tmux", env: map[string]string{"TERM_PROGRAM": "herdr", "TERM": "tmux-256color"}, want: ""},
		{name: "herdr term screen", env: map[string]string{"TERM_PROGRAM": "herdr", "TERM": "screen-256color"}, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := detectImageProtocol(envOf(tc.env)); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestDetectCapabilitiesHyperlinks(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		image string
		links bool
	}{
		{name: "herdr", env: map[string]string{"TERM_PROGRAM": "herdr", "TERM": "xterm-256color"}, image: protoKitty, links: true},
		{name: "herdr mixed case", env: map[string]string{"TERM_PROGRAM": "Herdr"}, image: protoKitty, links: true},
		{name: "herdr leaked kitty", env: map[string]string{"TERM_PROGRAM": "herdr", "KITTY_WINDOW_ID": "1"}, image: protoKitty, links: true},
		{name: "herdr leaked ghostty", env: map[string]string{"TERM_PROGRAM": "herdr", "GHOSTTY_RESOURCES_DIR": "/usr/share/ghostty"}, image: protoKitty, links: true},
		{name: "herdr in tmux", env: map[string]string{"TERM_PROGRAM": "herdr", "TMUX": "/tmp/tmux"}, image: "", links: false},
		{name: "herdr term screen", env: map[string]string{"TERM_PROGRAM": "herdr", "TERM": "screen-256color"}, image: "", links: false},
		{name: "kitty", env: map[string]string{"TERM_PROGRAM": "kitty"}, image: protoKitty, links: false},
		{name: "ghostty leak", env: map[string]string{"GHOSTTY_RESOURCES_DIR": "/usr/share/ghostty"}, image: protoKitty, links: false},
		{name: "iterm", env: map[string]string{"TERM_PROGRAM": "iTerm.app"}, image: protoITerm, links: false},
		{name: "vscode", env: map[string]string{"TERM_PROGRAM": "vscode"}, image: "", links: false},
		{name: "unknown", env: map[string]string{}, image: "", links: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := detectCapabilities(envOf(tc.env))
			if got.images != tc.image || got.hyperlinks != tc.links {
				t.Fatalf("got images=%q hyperlinks=%v want images=%q hyperlinks=%v", got.images, got.hyperlinks, tc.image, tc.links)
			}
		})
	}
}

func pngHeader(w, h int) string {
	b := make([]byte, 24)
	copy(b, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a})
	binary.BigEndian.PutUint32(b[16:20], uint32(w))
	binary.BigEndian.PutUint32(b[20:24], uint32(h))
	return base64.StdEncoding.EncodeToString(b)
}

func TestKittyPlacementAspect(t *testing.T) {
	cases := []struct {
		name                        string
		w, h, maxCols, cellW, cellH int
		wantCols                    int
		wantRows                    int
	}{
		{name: "wide", w: 615, h: 86, maxCols: 60, cellW: 9, cellH: 18, wantCols: 60, wantRows: 4},
		{name: "tall", w: 400, h: 900, maxCols: 60, cellW: 9, cellH: 18, wantCols: 27, wantRows: 30},
		{name: "wide capped", w: 615, h: 86, maxCols: 30, cellW: 9, cellH: 18, wantCols: 30, wantRows: 2},
		{name: "square pixel", w: 1, h: 1, maxCols: 60, cellW: 9, cellH: 18, wantCols: 60, wantRows: 30},
		{name: "tall kitty cells", w: 400, h: 900, maxCols: 60, cellW: 15, cellH: 28, wantCols: 27, wantRows: 33},
		{name: "tall narrow cells", w: 400, h: 900, maxCols: 30, cellW: 14, cellH: 28, wantCols: 13, wantRows: 15},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cols, rows := kittyPlacement(tc.w, tc.h, tc.maxCols, tc.cellW, tc.cellH)
			if cols != tc.wantCols || rows != tc.wantRows {
				t.Fatalf("got %dx%d want %dx%d", cols, rows, tc.wantCols, tc.wantRows)
			}
		})
	}
}

func TestEncodeKittyWritesRows(t *testing.T) {
	got := encodeKitty("AAAA", 60, 4)
	if !strings.Contains(got, "a=T,f=100,q=2,C=1,c=60,r=4;") {
		t.Fatalf("got %q", got)
	}
}

func TestEncodeKittyOmitsUnknownRows(t *testing.T) {
	got := encodeKitty("AAAA", 60, 0)
	if strings.Contains(got, "r=") {
		t.Fatalf("rows should be omitted: %q", got)
	}
	if !strings.Contains(got, "a=T,f=100,q=2,c=60;") {
		t.Fatalf("got %q", got)
	}
}

func TestEncodeKittyChunks(t *testing.T) {
	data := strings.Repeat("A", 5000)
	got := encodeKitty(data, 60, 0)
	if !strings.Contains(got, ",m=1;") {
		t.Fatalf("missing first chunk: %q", got[:80])
	}
	if !strings.Contains(got, "\x1b_Gm=0;") {
		t.Fatalf("missing last chunk: %q", got[len(got)-40:])
	}
	if strings.Count(got, "\x1b_G") < 2 {
		t.Fatalf("want at least 2 frames, got %d", strings.Count(got, "\x1b_G"))
	}
}

func TestImageFallbackWithPNGDims(t *testing.T) {
	img := ai.ImageContent{Type: "image", Data: png1x1, MimeType: "image/png"}
	got := imageFallback(img)
	if got != "[Image: [image/png] 1x1]" {
		t.Fatalf("got %q", got)
	}
}

func TestSplitToolImagesFromContentJSON(t *testing.T) {
	raw := `{"content":[{"type":"text","text":"screenshot ok"},{"type":"image","data":"` + png1x1 + `","mimeType":"image/png"}]}`
	text, imgs := splitToolImages(raw)
	if text != "screenshot ok" {
		t.Fatalf("text=%q", text)
	}
	if len(imgs) != 1 || imgs[0].MimeType != "image/png" || imgs[0].Data != png1x1 {
		t.Fatalf("imgs=%+v", imgs)
	}
}

func TestSplitToolImagesFromDataURL(t *testing.T) {
	raw := "see data:image/png;base64," + png1x1 + " done"
	text, imgs := splitToolImages(raw)
	if !strings.Contains(text, "see") || !strings.Contains(text, "done") {
		t.Fatalf("text=%q", text)
	}
	if strings.Contains(text, "data:image") {
		t.Fatalf("data URL should be stripped: %q", text)
	}
	if len(imgs) != 1 || imgs[0].MimeType != "image/png" {
		t.Fatalf("imgs=%+v", imgs)
	}
}

func TestSplitToolImagesPlainText(t *testing.T) {
	text, imgs := splitToolImages("# pigo\nmore")
	if text != "# pigo\nmore" {
		t.Fatalf("text=%q", text)
	}
	if len(imgs) != 0 {
		t.Fatalf("imgs=%d", len(imgs))
	}
}

func TestViewInlinesKittyImage(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoKitty
	raw := `{"content":[{"type":"text","text":"shot"},{"type":"image","data":"` + png1x1 + `","mimeType":"image/png"}]}`
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: raw}})
	view := m.View()
	if !strings.Contains(view, "shot") {
		t.Fatalf("missing tool text:\n%s", view)
	}
	if strings.Contains(view, `"content"`) {
		t.Fatalf("raw JSON leaked:\n%s", view)
	}
	if !strings.Contains(view, "\x1b_Ga=T,f=100,q=2,C=1,c=60,r=30;") {
		t.Fatalf("missing kitty sequence:\n%s", view)
	}
	if !strings.Contains(view, png1x1) {
		t.Fatalf("missing payload:\n%s", view)
	}
}

func TestViewFallsBackWhenShowImagesOff(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoKitty
	off := false
	m.cfg.Terminal.ShowImages = &off
	raw := `{"content":[{"type":"image","data":"` + png1x1 + `","mimeType":"image/png"}]}`
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: raw}})
	view := m.View()
	if strings.Contains(view, "\x1b_G") {
		t.Fatalf("should not inline when disabled:\n%s", view)
	}
	if !strings.Contains(view, "[Image: [image/png] 1x1]") {
		t.Fatalf("missing fallback:\n%s", view)
	}
}

func TestViewFallsBackWithoutProtocol(t *testing.T) {
	m := New(testCfg())
	m.imgProto = ""
	raw := `{"content":[{"type":"image","data":"` + png1x1 + `","mimeType":"image/png"}]}`
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: raw}})
	view := m.View()
	if strings.Contains(view, "\x1b_G") || strings.Contains(view, "\x1b]1337;") {
		t.Fatalf("should not inline:\n%s", view)
	}
	if !strings.Contains(view, "[Image: [image/png] 1x1]") {
		t.Fatalf("missing fallback:\n%s", view)
	}
}

func TestViewKittySizesWideAndTall(t *testing.T) {
	cases := []struct {
		name  string
		w, h  int
		width int
		want  string
	}{
		{name: "wide", w: 615, h: 86, want: "C=1,c=60,r=4;"},
		{name: "tall", w: 400, h: 900, want: "C=1,c=27,r=30;"},
		{name: "wide capped", w: 615, h: 86, width: 30, want: "C=1,c=30,r=2;"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testCfg()
			if tc.width > 0 {
				w := tc.width
				cfg.Terminal.ImageWidthCells = &w
			}
			m := New(cfg)
			m.imgProto = protoKitty
			data := pngHeader(tc.w, tc.h)
			raw := `{"content":[{"type":"image","data":"` + data + `","mimeType":"image/png"}]}`
			m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: raw}})
			view := m.View()
			if !strings.Contains(view, "\x1b_Ga=T,f=100,q=2,"+tc.want) {
				t.Fatalf("missing %s:\n%s", tc.want, view)
			}
		})
	}
}

func TestRenderInlineImageReservesKittyRows(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoKitty
	wide := m.renderInlineImage(ai.ImageContent{Type: "image", Data: pngHeader(615, 86), MimeType: "image/png"})
	if !strings.Contains(wide, "C=1,c=60,r=4;") {
		t.Fatalf("wide sequence: %q", wide)
	}
	if strings.Count(wide, "\n") != 3 {
		t.Fatalf("wide newlines=%d", strings.Count(wide, "\n"))
	}
	tall := m.renderInlineImage(ai.ImageContent{Type: "image", Data: pngHeader(400, 900), MimeType: "image/png"})
	if !strings.Contains(tall, "C=1,c=27,r=30;") {
		t.Fatalf("tall sequence: %q", tall)
	}
	if strings.Count(tall, "\n") != 29 {
		t.Fatalf("tall newlines=%d", strings.Count(tall, "\n"))
	}
}

func TestRenderInlineImageUsesTerminalCellSize(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoKitty
	m.cellWidthPx, m.cellHeightPx = 15, 28
	got := m.renderInlineImage(ai.ImageContent{Type: "image", Data: pngHeader(400, 900), MimeType: "image/png"})
	if !strings.Contains(got, "C=1,c=27,r=33;") {
		t.Fatalf("got %q", got)
	}
}

func TestRenderInlineImageCapsWidthToTerminal(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoKitty
	m.width = 32
	got := m.renderInlineImage(ai.ImageContent{Type: "image", Data: pngHeader(400, 900), MimeType: "image/png"})
	if !strings.Contains(got, "C=1,c=13,r=15;") {
		t.Fatalf("got %q", got)
	}
}

func TestHerdrDetectionRendersKittySequence(t *testing.T) {
	proto := detectImageProtocol(envOf(map[string]string{
		"TERM_PROGRAM": "herdr",
		"TERM":         "xterm-256color",
	}))
	m := New(testCfg())
	m.imgProto = proto
	got := m.renderInlineImage(ai.ImageContent{Type: "image", Data: png1x1, MimeType: "image/png"})
	if !strings.Contains(got, "\x1b_Ga=T,f=100,") {
		t.Fatalf("missing kitty sequence: %q", got)
	}
	if strings.Contains(got, "1337") {
		t.Fatalf("iterm sequence leaked: %q", got)
	}
}

func TestRenderInlineImageITermKeepsSingleLine(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoITerm
	got := m.renderInlineImage(ai.ImageContent{Type: "image", Data: png1x1, MimeType: "image/png"})
	if strings.Contains(got, "C=1") || strings.Contains(got, "\n") || strings.Contains(got, "r=") {
		t.Fatalf("iterm changed: %q", got)
	}
	decoded, err := base64.StdEncoding.DecodeString(png1x1)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("\x1b]1337;File=inline=1;width=60;size=%d:%s\x07", len(decoded), png1x1)
	if got != want {
		t.Fatalf("got %q", got)
	}
}

func TestParseCellSizeResponse(t *testing.T) {
	w, h, ok := parseCellSizeResponse([]byte("junk\x1b[6;28;14t"))
	if !ok || w != 14 || h != 28 {
		t.Fatalf("got %d×%d ok=%v", w, h, ok)
	}
	if _, _, ok := parseCellSizeResponse([]byte("\x1b[6;0;10t")); ok {
		t.Fatal("non-positive size should be ignored")
	}
	if _, _, ok := parseCellSizeResponse([]byte("nope")); ok {
		t.Fatal("garbage should not parse")
	}
}

func TestCellSizeReplyDoesNotReachEditor(t *testing.T) {
	m := New(testCfg())
	m = send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("[6;28;14t")})
	if m.editor.Value() != "" {
		t.Fatalf("cell size reply leaked into editor: %q", m.editor.Value())
	}
}

func TestViewKittyOmitsRowsWhenPNGSizeUnknown(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoKitty
	raw := `{"content":[{"type":"image","data":"AAAA","mimeType":"image/png"}]}`
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: raw}})
	view := m.View()
	if strings.Contains(view, "r=") {
		t.Fatalf("rows should be omitted:\n%s", view)
	}
	if !strings.Contains(view, "\x1b_Ga=T,f=100,q=2,c=60;") {
		t.Fatalf("missing kitty sequence:\n%s", view)
	}
}

func TestViewInlinesITermImage(t *testing.T) {
	m := New(testCfg())
	m.imgProto = protoITerm
	raw := `{"content":[{"type":"image","data":"` + png1x1 + `","mimeType":"image/png"}]}`
	m = send(m, agentEventMsg{agent.Event{Type: agent.EventToolEnd, ToolName: "read", Result: raw}})
	view := m.View()
	decoded, err := base64.StdEncoding.DecodeString(png1x1)
	if err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf("\x1b]1337;File=inline=1;width=60;size=%d:%s\x07", len(decoded), png1x1)
	if !strings.Contains(view, want) {
		t.Fatalf("missing iterm sequence:\n%s", view)
	}
}

const webp1x1 = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

func encodeTestImage(t *testing.T, mime string, w, h int) string {
	t.Helper()
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			src.Set(x, y, color.RGBA{R: uint8(x * 3), G: uint8(y * 5), B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	var err error
	switch mime {
	case "image/jpeg":
		err = jpeg.Encode(&buf, src, nil)
	case "image/gif":
		err = gif.Encode(&buf, src, nil)
	default:
		t.Fatalf("unsupported mime %s", mime)
	}
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

func kittyModel() Model {
	m := New(testCfg())
	m.imgProto = protoKitty
	return m
}

func TestKittyEmbedsConvertedImages(t *testing.T) {
	cases := []struct {
		name, mime, data string
		w, h             int
	}{
		{"jpeg", "image/jpeg", encodeTestImage(t, "image/jpeg", 80, 40), 80, 40},
		{"gif", "image/gif", encodeTestImage(t, "image/gif", 80, 40), 80, 40},
		{"webp", "image/webp", webp1x1, 1, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := kittyModel()
			got := m.renderInlineImage(ai.ImageContent{Type: "image", Data: tc.data, MimeType: tc.mime})
			cols, rows := kittyPlacement(tc.w, tc.h, m.kittyMaxCols(), m.cellWidthPx, m.cellHeightPx)
			want := fmt.Sprintf("a=T,f=100,q=2,C=1,c=%d,r=%d", cols, rows)
			if !strings.HasPrefix(got, "\x1b_G"+want+",") && !strings.HasPrefix(got, "\x1b_G"+want+";") {
				t.Fatalf("want kitty params %q, got %.80q", want, got)
			}
			if strings.Contains(got, "[Image:") {
				t.Fatalf("unexpected placeholder: %q", got)
			}
			if payload := kittyPayload(t, got); !strings.HasPrefix(payload, "iVBORw0KGgo") {
				t.Fatalf("payload is not a PNG: %.20q", payload)
			}
		})
	}
}

func kittyPayload(t *testing.T, seq string) string {
	t.Helper()
	var b strings.Builder
	for _, part := range strings.Split(seq, "\x1b_G") {
		_, data, ok := strings.Cut(strings.TrimSuffix(strings.TrimRight(part, "\n"), "\x1b\\"), ";")
		if ok {
			b.WriteString(data)
		}
	}
	return b.String()
}

func TestKittyConvertsGIFFirstFrame(t *testing.T) {
	red := color.RGBA{R: 255, A: 255}
	blue := color.RGBA{B: 255, A: 255}
	pal := color.Palette{red, blue}
	frame := func(c uint8) *image.Paletted {
		p := image.NewPaletted(image.Rect(0, 0, 8, 4), pal)
		for i := range p.Pix {
			p.Pix[i] = c
		}
		return p
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{frame(0), frame(1)}, Delay: []int{5, 5}}); err != nil {
		t.Fatal(err)
	}
	got, ok := kittyPNG(ai.ImageContent{Type: "image", Data: base64.StdEncoding.EncodeToString(buf.Bytes()), MimeType: "image/gif"})
	if !ok || got.MimeType != "image/png" {
		t.Fatalf("convert failed: ok=%v mime=%q", ok, got.MimeType)
	}
	raw, err := decodeImageData(got.Data)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := decoded.At(0, 0).RGBA()
	if r>>8 != 255 || g != 0 || b != 0 {
		t.Fatalf("first pixel is not red: %d %d %d", r>>8, g, b)
	}
}

func TestKittyPNGKeepsPNGUntouched(t *testing.T) {
	in := ai.ImageContent{Type: "image", Data: "AAAA", MimeType: "image/png"}
	got, ok := kittyPNG(in)
	if !ok || got != in {
		t.Fatalf("png changed: ok=%v %+v", ok, got)
	}
}

func TestKittyFallsBackForUndecodableImage(t *testing.T) {
	for _, mime := range []string{"image/jpeg", "image/gif", "image/webp", "image/tiff"} {
		m := kittyModel()
		got := m.renderInlineImage(ai.ImageContent{Type: "image", Data: "AAAA", MimeType: mime})
		if strings.Contains(got, "\x1b_G") || !strings.Contains(got, "[Image: ["+mime+"]]") {
			t.Fatalf("%s: want placeholder, got %q", mime, got)
		}
	}
}

func TestKittyConversionIsCached(t *testing.T) {
	m := kittyModel()
	img := ai.ImageContent{Type: "image", Data: encodeTestImage(t, "image/jpeg", 40, 20), MimeType: "image/jpeg"}
	first := m.renderInlineImage(img)
	if len(m.kittyPNGs) != 1 {
		t.Fatalf("want 1 cached conversion, got %d", len(m.kittyPNGs))
	}
	if second := m.renderInlineImage(img); second != first || len(m.kittyPNGs) != 1 {
		t.Fatal("second render differs or re-converted")
	}
	m.renderInlineImage(ai.ImageContent{Type: "image", Data: png1x1, MimeType: "image/png"})
	if len(m.kittyPNGs) != 1 {
		t.Fatalf("png must bypass the cache, got %d entries", len(m.kittyPNGs))
	}
	bad := ai.ImageContent{Type: "image", Data: "AAAA", MimeType: "image/jpeg"}
	m.renderInlineImage(bad)
	m.renderInlineImage(bad)
	if len(m.kittyPNGs) != 2 {
		t.Fatalf("failed conversion should be cached once, got %d entries", len(m.kittyPNGs))
	}
}

func TestKittyRepeatedPlacementKeepsRows(t *testing.T) {
	m := kittyModel()
	img := ai.ImageContent{Type: "image", Data: encodeTestImage(t, "image/jpeg", 200, 100), MimeType: "image/jpeg"}
	first := m.renderInlineImage(img)
	second := m.renderInlineImage(img)
	if first != second {
		t.Fatal("placement differs between renders")
	}
	rows := regexp.MustCompile(`,r=(\d+)[;,]`).FindStringSubmatch(first)
	if rows == nil {
		t.Fatalf("missing r= in %.80q", first)
	}
	n, _ := strconv.Atoi(rows[1])
	if n < 2 || strings.Count(second, "\n") != n-1 {
		t.Fatalf("rows=%d, newlines=%d", n, strings.Count(second, "\n"))
	}
}
