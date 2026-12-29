package api

import (
	"errors"
	"fmt"
	"strings"
)

// TokenLimitError represents an API error due to exceeding model token limits.
type TokenLimitError struct {
	RequestedTokens int
	MaxTokens       int
	Message         string
}

func (e *TokenLimitError) Error() string {
	return e.Message
}

// IsTokenLimitError checks if an error is a token limit error.
func IsTokenLimitError(err error) bool {
	var tlErr *TokenLimitError
	return errors.As(err, &tlErr)
}

// ParseTokenLimitError attempts to parse a token limit error from API response.
// It handles various provider error message formats.
func ParseTokenLimitError(body string) *TokenLimitError {
	bodyLower := strings.ToLower(body)

	// Check for token limit related keywords
	hasTokenLimit := strings.Contains(bodyLower, "token limit") ||
		(strings.Contains(bodyLower, "exceeded") && strings.Contains(bodyLower, "token")) ||
		strings.Contains(bodyLower, "context length") ||
		strings.Contains(bodyLower, "maximum context") ||
		strings.Contains(bodyLower, "too large") ||
		strings.Contains(bodyLower, "too long") ||
		strings.Contains(bodyLower, "context window")

	if !hasTokenLimit {
		return nil
	}

	err := &TokenLimitError{
		Message: body,
	}

	// Try to extract token numbers from common patterns:
	// "exceeded model token limit: 262144 (requested: 876782)"
	// "maximum context length: 128000, requested: 150000"
	// "This model's maximum context length is 128000 tokens..."
	// "requested 150000, maximum 128000 tokens"

	// Pattern 1: "limit: X (requested: Y)"
	if idx := strings.Index(bodyLower, "limit:"); idx != -1 {
		rest := body[idx+6:]
		if maxTokens, ok := extractNumber(rest); ok {
			err.MaxTokens = maxTokens
		}
	}

	// Pattern 2: "requested: X" or "requested X"
	if idx := strings.Index(bodyLower, "requested"); idx != -1 {
		rest := body[idx+9:]
		// Skip optional colon or space
		rest = strings.TrimLeft(rest, ": ")
		if requested, ok := extractNumber(rest); ok {
			err.RequestedTokens = requested
		}
	}

	// Pattern 3: "maximum context length is X" or "maximum is X"
	if idx := strings.Index(bodyLower, "maximum context length is"); idx != -1 {
		rest := body[idx+25:]
		if maxTokens, ok := extractNumber(rest); ok {
			err.MaxTokens = maxTokens
		}
	} else if idx := strings.Index(bodyLower, "maximum is"); idx != -1 {
		rest := body[idx+10:]
		if maxTokens, ok := extractNumber(rest); ok {
			err.MaxTokens = maxTokens
		}
	}

	// Pattern 4: Look for numbers before "tokens" word
	if err.MaxTokens == 0 || err.RequestedTokens == 0 {
		tokensIdx := strings.Index(bodyLower, "tokens")
		if tokensIdx > 0 {
			// Search for numbers in the text
			var numbers []int
			for i := 0; i < len(body); {
				if body[i] >= '0' && body[i] <= '9' {
					if num, ok := extractNumber(body[i:]); ok {
						numbers = append(numbers, num)
						// Skip past this number
						for i < len(body) && body[i] >= '0' && body[i] <= '9' {
							i++
						}
						continue
					}
				}
				i++
			}
			// If we found exactly 2 numbers, assume first is max, second is requested
			// This handles "requested X, maximum Y" patterns
			if len(numbers) == 2 {
				if err.MaxTokens == 0 {
					err.MaxTokens = numbers[0]
				}
				if err.RequestedTokens == 0 {
					err.RequestedTokens = numbers[1]
				}
			} else if len(numbers) >= 2 {
				// For more numbers, use the last two (most likely to be the relevant ones)
				if err.RequestedTokens == 0 {
					err.RequestedTokens = numbers[len(numbers)-1]
				}
				if err.MaxTokens == 0 {
					err.MaxTokens = numbers[len(numbers)-2]
				}
			}
		}
	}

	return err
}

// FailoverReason classifies API errors for smart recovery routing.
type FailoverReason int

const (
	ReasonUnknown         FailoverReason = iota
	ReasonAuth                           // transient auth error (invalid/expired key)
	ReasonAuthPermanent                  // permanent auth failure
	ReasonBilling                        // billing/payment issue
	ReasonRateLimit                      // 429 rate limited
	ReasonOverloaded                     // 529 or provider overloaded
	ReasonServerError                    // 5xx server errors
	ReasonTimeout                        // 408 or timeout in body
	ReasonContextOverflow                // token/context limit exceeded
	ReasonPayloadTooLarge                // request body too large (non-token)
	ReasonModelNotFound                  // requested model does not exist
	ReasonPolicyBlocked                  // content policy violation
	ReasonFormatError                    // malformed request
	ReasonConflict                       // 409: the request itself is refused; retrying it cannot succeed
)

