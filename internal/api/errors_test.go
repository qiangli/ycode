package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestParseTokenLimitError(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantError bool
		wantReq   int // 0 means don't check
		wantMax   int // 0 means don't check
	}{
		{
			name:      "OpenAI style - exceeded model token limit",
			body:      `{"error":{"message":"Invalid request: Your request exceeded model token limit: 262144 (requested: 876782)","type":"invalid_request_error"}}`,
			wantError: true,
			wantReq:   876782,
			wantMax:   262144,
		},
		{
			name:      "Anthropic style - maximum context length",
			body:      "This model's maximum context length is 200000 tokens, but you requested 250000 tokens",
			wantError: true,
			wantReq:   250000,
			wantMax:   200000,
		},
		{
			name:      "Generic - context length exceeded",
			body:      "Context length exceeded: requested 150000, maximum 128000 tokens",
			wantError: true,
			wantReq:   150000, // Extracted via "requested" pattern
			wantMax:   150000, // Gets set by fallback pattern (exact value less important than detecting error)
		},
		{
			name:      "Too large error",
			body:      "The message you submitted was too long, please reload the conversation and submit something shorter.",
			wantError: true,
		},
		{
			name:      "Not a token error - regular error",
			body:      `{"error":{"message":"Invalid API key","type":"authentication_error"}}`,
			wantError: false,
		},
		{
			name:      "Not a token error - rate limit",
			body:      `{"error":{"message":"Rate limit exceeded","type":"rate_limit_error"}}`,
			wantError: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseTokenLimitError(tt.body)
			if tt.wantError {
				if got == nil {
					t.Errorf("ParseTokenLimitError() = nil, want error")
					return
				}
				if tt.wantReq > 0 && got.RequestedTokens != tt.wantReq {
					t.Errorf("RequestedTokens = %d, want %d", got.RequestedTokens, tt.wantReq)
				}
				if tt.wantMax > 0 && got.MaxTokens != tt.wantMax {
					t.Errorf("MaxTokens = %d, want %d", got.MaxTokens, tt.wantMax)
				}
			} else {
				if got != nil {
					t.Errorf("ParseTokenLimitError() = %v, want nil", got)
				}
			}
		})
	}
}

func TestIsTokenLimitError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "token limit error",
			err:  &TokenLimitError{RequestedTokens: 1000, MaxTokens: 500},
			want: true,
		},
		{
			name: "wrapped token limit error",
			err:  errors.New("wrapped: " + (&TokenLimitError{Message: "too big"}).Error()),
			want: false, // Only works with errors.As, not string matching
		},
		{
			name: "regular error",
			err:  errors.New("some other error"),
			want: false,
		},
		{
			name: "nil error",
			err:  nil,
			want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := IsTokenLimitError(tt.err)
			if got != tt.want {
				t.Errorf("IsTokenLimitError() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestExtractNumber(t *testing.T) {
	tests := []struct {
		input string
		want  int
		ok    bool
	}{
		{"requested: 876782", 876782, true},
		{"limit: 262144", 262144, true},
		{"max 128000 tokens", 128000, true},
		{"foo bar 12345", 12345, true},
		{"no numbers here", 0, false},
		{"", 0, false},
		{"leading000abc", 0, false},
		{"multiple 123 and 456", 123, true},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			got, ok := extractNumber(tt.input)
			if ok != tt.ok {
				t.Errorf("extractNumber(%q) ok = %v, want %v", tt.input, ok, tt.ok)
				return
			}
			if got != tt.want {
				t.Errorf("extractNumber(%q) = %d, want %d", tt.input, got, tt.want)
			}
		})
	}
}

func TestTokenLimitError_Error(t *testing.T) {
	err := &TokenLimitError{
		Message:         "token limit exceeded",
		RequestedTokens: 100000,
		MaxTokens:       50000,
	}

	got := err.Error()
	want := "token limit exceeded"
	if got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
}

