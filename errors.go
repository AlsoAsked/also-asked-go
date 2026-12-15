package alsoasked

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// The sentinels match an [*APIError] by its error type with [errors.Is]. Match
// the error with [errors.As] or [errors.AsType] on *APIError to read its
// fields. Matching is by the body's type whatever the HTTP status, except any
// 429, which matches only [ErrRateLimit].
var (
	// ErrAuthentication matches a missing_api_key or api_access_disabled 401 and an
	// invalid_api_key 403: check the API key, and that API access is on for the
	// account.
	ErrAuthentication = errors.New("alsoasked: authentication failed")
	// ErrInsufficientPlan matches an insufficient_plan 402: the plan has no API
	// access.
	ErrInsufficientPlan = errors.New("alsoasked: insufficient plan")
	// ErrInsufficientCredits matches an insufficient_credits 402: buy credits, or
	// wait for the plan's to reset.
	ErrInsufficientCredits = errors.New("alsoasked: insufficient credits")
	// ErrBadRequest matches an invalid_body 400: the request body wasn't valid
	// JSON.
	ErrBadRequest = errors.New("alsoasked: bad request")
	// ErrNotFound matches a not_found 404: the search isn't in the search history.
	ErrNotFound = errors.New("alsoasked: not found")
	// ErrUnknownEndpoint matches an unknown_endpoint 404: no endpoint at the path,
	// for example a base URL without /v1.1.
	ErrUnknownEndpoint = errors.New("alsoasked: unknown endpoint")
	// ErrMethodNotAllowed matches a method_not_allowed 405; [APIError.Allow] holds
	// the Allow header.
	ErrMethodNotAllowed = errors.New("alsoasked: method not allowed")
	// ErrValidation matches a validation 422; [APIError.FieldErrors] names the
	// inputs.
	ErrValidation = errors.New("alsoasked: validation failed")
	// ErrIdempotencyKeyMismatch matches an idempotency_key_mismatch 422: the key
	// was used for a different search. Use a new key.
	ErrIdempotencyKeyMismatch = errors.New("alsoasked: idempotency key mismatch")
	// ErrRateLimit matches a rate_limit_exceeded response and any 429, whatever
	// its body; [APIError.RetryAfter] says how long to wait.
	ErrRateLimit = errors.New("alsoasked: rate limit exceeded")
	// ErrServer matches an internal_server 500: the request created no charged
	// search, or its incomplete terms were set to error and refunded. The
	// exception is an error from [Client.PerformSearch] whose SearchID is set:
	// the search exists and was charged, so it still matches ErrServer, but its
	// Retryable is false, and you call [Client.WaitForSearch] with that SearchID
	// instead of performing the search again. A retry loop must check Retryable
	// or SearchID, never only [errors.Is] with ErrServer.
	ErrServer = errors.New("alsoasked: server error")
)

// sentinelByType maps each error type the API sends to the sentinel
// [APIError.Is] matches.
var sentinelByType = map[string]error{
	"missing_api_key":          ErrAuthentication,
	"api_access_disabled":      ErrAuthentication,
	"invalid_api_key":          ErrAuthentication,
	"insufficient_plan":        ErrInsufficientPlan,
	"insufficient_credits":     ErrInsufficientCredits,
	"invalid_body":             ErrBadRequest,
	"not_found":                ErrNotFound,
	"unknown_endpoint":         ErrUnknownEndpoint,
	"method_not_allowed":       ErrMethodNotAllowed,
	"validation":               ErrValidation,
	"idempotency_key_mismatch": ErrIdempotencyKeyMismatch,
	"rate_limit_exceeded":      ErrRateLimit,
	"internal_server":          ErrServer,
}