var failoverReasonNames = [...]string{
	"Unknown",
	"Auth",
	"AuthPermanent",
	"Billing",
	"RateLimit",
	"Overloaded",
	"ServerError",
	"Timeout",
	"ContextOverflow",
	"PayloadTooLarge",
	"ModelNotFound",
	"PolicyBlocked",
	"FormatError",
	"Conflict",
}

func (r FailoverReason) String() string {
	if int(r) < len(failoverReasonNames) {
		return failoverReasonNames[r]
	}
	return "Unknown"
}

// RecoveryAction indicates what to do for a given error.
type RecoveryAction int

const (
	ActionRetry           RecoveryAction = iota // retry with backoff
	ActionRotateKey                             // try a different API key
	ActionFallbackModel                         // fall back to an alternate model
	ActionCompressContext                       // compress/truncate context and retry
	ActionAbort                                 // non-recoverable, stop immediately
)

var recoveryActionNames = [...]string{
	"Retry",
	"RotateKey",
	"FallbackModel",
	"CompressContext",
	"Abort",
}

func (a RecoveryAction) String() string {
	if int(a) < len(recoveryActionNames) {
		return recoveryActionNames[a]
	}
	return "Retry"
}

// ClassifyError determines the FailoverReason from an HTTP status and response body.
func ClassifyError(statusCode int, body string) FailoverReason {
	bodyLower := strings.ToLower(body)

	switch {
	case (statusCode == 401 || statusCode == 403) &&
		(strings.Contains(bodyLower, "billing") || strings.Contains(bodyLower, "payment")):
		return ReasonBilling

	case statusCode == 402:
		// Payment required: no retry adds credit to the account. As "unknown" it
		// was retried for minutes without a word.
		return ReasonBilling

	case statusCode == 401 || statusCode == 403:
		// The credential itself is rejected (invalid, expired, or forbidden).
		// That is PERMANENT: no retry, cooldown, or key rotation can make a
		// rejected key valid again. Classifying it as transient (ReasonAuth →
		// ActionRotateKey) hid real outages behind cooldowns and the opaque
		// "all providers failed" collapse — fail fast instead.
		return ReasonAuthPermanent

	case statusCode == 429 && strings.Contains(bodyLower, "limit exhausted"):
		// A used-up plan (Z.ai code 1310, "Weekly/Monthly Limit Exhausted. Your
		// limit will reset at ..."): it comes back in days, not seconds. Retrying
		// it only hid the message and its reset time.
		return ReasonBilling

	case statusCode == 429:
		return ReasonRateLimit

	case statusCode == 529:
		return ReasonOverloaded

	case statusCode == 500 || statusCode == 502 || statusCode == 503 || statusCode == 504:
		return ReasonServerError

	case statusCode == 408:
		return ReasonTimeout

	case statusCode == 409:
		// A conflict refuses THIS request: the identical retry gets the
		// identical refusal, so status wins over any body keywords (a
		// refusal that mentions overload or timeout is still terminal).
		return ReasonConflict

	case (statusCode == 400 || statusCode == 413) && hasTokenLimitKeywords(bodyLower):
		return ReasonContextOverflow

	case statusCode == 404 && strings.Contains(bodyLower, "model"):
		return ReasonModelNotFound

	case statusCode == 400 &&
		(strings.Contains(bodyLower, "policy") || strings.Contains(bodyLower, "content")):
		return ReasonPolicyBlocked

	case strings.Contains(bodyLower, "overloaded"):
		return ReasonOverloaded

	case strings.Contains(bodyLower, "timeout"):
		return ReasonTimeout

	default:
		return ReasonUnknown
	}
}

// hasTokenLimitKeywords checks for token/context limit related keywords.
func hasTokenLimitKeywords(bodyLower string) bool {
	return strings.Contains(bodyLower, "token limit") ||
		strings.Contains(bodyLower, "context length") ||
		strings.Contains(bodyLower, "maximum context") ||
		strings.Contains(bodyLower, "too large") ||
		strings.Contains(bodyLower, "too long") ||
		strings.Contains(bodyLower, "context window") ||
		(strings.Contains(bodyLower, "exceeded") && strings.Contains(bodyLower, "token"))
}

