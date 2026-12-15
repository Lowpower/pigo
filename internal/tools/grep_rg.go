package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
)

var lookRipgrep = func() (string, error) {
	return exec.LookPath("rg")
}

type rgEvent struct {
	Type string `json:"type"`
	Data struct {
		Path struct {
			Text string `json:"text"`
		} `json:"path"`
		LineNumber int `json:"line_number"`
		Lines      struct {
			Text string `json:"text"`
		} `json:"lines"`
	} `json:"data"`
}

type rgMatch struct {
	path string
	line int
	text string
}

func grepRipgrep(ctx context.Context, r Runner, rg, root string, isDir bool, p grepParams, limit int) (string, bool, bool) {
	args := []string{"--json", "--line-number", "--color=never", "--hidden"}
	if p.IgnoreCase {
		args = append(args, "--ignore-case")
	}
	if p.Literal {
		args = append(args, "--fixed-strings")
	}
	if p.Glob != "" {
		args = append(args, "--glob", p.Glob)
	}
	args = append(args, "--", p.Pattern, root)

	cmd, err := r.Command(ctx, rg, args, "")
	if err != nil || cmd == nil {
		return "", false, false
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", false, false
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", false, false
	}

	var matches []rgMatch
	killed := false
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			continue
		}
		var ev rgEvent
		if json.Unmarshal([]byte(line), &ev) != nil || ev.Type != "match" {
			continue
		}
		if ev.Data.Path.Text == "" || ev.Data.LineNumber <= 0 {
			continue
		}
		text := strings.TrimRight(ev.Data.Lines.Text, "\r\n")
		matches = append(matches, rgMatch{path: ev.Data.Path.Text, line: ev.Data.LineNumber, text: text})
		if len(matches) >= limit {
			killed = true
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			break
		}
	}
	_ = stdout.Close()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err().Error(), true, true
	}
	if !killed && waitErr != nil {
		ee, ok := waitErr.(*exec.ExitError)
		if !ok {
			return "", false, false
		}
		if ee.ExitCode() != 1 {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = waitErr.Error()
			}
			return msg, true, true
		}
	}

	if len(matches) == 0 {
		return "No matches found for " + p.Pattern, false, true
	}

	var b strings.Builder
	linesTruncated := false
	for _, m := range matches {
		rel := grepDisplayPath(root, isDir, m.path)
		if p.Context > 0 {
			if writeGrepContext(r, &b, m.path, rel, m.line, p.Context) {
				linesTruncated = true
			}
			continue
		}
		text, cut := TruncateLine(m.text, GrepMaxLineLength)
		if cut {
			linesTruncated = true
		}
		fmt.Fprintf(&b, "%s:%d:%s\n", rel, m.line, text)
	}
	return finishGrepResult(p.Pattern, b.String(), len(matches), killed || len(matches) >= limit, limit, linesTruncated)
}

func grepDisplayPath(root string, isDir bool, filePath string) string {
	if !isDir {
		return filepath.ToSlash(root)
	}
	rel, err := filepath.Rel(root, filePath)
	if err != nil {
		return filepath.ToSlash(filePath)
	}
	return filepath.ToSlash(rel)
}

func writeGrepContext(r Runner, b *strings.Builder, path, rel string, lineNum, context int) bool {
	data, err := r.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 {
		fmt.Fprintf(b, "%s:%d: (unable to read file)\n", rel, lineNum)
		return false
	}
	lines := strings.Split(string(data), "\n")
	i := lineNum - 1
	if i < 0 || i >= len(lines) {
		fmt.Fprintf(b, "%s:%d: (unable to read file)\n", rel, lineNum)
		return false
	}
	lo := max(0, i-context)
	hi := min(len(lines)-1, i+context)
	linesTruncated := false
	for j := lo; j <= hi; j++ {
		sep := "-"
		if j == i {
			sep = ":"
		}
		text, cut := TruncateLine(lines[j], GrepMaxLineLength)
		if cut {
			linesTruncated = true
		}
		fmt.Fprintf(b, "%s:%d%s%s\n", rel, j+1, sep, text)
	}
	b.WriteString("--\n")
	return linesTruncated
}

func finishGrepResult(pattern, raw string, count int, truncated bool, limit int, linesTruncated bool) (string, bool, bool) {
	if count == 0 {
		return "No matches found for " + pattern, false, true
	}
	result := strings.TrimRight(raw, "\n")
	var notices []string
	if truncated {
		notices = append(notices, fmt.Sprintf("%d matches limit reached. Use limit=%d for more, or refine pattern", limit, limit*2))
	}
	result, notices = applyByteLimit(result, notices)
	if linesTruncated {
		notices = append(notices, fmt.Sprintf("Some lines truncated to %d chars. Use read tool to see full lines", GrepMaxLineLength))
	}
	return appendLimitNotices(result, notices), false, true
}
