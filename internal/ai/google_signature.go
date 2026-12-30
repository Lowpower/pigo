package ai

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"io"
	"net/http"
	"regexp"
)

var thoughtSignatureJSON = regexp.MustCompile(`("thoughtSignature"\s*:\s*")([^"]*)(")`)

// withGoogleSignatureClient rewrites URL-safe thought signatures to standard
// base64 before the Gemini SDK unmarshals []byte fields. The SDK rejects '-'
// and '_' and otherwise drops the tool-call turn.
func withGoogleSignatureClient(client *http.Client) *http.Client {
	if client == nil {
		client = defaultHTTPClient()
	}
	out := *client
	base := client.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	out.Transport = googleSignatureTransport{base: base}
	return &out
}

type googleSignatureTransport struct {
	base http.RoundTripper
}

func (t googleSignatureTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil || resp.Body == nil {
		return resp, err
	}
	resp.Body = &googleSignatureBody{r: bufio.NewReader(resp.Body), src: resp.Body}
	resp.ContentLength = -1
	resp.Header.Del("Content-Length")
	return resp, nil
}

type googleSignatureBody struct {
	r   *bufio.Reader
	src io.ReadCloser
	buf []byte
	err error
}

func (b *googleSignatureBody) Read(p []byte) (int, error) {
	for len(b.buf) == 0 && b.err == nil {
		line, err := b.r.ReadBytes('\n')
		if len(line) > 0 {
			b.buf = rewriteThoughtSignatures(line)
		}
		if err != nil {
			b.err = err
			if len(b.buf) == 0 {
				return 0, err
			}
			break
		}
	}
	if len(b.buf) == 0 {
		if b.err != nil {
			return 0, b.err
		}
		return 0, io.EOF
	}
	n := copy(p, b.buf)
	b.buf = b.buf[n:]
	if len(b.buf) == 0 && b.err != nil {
		return n, b.err
	}
	return n, nil
}

func (b *googleSignatureBody) Close() error {
	return b.src.Close()
}

func rewriteThoughtSignatures(line []byte) []byte {
	if !bytes.Contains(line, []byte("thoughtSignature")) {
		return line
	}
	return thoughtSignatureJSON.ReplaceAllFunc(line, func(match []byte) []byte {
		parts := thoughtSignatureJSON.FindSubmatch(match)
		if len(parts) != 4 {
			return match
		}
		canon := canonicalThoughtSignature(string(parts[2]))
		if canon == string(parts[2]) {
			return match
		}
		out := make([]byte, 0, len(parts[1])+len(canon)+len(parts[3]))
		out = append(out, parts[1]...)
		out = append(out, canon...)
		out = append(out, parts[3]...)
		return out
	})
}

func canonicalThoughtSignature(s string) string {
	if s == "" {
		return s
	}
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return base64.StdEncoding.EncodeToString(raw)
	}
	if raw, err := base64.RawStdEncoding.DecodeString(s); err == nil {
		return base64.StdEncoding.EncodeToString(raw)
	}
	if raw, err := base64.URLEncoding.DecodeString(s); err == nil {
		return base64.StdEncoding.EncodeToString(raw)
	}
	if raw, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return base64.StdEncoding.EncodeToString(raw)
	}
	return s
}