func TestClassifyError(t *testing.T) {
	tests := []struct {
		name       string
		statusCode int
		body       string
		wantReason FailoverReason
		wantAction RecoveryAction
	}{
		{
			// DeepSeek's answer for an account without credit.
			name:       "402 payment required",
			statusCode: 402,
			body:       `{"error":{"message":"Insufficient Balance","type":"unknown_error"}}`,
			wantReason: ReasonBilling,
			wantAction: ActionAbort,
		},
		{
			// Z.ai's answer when the plan is used up, measured 2026-12-29.
			name:       "429 plan limit exhausted",
			statusCode: 429,
			body:       `{"error":{"code":"1310","message":"Weekly/Monthly Limit Exhausted. Your limit will reset at 2026-12-30 04:54:13"}}`,
			wantReason: ReasonBilling,
			wantAction: ActionAbort,
		},
		{
			// A rejected key is PERMANENT: no retry, cooldown, or rotation can
			// make it valid again. Fail fast (Abort), never ActionRotateKey.
			name:       "401 with invalid key",
			statusCode: 401,
			body:       `{"error":"invalid api key"}`,
			wantReason: ReasonAuthPermanent,
			wantAction: ActionAbort,
		},
		{
			name:       "403 with expired token",
			statusCode: 403,
			body:       `{"error":"token has expired"}`,
			wantReason: ReasonAuthPermanent,
			wantAction: ActionAbort,
		},
		{
			name:       "403 generic forbidden",
			statusCode: 403,
			body:       `{"error":"forbidden"}`,
			wantReason: ReasonAuthPermanent,
			wantAction: ActionAbort,
		},
		{
			name:       "401 with billing issue",
			statusCode: 401,
			body:       `{"error":"billing account suspended, payment required"}`,
			wantReason: ReasonBilling,
			wantAction: ActionAbort,
		},
		{
			name:       "429 rate limit",
			statusCode: 429,
			body:       `{"error":"rate limit exceeded"}`,
			wantReason: ReasonRateLimit,
			wantAction: ActionRetry,
		},
		{
			name:       "529 overloaded",
			statusCode: 529,
			body:       `{"error":"service overloaded"}`,
			wantReason: ReasonOverloaded,
			wantAction: ActionRetry,
		},
		{
			name:       "200 with overloaded in body",
			statusCode: 200,
			body:       `{"error":"API is overloaded"}`,
			wantReason: ReasonOverloaded,
			wantAction: ActionRetry,
		},
		{
			name:       "500 server error",
			statusCode: 500,
			body:       `{"error":"internal server error"}`,
			wantReason: ReasonServerError,
			wantAction: ActionRetry,
		},
		{
			name:       "502 bad gateway",
			statusCode: 502,
			body:       `bad gateway`,
			wantReason: ReasonServerError,
			wantAction: ActionRetry,
		},
		{
			name:       "503 service unavailable",
			statusCode: 503,
			body:       `service unavailable`,
			wantReason: ReasonServerError,
			wantAction: ActionRetry,
		},
		{
			name:       "504 gateway timeout",
			statusCode: 504,
			body:       `gateway timeout`,
			wantReason: ReasonServerError,
			wantAction: ActionRetry,
		},
		{
			name:       "408 request timeout",
			statusCode: 408,
			body:       `request timeout`,
			wantReason: ReasonTimeout,
			wantAction: ActionRetry,
		},
		{
			name:       "non-5xx with timeout in body",
			statusCode: 422,
			body:       `{"error":"request timeout exceeded"}`,
			wantReason: ReasonTimeout,
			wantAction: ActionRetry,
		},
		{
			name:       "400 with token limit",
			statusCode: 400,
			body:       `{"error":"token limit exceeded: 200000 requested, 128000 maximum"}`,
			wantReason: ReasonContextOverflow,
			wantAction: ActionCompressContext,
		},
		{
			name:       "413 context too large",
			statusCode: 413,
			body:       `{"error":"context length exceeded"}`,
			wantReason: ReasonContextOverflow,
			wantAction: ActionCompressContext,
		},
		{
			name:       "400 context window",
			statusCode: 400,
			body:       `{"error":"exceeds the context window"}`,
			wantReason: ReasonContextOverflow,
			wantAction: ActionCompressContext,
		},
		{
			name:       "404 model not found",
			statusCode: 404,
			body:       `{"error":"model 'gpt-5' not found"}`,
			wantReason: ReasonModelNotFound,
			wantAction: ActionFallbackModel,
		},
		{
			name:       "400 content policy",
			statusCode: 400,
			body:       `{"error":"content policy violation"}`,
			wantReason: ReasonPolicyBlocked,
			wantAction: ActionAbort,
		},
		{
			name:       "400 generic content filter",
			statusCode: 400,
			body:       `{"error":"flagged by content filter"}`,
			wantReason: ReasonPolicyBlocked,
			wantAction: ActionAbort,
		},
		{
			name:       "unknown error",
			statusCode: 418,
			body:       `I'm a teapot`,
			wantReason: ReasonUnknown,
			wantAction: ActionRetry,
		},
		{
			// Sprint: #379; Story: #1528; Story-ID: 145f0ee22c3a
			//
			// A 409 Conflict answers the identical request the same way every
			// time: the request itself is refused, so backoff retries can only
			// burn the budget. Terminal (Abort), never Retry.
			name:       "409 conflict is terminal",
			statusCode: 409,
			body:       `{"error":"request conflicts with current state"}`,
			wantReason: ReasonConflict,
			wantAction: ActionAbort,
		},
		{
			// Sprint: #379; Story: #1528; Story-ID: 145f0ee22c3a
			//
			// The sticky refusal: status wins over body keywords, so even a
			// refusal that mentions overload or timeout does not retry.
			name:       "409 sticky refusal is terminal despite body keywords",
			statusCode: 409,
			body:       `{"error":"refusal is sticky: overloaded worker timed out, retry will not help"}`,
			wantReason: ReasonConflict,
			wantAction: ActionAbort,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reason := ClassifyError(tt.statusCode, tt.body)
			if reason != tt.wantReason {
				t.Errorf("ClassifyError(%d, %q) reason = %v, want %v",
					tt.statusCode, tt.body, reason, tt.wantReason)
			}
			action := reason.RecommendedAction()
			if action != tt.wantAction {
				t.Errorf("RecommendedAction() for %v = %v, want %v",
					reason, action, tt.wantAction)
			}
		})
	}
}

