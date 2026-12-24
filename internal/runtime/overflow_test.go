package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Lowpower/pigo/internal/ai"
	"github.com/Lowpower/pigo/internal/config"
	"github.com/Lowpower/pigo/internal/tools"
)

func TestPrintJSONOverflowCompactsAndRetriesOnce(t *testing.T) {
	tests := []struct {
		name          string
		first         func(context.Context, ai.Context, ai.Options) (*ai.EventStream, error)
		wantWillRetry bool
	}{
		{"provider error", errorReply("prompt is too long: 300000 tokens > 200000 maximum"), true},
		{"zai exceeds max length", errorReply(`400 {"code":"1261","message":"Prompt exceeds max length"}`), true},
		{"opencode go body limit", errorReply(`400: {"param":null,"type":"invalid_request_error","code":"invalid_request_error","message":"Upstream request failed: [invalid_request_error] decoded body exceeds 50331648 bytes (request_id: gw-ede9672ddf8c-33635dd)"}`), true},
		{"http 413", errorReply(`openai API error 413: {"message":"failed to parse request","code":""}`), true},
		{"stop length", func(ctx context.Context, _ ai.Context, _ ai.Options) (*ai.EventStream, error) {
			return ai.EmitMessage(ctx, &ai.AssistantMessage{
				Role:       ai.RoleAssistant,
				StopReason: ai.StopLength,
				Usage:      ai.Usage{Output: 10},
				Content:    []*ai.Content{{Type: ai.KindText, Text: "truncated"}},
			}), nil
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int32
			e := &Engine{
				Provider: "anthropic",
				Tools:    tools.NewRegistry(),
				Opts: Options{Config: config.Config{
					Provider:         "anthropic",
					Model:            "claude-sonnet-4-5",
					KeepRecentTokens: 1,
					Retry: config.RetrySettings{
						Enabled:     boolPtr(true),
						MaxRetries:  intPtr(3),
						BaseDelayMs: intPtr(1),
					},
				}},
				Stream: func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
					switch atomic.AddInt32(&calls, 1) {
					case 1:
						return tt.first(ctx, req, opts)
					case 2:
						return textReply("## Goal\nCompacted.")(ctx, req, opts)
					default:
						return textReply("recovered")(ctx, req, opts)
					}
				},
			}
			wireQueues(e)
			var out bytes.Buffer
			if err := e.PrintJSON(context.Background(), &out, compactableMsgs(), "next", nil); err != nil {
				t.Fatal(err)
			}
			if atomic.LoadInt32(&calls) < 3 {
				t.Fatalf("calls=%d want at least overflow+summary+retry", calls)
			}
			s := out.String()
			if !strings.Contains(s, `"reason":"overflow"`) {
				t.Fatalf("missing overflow compaction:\n%s", s)
			}
			if strings.Contains(s, `"type":"auto_retry_start"`) {
				t.Fatalf("overflow must not use auto_retry:\n%s", s)
			}
			if !strings.Contains(s, "recovered") {
				t.Fatalf("missing recovered text:\n%s", s)
			}
			if !tt.wantWillRetry {
				return
			}
			var sawRetryTrue, sawRetryFalse bool
			dec := json.NewDecoder(bytes.NewReader(out.Bytes()))
			for dec.More() {
				var ev map[string]any
				if dec.Decode(&ev) != nil {
					break
				}
				if ev["type"] == "agent_end" {
					if ev["willRetry"] == true {
						sawRetryTrue = true
					}
					if ev["willRetry"] == false {
						sawRetryFalse = true
					}
				}
			}
			if !sawRetryTrue || !sawRetryFalse {
				t.Fatalf("willRetry true then false missing:\n%s", s)
			}
		})
	}
}

func TestPrintJSONPluginRequestTooLargeDoesNotCompact(t *testing.T) {
	var calls int32
	e := &Engine{
		Provider: "openai",
		Tools:    tools.NewRegistry(),
		Opts: Options{Config: config.Config{
			Provider:         "openai",
			Model:            "gpt-5",
			KeepRecentTokens: 1,
			Retry: config.RetrySettings{
				Enabled:     boolPtr(true),
				MaxRetries:  intPtr(3),
				BaseDelayMs: intPtr(1),
			},
		}},
		Stream: func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
			atomic.AddInt32(&calls, 1)
			return errorReply(`400 {"code":"plugin_request_too_large","message":"plugin input rejected"}`)(ctx, req, opts)
		},
	}
	wireQueues(e)
	var out bytes.Buffer
	err := e.PrintJSON(context.Background(), &out, compactableMsgs(), "next", nil)
	if err == nil {
		t.Fatal("plugin error should stay an error")
	}
	if atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("calls=%d want 1", calls)
	}
	s := out.String()
	if strings.Contains(s, `"reason":"overflow"`) {
		t.Fatalf("plugin error must not compact:\n%s", s)
	}
	if strings.Contains(s, `"type":"auto_retry_start"`) {
		t.Fatalf("plugin error must not retry:\n%s", s)
	}
}

func TestPrintJSONOverflowDoesNotLoop(t *testing.T) {
	var calls int32
	e := &Engine{
		Provider: "anthropic",
		Tools:    tools.NewRegistry(),
		Opts: Options{Config: config.Config{
			Model:            "x",
			KeepRecentTokens: 1,
		}},
		Stream: func(ctx context.Context, req ai.Context, opts ai.Options) (*ai.EventStream, error) {
			n := atomic.AddInt32(&calls, 1)
			if n%2 == 1 {
				return errorReply("prompt is too long")(ctx, req, opts)
			}
			return textReply("## Goal\nCompacted.")(ctx, req, opts)
		},
	}
	wireQueues(e)
	var out bytes.Buffer
	err := e.PrintJSON(context.Background(), &out, compactableMsgs(), "next", nil)
	if err == nil {
		t.Fatal("expected overflow to remain an error after one retry")
	}
	if atomic.LoadInt32(&calls) > 6 {
		t.Fatalf("looped too many times: calls=%d", calls)
	}
	if !strings.Contains(out.String(), "recovery failed") && !strings.Contains(err.Error(), "too long") {
		t.Fatalf("err=%v out=%s", err, out.String())
	}
}
