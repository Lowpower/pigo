package ai

import "testing"

func errorAssistant(msg string) *AssistantMessage {
	return &AssistantMessage{Role: RoleAssistant, StopReason: StopError, ErrorMessage: msg}
}

func TestIsRetryableAssistantError(t *testing.T) {
	t.Parallel()
	retryable := []string{
		"overloaded_error",
		"524 status code (no body)",
		"An error occurred while processing your request. You can retry your request, or contact us through our help center at help.openai.com if the error persists. Please include the request ID req_******** in your message.",
		`{"message":"The system encountered an unexpected error during processing. Try your request again."}`,
		"ResourceExhausted: Worker local total request limit reached (288/48)",
		"The socket connection was closed unexpectedly. For more information, pass `verbose: true` in the second argument to fetch()",
		"Error: exceeded request buffer limit while retrying upstream",
		"The pending stream has been canceled (caused by: getaddrinfo ENOTFOUND bedrock-runtime.us-east-1.amazonaws.com)",
		"connect ENOTFOUND api.example.com",
		"EAI_AGAIN api.example.com",
		"getaddrinfo failed for api.example.com",
		"OpenAI Responses stream ended before a terminal response event",
		"Stream ended without finish_reason",
		"429 too many requests",
		"network_error",
		"Provider finish_reason: network_error",
		"520 status code (no body)",
		"The system is currently experiencing high demand and cannot process your request. Your request exceeds the maximum usage size allowed during peak load...",
		"Unable to forward upstream stream",
		"The service is temporarily unavailable",
		"The upstream provider returned an error",
		"server_busy",
		"servers are currently busy",
		"Selected model is at capacity",
		"The pending stream has been canceled",
		"Throttling error: Too many tokens, please wait before trying again.",
		"Throttling error: Too many requests, please wait before trying again.",
		"503 status code (no body)",
	}
	for _, msg := range retryable {
		assistant := errorAssistant(msg)
		if !IsRetryableAssistantError(assistant) {
			t.Errorf("want retryable: %q", msg)
		}
		if IsContextOverflow(assistant, 0) {
			t.Errorf("retryable error classified as overflow: %q", msg)
		}
	}

	non := []string{
		"insufficient_quota",
		"429 quota exceeded",
		"invalid_api_key",
		"Monthly usage limit reached",
		"out of budget",
		"GoUsageLimitError",
		"billing: currently experiencing high demand",
		`401 {"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"},"request_id":"req_011CU503xyz"}`,
		"400 image exceeds 5 MB maximum: 5316784 bytes > 5242880 bytes",
		"Validation error: unexpected Throttling error: prefix",
	}
	for _, msg := range non {
		if IsRetryableAssistantError(errorAssistant(msg)) {
			t.Errorf("want non-retryable: %q", msg)
		}
	}

	if IsRetryableAssistantError(&AssistantMessage{Role: RoleAssistant, StopReason: StopStop, Content: []*Content{{Type: KindText, Text: "not an error"}}}) {
		t.Fatal("successful stop should not be retryable")
	}
	if IsRetryableAssistantError(&AssistantMessage{Role: RoleAssistant, StopReason: StopError}) {
		t.Fatal("error without message should not be retryable")
	}
}

func TestIsContextOverflow(t *testing.T) {
	t.Parallel()

	overflow := []string{
		"prompt is too long: 213462 tokens > 200000 maximum",
		`400 {"code":"1261","message":"Prompt too long"}`,
		`400 {"code":"1261","message":"Prompt exceeds max length"}`,
		"Prompt exceeds max length",
		"request_too_large",
		`400 {"error":{"type":"request_too_large","message":"Request exceeds the maximum size"}}`,
		"Anthropic error: REQUEST_TOO_LARGE",
		`400: {"param":null,"type":"invalid_request_error","code":"invalid_request_error","message":"Upstream request failed: [invalid_request_error] decoded body exceeds 50331648 bytes (request_id: gw-ede9672ddf8c-33635dd)"}`,
		"openai API error 400: decoded body exceeds 50331648 bytes",
		`400: {"message":"litellm.ContextWindowExceededError: litellm.BadRequestError: litellm._pre_call_checks: Context Window exceeded for given call."}`,
		`openai API error 413: {"message":"failed to parse request","code":""}`,
		`anthropic API error 413: Request exceeds the maximum size`,
		`Codex API error 413: Payload Too Large`,
		`Mistral API error (413): {"message":"failed to parse request"}`,
		`413: {"code":"plugin_request_too_large","message":"request too large"}`,
		"413 status code (no body)",
		"413",
	}
	for _, msg := range overflow {
		assistant := errorAssistant(msg)
		if !IsContextOverflow(assistant, 0) {
			t.Errorf("want overflow: %q", msg)
		}
		if IsRetryableError(assistant, 0) {
			t.Errorf("overflow classified as retryable: %q", msg)
		}
	}

	notOverflow := []string{
		"Throttling error: Too many tokens, please wait",
		"overloaded_error",
		`400 {"code":"plugin_request_too_large","message":"plugin input rejected"}`,
		"400 invalid_request_error: my_plugin_request_too_large_flag was set",
		"Unknown error code xrequest_too_large",
		"Unknown error code request_too_large2",
		"Unknown error code request_too_large_flag",
		`openai API error 400: {"message":"failed to parse request","code":""}`,
		"openai API error 400: failed to parse request: invalid value 413",
		"openai API error 400: upstream mentioned OpenAI API error (413): invalid input",
		"openai API error 4130: invalid input",
		"4130 failed to parse request",
		"400 status code (no body)",
	}
	for _, msg := range notOverflow {
		if IsContextOverflow(errorAssistant(msg), 200000) {
			t.Errorf("did not want overflow: %q", msg)
		}
	}

	bodyless := &AssistantMessage{Role: RoleAssistant, StopReason: StopError, ErrorMessage: "400 status code (no body)"}
	if IsContextOverflow(bodyless, 0) {
		t.Fatal("bodyless 400 is overflow only for cerebras")
	}
	bodyless.Provider = "cerebras"
	if !IsContextOverflow(bodyless, 0) {
		t.Fatal("cerebras bodyless 400 should be overflow")
	}
	if IsContextOverflow(&AssistantMessage{Role: RoleAssistant, Provider: "cerebras", StopReason: StopError, ErrorMessage: "429 status code (no body)"}, 0) {
		t.Fatal("cerebras 429 is not overflow")
	}
	if IsContextOverflow(&AssistantMessage{Role: RoleAssistant, Provider: "opencode-go", StopReason: StopError, ErrorMessage: "400 status code (no body)"}, 1000000) {
		t.Fatal("bodyless 400 is overflow only for cerebras")
	}
	if !IsContextOverflow(&AssistantMessage{Role: RoleAssistant, Provider: "opencode-go", StopReason: StopError, ErrorMessage: "413 status code (no body)"}, 0) {
		t.Fatal("bodyless 413 should be overflow for every provider")
	}
}

func TestIsRecoverableLength(t *testing.T) {
	msg := &AssistantMessage{StopReason: StopLength, Usage: Usage{Output: 10}}
	if !IsRecoverableLength(msg, 128000) {
		t.Fatal("want recoverable")
	}
	if IsRecoverableLength(msg, 10) || IsRecoverableLength(msg, 0) {
		t.Fatal("at/zero limit is not recoverable")
	}
	if IsRecoverableLength(&AssistantMessage{StopReason: StopStop, Usage: Usage{Output: 1}}, 100) {
		t.Fatal("stop is not recoverable")
	}
}