// APIError is an error response from the API, or from Cloudflare, a load
// balancer or nginx in front of it. Match its type with [errors.Is] and the Err
// sentinels; a response with no type or an unknown one matches none of them.
// Any 429 matches [ErrRateLimit] and no other sentinel, whatever its body's
// type, which Type keeps.
//
// A response header that is missing, sent more than once or unusable counts as
// absent: its field is "" or nil.
type APIError struct {
	// Type is the error type, the body's status field when it is a string; "" when
	// the response had none.
	Type string
	// StatusCode is the HTTP status of the last response.
	StatusCode int
	// FieldErrors are a validation 422's errors, with the wire names of the inputs;
	// empty otherwise.
	FieldErrors []FieldError
	// Allow is a 405's Allow header.
	Allow string
	// Page is the page to resume [Client.IterateSearches] from after a 429; 0 for
	// other calls.
	Page int
	// RequestID is the last X-Request-Id seen; "" when no response had one.
	RequestID string
	// RayID is the last CF-Ray header or Cloudflare ray_id seen; "" when no
	// response had one.
	RayID string
	// RequestIDs are every request ID seen, in order.
	RequestIDs []string
	// RayIDs are every Ray ID seen, in order.
	RayIDs []string
	// Attempts is the number of attempts sent.
	Attempts int
	// RetryAfter is the last response's Retry-After, skew-free and clamped to 0
	// to 365 days; nil when it had none or it was unparsable.
	RetryAfter *time.Duration
	// RateLimit is the last response's rate-limit window; nil when any of its
	// headers was missing.
	RateLimit *RateLimit
	// Credits is the last response's X-AlsoAsked-Credits; nil when it had none.
	Credits *int64
	// IdempotencyKey is the key of POST /search and the wait calls; "" for other
	// calls.
	IdempotencyKey string
	// SearchID is the search the call was waiting on; "" when it wasn't known.
	SearchID string
	// ContentType is an untyped response's Content-Type; "" when it had none.
	ContentType string
	// BodyExcerpt is the start of an untyped response's body, at most 500 code
	// points.
	BodyExcerpt string
	// Retryable is true when sending this exact call again is safe: a 429, a typed
	// 500 and other 5xx except 525 and 526. It is false on an error from
	// [Client.PerformSearch] whose SearchID is set, whatever its type: the search
	// was created and charged, and performing it again creates a second one, so
	// call [Client.WaitForSearch] with SearchID instead (IdempotencyKey is the
	// key the search was sent with); a typed not_found is the exception, because
	// the search is gone and waiting again would 404. The errors of
	// [Client.WaitForSearch] keep the value of their type, because waiting again
	// is safe.
	Retryable bool

	// cause is the context deadline that ended a 429 sleep, when the call ended by its
	// context's deadline.
	cause   error
	message string
}

// Error returns the message: what happened, the request IDs, and what to do.
func (e *APIError) Error() string {
	return e.message
}

// Unwrap returns [context.DeadlineExceeded] when the caller's context deadline
// ended a rate-limit sleep, and nil otherwise.
func (e *APIError) Unwrap() error {
	return e.cause
}

// Is reports whether target is the sentinel for the error's type, so
// [errors.Is] with alsoasked.ErrValidation matches; any 429 matches
// [ErrRateLimit] and no other sentinel.
func (e *APIError) Is(target error) bool {
	if e.StatusCode == http.StatusTooManyRequests {
		return target == ErrRateLimit
	}
	sentinel, ok := sentinelByType[e.Type]
	return ok && sentinel == target
}

// ConfigurationError is a bad API key, an unknown key prefix, an environment
// that doesn't match the key, a base URL or option value [NewClient] refuses,
// a webhook signing key that is empty or whose first or last character is a
// space or outside printable ASCII, an option the HTTP stack can't honour, or a
// call on a client after [Client.Close]. Its message never contains a key or a
// base URL's userinfo.
type ConfigurationError struct {
	// RequestID is always "": no request was sent.
	RequestID string
	// RayID is always "": no request was sent.
	RayID string
	// RetryAfter is always nil.
	RetryAfter *time.Duration
	// RateLimit is always nil.
	RateLimit *RateLimit
	// Credits is always nil.
	Credits *int64
	// SearchID is always "".
	SearchID string
	// Retryable is always false: fix the configuration.
	Retryable bool

	message string
}

// Error returns the message, which says what to fix.
func (e *ConfigurationError) Error() string {
	return e.message
}

// InvalidArgumentError is a call argument that failed a local check; nothing
// was sent.
type InvalidArgumentError struct {
	// Argument is the name of the argument, such as terms, searchID, Coordinates or
	// IdempotencyKey.
	Argument string
	// RequestID is always "": no request was sent.
	RequestID string
	// RayID is always "": no request was sent.
	RayID string
	// RetryAfter is always nil.
	RetryAfter *time.Duration
	// RateLimit is always nil.
	RateLimit *RateLimit
	// Credits is always nil.
	Credits *int64
	// SearchID is the search the call was waiting on; "" when it wasn't known.
	SearchID string
	// Retryable is always false: fix the argument.
	Retryable bool

	message string
}