// RecommendedAction returns the best recovery action for a given reason.
func (r FailoverReason) RecommendedAction() RecoveryAction {
	switch r {
	case ReasonAuth:
		return ActionRotateKey
	case ReasonAuthPermanent, ReasonBilling, ReasonConflict:
		return ActionAbort
	case ReasonRateLimit, ReasonOverloaded, ReasonServerError, ReasonTimeout:
		return ActionRetry
	case ReasonContextOverflow:
		return ActionCompressContext
	case ReasonModelNotFound:
		return ActionFallbackModel
	case ReasonPolicyBlocked, ReasonFormatError:
		return ActionAbort
	default:
		return ActionRetry
	}
}

// ClassifiedError wraps an API error with classification metadata.
type ClassifiedError struct {
	Reason     FailoverReason
	Action     RecoveryAction
	StatusCode int
	Body       string
}

func (e *ClassifiedError) Error() string {
	return fmt.Sprintf("API error %d [%s → %s]: %s",
		e.StatusCode, e.Reason, e.Action, truncateBody(e.Body, 200))
}

// truncateBody truncates a string for error display.
func truncateBody(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

// IsClassifiedError checks if an error is a ClassifiedError.
func IsClassifiedError(err error) bool {
	var ce *ClassifiedError
	return errors.As(err, &ce)
}

// AuthError is the operator-facing PERMANENT authentication failure: the
// provider rejected the configured credential (HTTP 401/403). It names the
// provider, the status, and a last-4 key fingerprint so a stale key is
// identifiable in seconds — and it never contains full key material.
type AuthError struct {
	Provider    string // human-readable provider name, e.g. "deepseek"
	StatusCode  int    // HTTP status (401/403); 0 when unknown
	Fingerprint string // KeyFingerprint of the rejected credential
}

func (e *AuthError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("provider %q: %d authentication failed (key %s)",
			e.Provider, e.StatusCode, e.Fingerprint)
	}
	return fmt.Sprintf("provider %q: authentication failed (key %s)",
		e.Provider, e.Fingerprint)
}

// Unwrap lets errors.As still see the underlying classification
// (ReasonAuthPermanent → ActionAbort) for recovery routing.
func (e *AuthError) Unwrap() error {
	return &ClassifiedError{
		Reason:     ReasonAuthPermanent,
		Action:     ActionAbort,
		StatusCode: e.StatusCode,
	}
}

// NewAuthError builds a permanent auth failure for a provider credential.
// apiKey is used ONLY to derive the last-4 fingerprint; it is never stored
// or printed.
func NewAuthError(provider string, statusCode int, apiKey string) *AuthError {
	return &AuthError{
		Provider:    provider,
		StatusCode:  statusCode,
		Fingerprint: KeyFingerprint(apiKey),
	}
}

// KeyFingerprint returns an ellipsis plus the last four characters of key —
// enough to identify WHICH configured key failed without exposing the secret.
// Keys of four characters or fewer are not fingerprinted at all: showing
// their "last 4" would print the whole key.
func KeyFingerprint(key string) string {
	if key == "" {
		return "(no key)"
	}
	if len(key) <= 4 {
		return "…"
	}
	return "…" + key[len(key)-4:]
}

// IsPermanentAuthError reports whether err is a permanent provider
// authentication failure (HTTP 401/403): the credential itself is rejected.
// Permanent failures must fail fast — never retried, never cooled down,
// never rotated, never collapsed into a generic fallback message.
func IsPermanentAuthError(err error) bool {
	if err == nil {
		return false
	}
	var authErr *AuthError
	if errors.As(err, &authErr) {
		return true
	}
	var ce *ClassifiedError
	if errors.As(err, &ce) {
		return ce.Reason == ReasonAuthPermanent
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode == 401 || apiErr.StatusCode == 403
	}
	return false
}

// IsTransientError reports whether err is a TRANSIENT provider failure —
// 429 rate limit, provider overload, 5xx, or a network/timeout error — the
// only failures that justify cooldown, retry, and rotation. Permanent
// failures (401/403 auth, billing, policy) return false.
func IsTransientError(err error) bool {
	if err == nil {
		return false
	}
	var ce *ClassifiedError
	if errors.As(err, &ce) {
		switch ce.Reason {
		case ReasonRateLimit, ReasonOverloaded, ReasonServerError, ReasonTimeout:
			return true
		default:
			return false
		}
	}
	var authErr *AuthError
	if errors.As(err, &authErr) {
		return false
	}
	// Legacy string matching for unclassified errors (network errors, raw
	// status text from non-classifying code paths).
	return isTransientError(err)
}

// extractNumber extracts the first integer from a string.
func extractNumber(s string) (int, bool) {
	// Skip non-digit characters
	i := 0
	for i < len(s) && (s[i] < '0' || s[i] > '9') {
		i++
	}
	if i >= len(s) {
		return 0, false
	}

	// Parse the number
	num := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		num = num*10 + int(s[i]-'0')
		i++
	}

	return num, num > 0
}
