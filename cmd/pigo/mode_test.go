package main

import (
	"strings"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
)

func TestResolveAppMode(t *testing.T) {
	tests := []struct {
		name      string
		mode      string
		print     bool
		stdinTTY  bool
		stdoutTTY bool
		want      string
		wantErr   string
	}{
		{name: "rpc wins on a tty", mode: "rpc", stdinTTY: true, stdoutTTY: true, want: "rpc"},
		{name: "rpc wins when piped", mode: "rpc", want: "rpc"},
		{name: "json wins on a tty", mode: "json", stdinTTY: true, stdoutTTY: true, want: "json"},
		{name: "json wins over print", mode: "json", print: true, stdinTTY: true, stdoutTTY: true, want: "json"},
		{name: "text on a tty is interactive", mode: "text", stdinTTY: true, stdoutTTY: true, want: "interactive"},
		{name: "empty on a tty is interactive", stdinTTY: true, stdoutTTY: true, want: "interactive"},
		{name: "print flag", print: true, stdinTTY: true, stdoutTTY: true, want: "text"},
		{name: "stdin not a tty", stdinTTY: false, stdoutTTY: true, want: "text"},
		{name: "stdout not a tty", stdinTTY: true, stdoutTTY: false, want: "text"},
		{name: "text flag still prints when stdout is redirected", mode: "text", stdinTTY: true, want: "text"},
		{name: "interactive is not a flag", mode: "interactive", stdinTTY: true, stdoutTTY: true, wantErr: "text|json|rpc"},
		{name: "unknown mode", mode: "foo", stdinTTY: true, stdoutTTY: true, wantErr: "foo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveAppMode(tt.mode, tt.print, tt.stdinTTY, tt.stdoutTTY)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err=%v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("mode=%q want %q", got, tt.want)
			}
		})
	}
}

func TestInteractiveStartupAttachesImagesToFirst(t *testing.T) {
	img := ai.ImageContent{Type: "image", MimeType: "image/png", Data: "!!"}
	got := interactiveStartup("see", []string{"next"}, []ai.ImageContent{img})
	if len(got) != 2 || got[0].Text != "see" || len(got[0].Images) != 1 || got[1].Text != "next" || got[1].Images != nil {
		t.Fatalf("%+v", got)
	}
	only := interactiveStartup("", nil, []ai.ImageContent{img})
	if len(only) != 1 || only[0].Text != "" || len(only[0].Images) != 1 {
		t.Fatalf("image only %+v", only)
	}
	if interactiveStartup("", nil, nil) != nil {
		t.Fatal("empty startup should be nil")
	}
}

func TestNotePipedStdin(t *testing.T) {
	if got := notePipedStdin("interactive", "hello"); got != "text" {
		t.Fatalf("piped stdin = %q", got)
	}
	if got := notePipedStdin("interactive", ""); got != "interactive" {
		t.Fatalf("empty stdin = %q", got)
	}
	if got := notePipedStdin("rpc", "hello"); got != "rpc" {
		t.Fatalf("rpc = %q", got)
	}
	if got := notePipedStdin("json", "hello"); got != "json" {
		t.Fatalf("json = %q", got)
	}
}