// Error returns the message, which names the argument and what is wrong with
// it.
func (e *InvalidArgumentError) Error() string {
	return e.message
}

// UnexpectedResponseError is a 3xx (redirects are never followed), or a
// complete 2xx body that isn't JSON or doesn't decode: one that starts with a
// UTF-8 byte order mark, has an id that is missing or isn't a JSON string, or
// has a Content-Encoding the SDK can't decode.
type UnexpectedResponseError struct {
	// StatusCode is the HTTP status.
	StatusCode int
	// Location is a 3xx's Location header.
	Location string
	// ContentType is the response's Content-Type.
	ContentType string
	// BodyExcerpt is the start of the body, at most 500 code points.
	BodyExcerpt string
	// RequestID is the last X-Request-Id seen; "" when no response had one.
	RequestID string
	// RayID is the last Ray ID seen; "" when no response had one.
	RayID string
	// RequestIDs are every request ID seen, in order.
	RequestIDs []string
	// RayIDs are every Ray ID seen, in order.
	RayIDs []string
	// Attempts is the number of attempts sent.
	Attempts int
	// RetryAfter is the response's Retry-After; nil when it had none.
	RetryAfter *time.Duration
	// RateLimit is the response's rate-limit window; nil when any of its headers
	// was missing.
	RateLimit *RateLimit
	// Credits is the response's X-AlsoAsked-Credits; nil when it had none.
	Credits *int64
	// IdempotencyKey is the key of POST /search and the wait calls; "" for other
	// calls.
	IdempotencyKey string
	// SearchID is the search the call was waiting on; "" when it wasn't known.
	SearchID string
	// Retryable is always false.
	Retryable bool

	message string
}

// Error returns the message, with the status, the Location of a redirect and
// the request IDs.
func (e *UnexpectedResponseError) Error() string {
	return e.message
}

// APIConnectionError is no response after the retries (a connect failure, a
// reset, a TLS error), or a 2xx body cut off or failing to decompress
// mid-transfer. [*APITimeoutError] is its timeout case. Unwrap returns the HTTP
// stack's error.
type APIConnectionError struct {
	// RequestID is the last X-Request-Id seen; "" when no response had one.
	RequestID string
	// RayID is the last Ray ID seen; "" when no response had one.
	RayID string
	// RequestIDs are every request ID seen, in order.
	RequestIDs []string
	// RayIDs are every Ray ID seen, in order.
	RayIDs []string
	// Attempts is the number of attempts sent.
	Attempts int
	// RetryAfter is the last response's Retry-After; nil when it had none.
	RetryAfter *time.Duration
	// RateLimit is the last response's rate-limit window; nil when there was none.
	RateLimit *RateLimit
	// Credits is the last response's X-AlsoAsked-Credits; nil when there was none.
	Credits *int64
	// IdempotencyKey is the key of POST /search and the wait calls; "" for other
	// calls.
	IdempotencyKey string
	// SearchID is the search the call was waiting on; "" when it wasn't known.
	SearchID string
	// Retryable is true: sending the same call again is safe, except for an
	// error from [Client.PerformSearch] whose SearchID is set, where it is false
	// because the search exists: call [Client.WaitForSearch] instead.
	Retryable bool

	cause   error
	message string
}

// Error returns the message, with the request IDs.
func (e *APIConnectionError) Error() string {
	return e.message
}

// Unwrap returns the HTTP stack's error, such as a [*url.Error].
func (e *APIConnectionError) Unwrap() error {
	return e.cause
}

// APITimeoutError is an [APIConnectionError] whose cause is a time limit:
// [WithRequestTimeout], the body inactivity limit or ctx's deadline expired
// with no response. [errors.As] matches it as *APITimeoutError and, through
// Unwrap, as *APIConnectionError. A call whose ctx deadline had already passed
// before its first attempt sends nothing and returns it with Attempts 0, and
// a message that says no request was sent.
type APITimeoutError struct {
	// APIConnectionError holds the fields the two errors share.
	APIConnectionError
}

// Error returns the message, which names the time limit that expired.
func (e *APITimeoutError) Error() string {
	return e.message
}