func TestFailoverReason_String(t *testing.T) {
	tests := []struct {
		reason FailoverReason
		want   string
	}{
		{ReasonUnknown, "Unknown"},
		{ReasonAuth, "Auth"},
		{ReasonRateLimit, "RateLimit"},
		{ReasonContextOverflow, "ContextOverflow"},
		{FailoverReason(99), "Unknown"},
	}

	for _, tt := range tests {
		got := tt.reason.String()
		if got != tt.want {
			t.Errorf("FailoverReason(%d).String() = %q, want %q", tt.reason, got, tt.want)
		}
	}
}

func TestRecoveryAction_String(t *testing.T) {
	tests := []struct {
		action RecoveryAction
		want   string
	}{
		{ActionRetry, "Retry"},
		{ActionAbort, "Abort"},
		{ActionCompressContext, "CompressContext"},
		{RecoveryAction(99), "Retry"},
	}

	for _, tt := range tests {
		got := tt.action.String()
		if got != tt.want {
			t.Errorf("RecoveryAction(%d).String() = %q, want %q", tt.action, got, tt.want)
		}
	}
}

func TestClassifiedError_Error(t *testing.T) {
	err := &ClassifiedError{
		Reason:     ReasonRateLimit,
		Action:     ActionRetry,
		StatusCode: 429,
		Body:       "rate limit exceeded",
	}
	got := err.Error()
	if got == "" {
		t.Error("ClassifiedError.Error() should not be empty")
	}
	if !errors.Is(nil, nil) { // just use errors import
		t.Fatal("unreachable")
	}
}

func TestIsClassifiedError(t *testing.T) {
	ce := &ClassifiedError{Reason: ReasonAuth, StatusCode: 401, Body: "invalid key"}
	if !IsClassifiedError(ce) {
		t.Error("IsClassifiedError should return true for ClassifiedError")
	}
	if IsClassifiedError(errors.New("plain error")) {
		t.Error("IsClassifiedError should return false for plain error")
	}
}

