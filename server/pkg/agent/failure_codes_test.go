package agent

import "testing"

// Inputs are the texts the CLIs and their providers print for these failures.
func TestNamedFailuresFromCLIOutput(t *testing.T) {
	for _, tc := range []struct {
		message string
		code    string
	}{
		// Unknown, invalid or missing model.
		{"unknown model foo", FailureCodeModelUnavailable},
		{"Error: invalid model: grok-9", FailureCodeModelUnavailable},
		{"exit status 1: Model not found: grok-9-preview", FailureCodeModelUnavailable},
		{"There's an issue with the selected model (claude-opus-9). It may not exist or you may not have access to it. Run --model to pick a different model.", FailureCodeModelUnavailable},
		{`{"error":{"code":"model_not_found","message":"The model ` + "`gpt-9`" + ` does not exist or you do not have access to it."}}`, FailureCodeModelUnavailable},
		{"The 'gpt-9' model is not supported when using Codex with a ChatGPT account.", FailureCodeModelUnavailable},
		{"no models available", FailureCodeModelUnavailable},
		// The CLI gave up waiting for the model.
		{"exit status 1: The model did not answer within 300s, the headless retry deadline", FailureCodeModelUnresponsive},
		{`Grok error (retry_deadline): The model did not answer within 300s, the headless retry deadline`, FailureCodeModelUnresponsive},
		// The conversation no longer fits the context window.
		{"Prompt is too long", FailureCodeContextExhausted},
		{`400: {"type":"error","error":{"type":"invalid_request_error","message":"input length and ` + "`max_tokens`" + ` exceed context limit: 198000 + 8192 > 200000"}}`, FailureCodeContextExhausted},
		{`{"error":{"code":"context_length_exceeded","message":"Your input exceeds the context window of this model."}}`, FailureCodeContextExhausted},
		{"Codex ran out of room in the model's context window. Start a new thread or clear earlier history before retrying.", FailureCodeContextExhausted},
		{"This model's maximum context length is 128000 tokens. However, your messages resulted in 131072 tokens.", FailureCodeContextExhausted},
		{"The input token count (1100000) exceeds the maximum number of tokens allowed (1048576).", FailureCodeContextExhausted},
		// The provider refused the content.
		{"API Error: Claude Code is unable to respond to this request, which appears to violate our Usage Policy (https://www.anthropic.com/legal/aup). Please double press esc to edit your last message or start a new session for Claude Code to assist with a different task.", FailureCodeContentFiltered},
		{"Output blocked by content filtering policy", FailureCodeContentFiltered},
		{`{"error":{"code":"content_policy_violation","message":"Your request was rejected as a result of our safety system."}}`, FailureCodeContentFiltered},
		{`{"error":{"code":"content_filter","message":"The response was filtered due to the prompt triggering Azure OpenAI's content management policy."}}`, FailureCodeContentFiltered},
		{"Response was blocked due to SAFETY", FailureCodeContentFiltered},
		// A provider failing with a server error is temporary, whatever its message says.
		{`{"status":503,"message":"unknown model"}`, ""},
		// Unknown failures stay unnamed.
		{"signal: killed", ""},
		{"Grok output ended before the turn completed", ""},
		{`{"code":"server_error","message":"internal"}`, ""},
	} {
		if got := ClassifyFailureCode(tc.message); got != tc.code {
			t.Errorf("ClassifyFailureCode(%q) = %q, want %q", tc.message, got, tc.code)
		}
	}
}

// None of the named model and content failures improve when the same run is started again.
func TestNamedFailuresAreNotRetriedAutomatically(t *testing.T) {
	for _, message := range []string{
		"Model not found: grok-9",
		"The model did not answer within 300s, the headless retry deadline",
		"Prompt is too long",
		"Output blocked by content filtering policy",
	} {
		if got := ClassifyFailure(message); got != FailurePermanent {
			t.Errorf("ClassifyFailure(%q) = %q, want permanent", message, got)
		}
	}
	for _, code := range []string{
		FailureCodeModelUnavailable, FailureCodeThinkingLevelUnsupported, FailureCodeModelUnresponsive,
		FailureCodeContextExhausted, FailureCodeContentFiltered,
	} {
		if got := FailureKindForCode(code); got != FailurePermanent {
			t.Errorf("FailureKindForCode(%q) = %q, want permanent", code, got)
		}
	}
	for _, code := range []string{FailureCodeRateLimited, FailureCodeAuthFailed, "worktree_delivery_refused"} {
		if got := FailureKindForCode(code); got != "" {
			t.Errorf("FailureKindForCode(%q) = %q, want empty", code, got)
		}
	}
}

// A provider failure that is also named keeps its provider code.
func TestProviderCodesTakePrecedenceOverNamedFailures(t *testing.T) {
	for msg, want := range map[string]string{
		"HTTP 429: model not found while rate limited":               FailureCodeRateLimited,
		"401 Unauthorized: invalid API key for model grok-4":         FailureCodeAuthFailed,
		"quota exceeded; the model did not answer within 300s":       FailureCodeQuotaExceeded,
		`{"type":"rate_limit_error","message":"prompt is too long"}`: FailureCodeRateLimited,
	} {
		if got := ClassifyFailureCode(msg); got != want {
			t.Errorf("ClassifyFailureCode(%q) = %q, want %q", msg, got, want)
		}
	}
}