// Unwrap returns the embedded [*APIConnectionError], whose Unwrap returns the
// HTTP stack's error, so [errors.As] matches both types and [errors.Is] still
// reaches [context.DeadlineExceeded].
func (e *APITimeoutError) Unwrap() error {
	return &e.APIConnectionError
}

// SearchOutcomeUnknownError means POST /search ended without a usable response
// after an ambiguous attempt: the search may have been created and charged.
// Retryable is false, because a new call generates a new key. To get the search
// without paying twice, call PerformSearch (or StartSearch) again with
// SearchInputs.Terms in the same order, SearchInputs.Options and
// SearchOptions.IdempotencyKey set to IdempotencyKey, before RetryBefore.
//
// It doesn't wrap the last attempt's error, which is Cause: [errors.Is] with
// an Err sentinel and [errors.As] to [*APIError] never match it, so a retry
// loop built on the sentinels can't resend the search without its key.
type SearchOutcomeUnknownError struct {
	// IdempotencyKey is the key the search was sent with; resend with it.
	IdempotencyKey string
	// SearchInputs are the terms and options as sent, never headers.
	SearchInputs SearchInputs
	// FirstSentAt is when the first attempt was sent.
	FirstSentAt time.Time
	// RetryBefore is when the key expires: 24 hours after the first attempt.
	RetryBefore time.Time
	// RequestID is the last X-Request-Id seen; "" when no response had one.
	RequestID string
	// RayID is the last Ray ID seen; "" when no response had one.
	RayID string
	// RequestIDs are every request ID seen, in order.
	RequestIDs []string
	// RayIDs are every Ray ID seen, in order.
	RayIDs []string
	// Attempts is the number of attempts sent.
	Attempts int
	// RetryAfter is the last response's Retry-After; nil when it had none.
	RetryAfter *time.Duration
	// RateLimit is the last response's rate-limit window; nil when there was none.
	RateLimit *RateLimit
	// Credits is the last response's X-AlsoAsked-Credits; nil when there was none.
	Credits *int64
	// SearchID is always "": the search ID is known only from a 2xx.
	SearchID string
	// Retryable is always false: resend with IdempotencyKey instead.
	Retryable bool
	// Cause is the last attempt's error: an [*APIError], an
	// [*UnexpectedResponseError], an [*APIConnectionError] or an
	// [*APITimeoutError]. Unwrap doesn't return it.
	Cause error

	// ctxErr is ctx.Err() when the call ended by its context, else nil.
	ctxErr error

	message string
}

// Error returns the message, which gives the safe resend and RetryBefore.
func (e *SearchOutcomeUnknownError) Error() string {
	return e.message
}