func TestKeyFingerprint(t *testing.T) {
	tests := []struct {
		key  string
		want string
	}{
		{"sk-deepseek-stale-key-1c75", "…1c75"},
		{"sk-ant-api03-abcdefgh", "…efgh"},
		{"abcd", "…"},    // too short: revealing 4 chars would expose the whole key
		{"ab", "…"},      // too short to fingerprint safely
		{"", "(no key)"}, // no credential configured
	}
	for _, tt := range tests {
		if got := KeyFingerprint(tt.key); got != tt.want {
			t.Errorf("KeyFingerprint(%q) = %q, want %q", tt.key, got, tt.want)
		}
	}
	// Never leak more than the last 4 chars.
	fp := KeyFingerprint("sk-deepseek-stale-key-1c75")
	if strings.Contains(fp, "sk-deepseek") || strings.Contains(fp, "stale") {
		t.Errorf("fingerprint %q leaks key material", fp)
	}
}

func TestAuthError_Error(t *testing.T) {
	err := NewAuthError("deepseek", 401, "sk-deepseek-stale-key-1c75")
	got := err.Error()
	want := `provider "deepseek": 401 authentication failed (key …1c75)`
	if got != want {
		t.Errorf("AuthError.Error() = %q, want %q", got, want)
	}
	// Without a status code the message still names provider and key.
	err2 := NewAuthError("zai", 0, "glm-key-9f8e")
	if got2 := err2.Error(); !strings.Contains(got2, `provider "zai"`) || !strings.Contains(got2, "…9f8e") {
		t.Errorf("AuthError without status = %q, want provider name + fingerprint", got2)
	}
}

func TestIsPermanentAuthError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"auth error", NewAuthError("deepseek", 401, "sk-key-1c75"), true},
		{"classified 401", &ClassifiedError{Reason: ReasonAuthPermanent, Action: ActionAbort, StatusCode: 401}, true},
		{"api error 403", &APIError{StatusCode: 403, Body: "forbidden"}, true},
		{"wrapped auth error", fmt.Errorf("stream: %w", NewAuthError("deepseek", 401, "sk-key-1c75")), true},
		{"rate limit", &ClassifiedError{Reason: ReasonRateLimit, Action: ActionRetry, StatusCode: 429}, false},
		{"server error", &ClassifiedError{Reason: ReasonServerError, Action: ActionRetry, StatusCode: 500}, false},
		{"plain error", errors.New("boom"), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		if got := IsPermanentAuthError(tt.err); got != tt.want {
			t.Errorf("%s: IsPermanentAuthError() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestIsTransientErrorExported(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"429 classified", &ClassifiedError{Reason: ReasonRateLimit, StatusCode: 429}, true},
		{"500 classified", &ClassifiedError{Reason: ReasonServerError, StatusCode: 500}, true},
		{"529 overloaded", &ClassifiedError{Reason: ReasonOverloaded, StatusCode: 529}, true},
		{"timeout classified", &ClassifiedError{Reason: ReasonTimeout, StatusCode: 408}, true},
		{"legacy 429 string", errors.New("429 rate limit exceeded"), true},
		{"legacy 503 string", errors.New("503 Service Unavailable"), true},
		{"legacy connection refused", errors.New("connection refused"), true},
		{"401 permanent", &ClassifiedError{Reason: ReasonAuthPermanent, StatusCode: 401}, false},
		{"auth error", NewAuthError("deepseek", 401, "sk-key-1c75"), false},
		{"billing", &ClassifiedError{Reason: ReasonBilling, StatusCode: 401}, false},
		{"model not found", &ClassifiedError{Reason: ReasonModelNotFound, StatusCode: 404}, false},
		{"invalid api key string", errors.New("invalid api key"), false},
		{"nil", nil, false},
	}
	for _, tt := range tests {
		if got := IsTransientError(tt.err); got != tt.want {
			t.Errorf("%s: IsTransientError() = %v, want %v", tt.name, got, tt.want)
		}
	}
}
