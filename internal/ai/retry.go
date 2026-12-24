package ai

import "regexp"

func buildProviderErrorPattern(patterns []string) *regexp.Regexp {
	return regexp.MustCompile("(?i)" + joinPattern(patterns))
}

func joinPattern(patterns []string) string {
	out := ""
	for i, p := range patterns {
		if i > 0 {
			out += "|"
		}
		out += p
	}
	return out
}

var nonRetryableProviderLimitError = buildProviderErrorPattern([]string{
	"GoUsageLimitError",
	"FreeUsageLimitError",
	"Monthly usage limit reached",
	"available balance",
	"insufficient_quota",
	"out of budget",
	"quota exceeded",
	"billing",
})

var retryableProviderError = buildProviderErrorPattern([]string{
	"overloaded",
	"server_busy",
	"servers are currently busy",
	"currently experiencing high demand",
	"model is at capacity",
	"rate.?limit",
	"^throttling error:",
	"too many requests",
	"(?:^|[^a-z0-9])(?:429|500|502|503|504|520|524)(?:[^a-z0-9]|$)",
	"service.?(?:is.?)?(?:temporarily.?)?unavailable",
	"server.?error",
	"internal.?error",
	"provider.?returned.?(?:an.?)?error",
	"exceeded request buffer limit while retrying upstream",
	"unable to forward upstream",
	"network.?error",
	"connection.?error",
	"connection.?refused",
	"connection.?lost",
	"other side closed",
	"fetch failed",
	"getaddrinfo",
	"ENOTFOUND",
	"EAI_AGAIN",
	"upstream.?connect",
	"reset before headers",
	"socket hang up",
	"socket connection was closed",
	"timed? out",
	"timeout",
	"terminated",
	"websocket.?closed",
	"websocket.?error",
	"ended without",
	"stream ended before message_stop",
	"stream ended before a terminal response event",
	"http2 request did not get a response",
	"pending stream has been canceled",
	"retry delay",
	"you can retry your request",
	"try your request again",
	"please retry your request",
	"ResourceExhausted",
})

// IsRetryableAssistantError classifies whether a failed assistant message looks
// like a transient provider or transport error.
func IsRetryableAssistantError(message *AssistantMessage) bool {
	if message == nil || message.StopReason != StopError || message.ErrorMessage == "" {
		return false
	}
	if nonRetryableProviderLimitError.MatchString(message.ErrorMessage) {
		return false
	}
	return retryableProviderError.MatchString(message.ErrorMessage)
}

// IsRetryableError is the session-level check: overflow is handled by
// compaction, not retry.
func IsRetryableError(message *AssistantMessage, contextWindow int) bool {
	if message == nil {
		return false
	}
	if IsContextOverflow(message, contextWindow) {
		return false
	}
	return IsRetryableAssistantError(message)
}