// Unwrap returns [context.Canceled] or [context.DeadlineExceeded] when the call
// ended by its context, and nil otherwise. It never returns Cause.
func (e *SearchOutcomeUnknownError) Unwrap() error {
	if errors.Is(e.ctxErr, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(e.ctxErr, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return nil
}

// SearchWaitTimeoutError means [WithWaitTimeout] or ctx's deadline passed while
// the search was still running. The search is still running: call
// [Client.WaitForSearch] with SearchID, and don't perform it again. Unwrap
// returns [context.DeadlineExceeded] when ctx's deadline ended the wait, so
// [errors.Is] sees it, and nil when [WithWaitTimeout] did. It never returns
// [context.Canceled]: a cancel during a wait isn't this error, the call returns
// ctx's own error.
type SearchWaitTimeoutError struct {
	// SearchID is the search that is still running.
	SearchID string
	// LastSearch is the last state of the search seen; nil when none was read.
	LastSearch *Search
	// IdempotencyKey is the key the search was sent with; "" for WaitForSearch.
	IdempotencyKey string
	// RequestID is the last X-Request-Id seen; "" when no response had one.
	RequestID string
	// RayID is the last Ray ID seen; "" when no response had one.
	RayID string
	// RetryAfter is the last response's Retry-After; nil when it had none.
	RetryAfter *time.Duration
	// RateLimit is the last response's rate-limit window; nil when there was none.
	RateLimit *RateLimit
	// Credits is the last response's X-AlsoAsked-Credits; nil when there was none.
	Credits *int64
	// Retryable is always false: wait for the search instead.
	Retryable bool

	ctxErr  error
	message string
}

// Error returns the message, which says to call WaitForSearch with the search
// ID.
func (e *SearchWaitTimeoutError) Error() string {
	return e.message
}

// Unwrap returns [context.DeadlineExceeded] when the caller's context deadline
// ended the wait, so [errors.Is] sees it, and nil when [WithWaitTimeout] did.
// It never returns [context.Canceled]: a cancel during a wait gives the
// context's own error, not this one.
func (e *SearchWaitTimeoutError) Unwrap() error {
	if errors.Is(e.ctxErr, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return nil
}

// SearchDeletedError means the wait calls saw the search deleted.
type SearchDeletedError struct {
	// SearchID is the deleted search.
	SearchID string
	// IdempotencyKey is the key the search was sent with; "" for WaitForSearch.
	IdempotencyKey string
	// RequestID is the last X-Request-Id seen; "" when no response had one.
	RequestID string
	// RayID is the last Ray ID seen; "" when no response had one.
	RayID string
	// RetryAfter is the last response's Retry-After; nil when it had none.
	RetryAfter *time.Duration
	// RateLimit is the last response's rate-limit window; nil when there was none.
	RateLimit *RateLimit
	// Credits is the last response's X-AlsoAsked-Credits; nil when there was none.
	Credits *int64
	// Retryable is always false.
	Retryable bool

	message string
}

// Error returns the message, which names the search.
func (e *SearchDeletedError) Error() string {
	return e.message
}

// WebhookVerificationError means a webhook delivery failed verification; answer
// it with 401.
type WebhookVerificationError struct {
	// Reason says which check failed.
	Reason WebhookVerificationReason
	// RequestID is always "": webhook deliveries have no request ID.
	RequestID string
	// RayID is always "".
	RayID string
	// RetryAfter is always nil.
	RetryAfter *time.Duration
	// RateLimit is always nil.
	RateLimit *RateLimit
	// Credits is always nil.
	Credits *int64
	// SearchID is always "".
	SearchID string
	// Retryable is always false.
	Retryable bool

	// apiKeyHint is true for a signature mismatch whose signing key doesn't look
	// like a webhook signing key.
	apiKeyHint bool
}

// Error returns the message; for a signature mismatch it gives the usual cause,
// a body that was parsed and serialised again.
func (e *WebhookVerificationError) Error() string {
	return webhookVerificationMessage(e.Reason, e.apiKeyHint)
}

// WebhookMalformedBodyError means an authentic webhook body is empty, not a
// JSON object, or can't be decoded: one that starts with a UTF-8 byte order
// mark, or whose event_id or id isn't a JSON string, included. Answer it with a
// 2xx and log it: a retry rebuilds the same body.
type WebhookMalformedBodyError struct {
	// RequestID is always "": webhook deliveries have no request ID.
	RequestID string
	// RayID is always "".
	RayID string
	// RetryAfter is always nil.
	RetryAfter *time.Duration
	// RateLimit is always nil.
	RateLimit *RateLimit
	// Credits is always nil.
	Credits *int64
	// SearchID is always "".
	SearchID string
	// Retryable is always false.
	Retryable bool
}

// Error returns the message, which says what is wrong with the body.
func (*WebhookMalformedBodyError) Error() string {
	return "The webhook body is authentic but empty, not a JSON object or can't be decoded."
}

// WebhookBodyTooLargeError means [VerifyWebhookRequest] read more than its body
// cap, which it checks before the signature headers; answer it with 413 and log
// it.
type WebhookBodyTooLargeError struct {
	// MaxBodyBytes is the cap that was exceeded.
	MaxBodyBytes int64
	// RequestID is always "": webhook deliveries have no request ID.
	RequestID string
	// RayID is always "".
	RayID string
	// RetryAfter is always nil.
	RetryAfter *time.Duration
	// RateLimit is always nil.
	RateLimit *RateLimit
	// Credits is always nil.
	Credits *int64
	// SearchID is always "".
	SearchID string
	// Retryable is always false.
	Retryable bool
}

// Error returns the message, which gives the cap and [WithMaxBodyBytes].
func (e *WebhookBodyTooLargeError) Error() string {
	return "The webhook body is larger than " + strconv.FormatInt(e.MaxBodyBytes, 10) +
		" bytes. Raise the cap with WithMaxBodyBytes if the delivery is legitimate."
}
