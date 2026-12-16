package alsoasked

import (
	"net/http"
	"time"
)

// ClientOption configures a [Client]; pass them to [NewClient] or
// [NewClientFromEnv].
type ClientOption struct {
	apply func(*settings)
}

// WithEnvironment asserts the API the key belongs to: [NewClient] returns a
// [*ConfigurationError] when the key's prefix names the other one. Tests should
// pass [EnvironmentSandbox], so a live key fails locally. Default: none, the
// environment is inferred from the key.
func WithEnvironment(environment Environment) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.environment, s.environmentSet = environment, true
	}}
}

// WithBaseURL sets the API's base URL: an https origin plus the version path,
// such as https://sandbox.alsoaskedapi.com/v1.1. Plain http is allowed only to
// a loopback host as written: localhost, a four-part 127.x.y.z or [::1]. It
// replaces the base URL the key's prefix picks, and a key with an unrecognised
// prefix is accepted; the environment is still read from a recognised prefix,
// and [WithEnvironment] is still checked against it. Default: from the key's
// prefix.
//
// The URL is never trimmed. After one trailing slash is removed, [NewClient]
// returns a [*ConfigurationError] for a base URL with whitespace or a control
// character anywhere, a backslash anywhere, a path segment of . or ..
// (written or percent-encoded), an empty path, a last path segment of v1 (use
// /v1.1), an empty path segment, userinfo, a query or a fragment (even an
// empty one), an empty or non-ASCII host, or a port that is empty (a trailing
// colon) or outside 1 to 65535. The message never contains the key or the
// userinfo.
func WithBaseURL(baseURL string) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.baseURL, s.baseURLSet = baseURL, true
	}}
}

// WithRequestTimeout sets the time limit of each attempt, measured to the
// response headers; when set, it applies to every request. It must be positive:
// zero or below is a [*ConfigurationError] from [NewClient]. Default: 130
// seconds for a synchronous POST /search, 30 seconds for everything else. A
// value below about 100 seconds makes [Client.PerformSearch] send its POST with
// async and poll, so even a one-term search that finishes sooner returns at the
// next poll, 5, 15 or 35 seconds in. [WithCallRequestTimeout] overrides it for
// one call.
func WithRequestTimeout(timeout time.Duration) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.requestTimeout, s.requestTimeoutSet = timeout, true
	}}
}

// WithMaxRetries sets how many times a request is retried after no response, a
// 5xx status other than 525 and 526, or a non-poll 429; 0 turns those retries
// off, and a negative value is a [*ConfigurationError] from [NewClient].
// idempotency_key_in_progress 409 retries and poll 429 retries don't count.
// Default: 2. [WithCallMaxRetries] overrides it for one call.
func WithMaxRetries(maxRetries int) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.maxRetries, s.maxRetriesSet = maxRetries, true
	}}
}

// WithMaxRetryWait sets the longest 429 Retry-After the SDK sleeps before a
// retry; beyond it the call returns the [ErrRateLimit] error at once. 0 is
// valid, for serverless handlers; a 429 without a usable Retry-After still
// retries with backoff. A negative value is a [*ConfigurationError] from
// [NewClient]. Polls inside PerformSearch and WaitForSearch
// wait out a Retry-After up to the wait timeout instead. Default: 60 seconds.
// [WithCallMaxRetryWait] overrides it for one call.
// Under the defaults a GET or DELETE request blocks for at most about 2.5
// minutes to its last response headers, StartSearch about 2.8 minutes, and
// PerformSearch is also bounded by its wait timeout.
func WithMaxRetryWait(wait time.Duration) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.maxRetryWait, s.maxRetryWaitSet = wait, true
	}}
}

// WithHTTPClient sets the HTTP client used for the transport (TLS, proxy,
// connection pool). The SDK uses a shallow copy with its own CheckRedirect,
// which never follows a redirect, and no Timeout, sharing the Transport and
// Jar; the time limits come from [WithRequestTimeout]. Default: a client on a
// copy of [http.DefaultTransport].
func WithHTTPClient(client *http.Client) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.httpClient = client
	}}
}

// WithUserAgentSuffix appends suffix, after a space, to the User-Agent
// also-asked-go/<version> (go/<version>). It must be printable ASCII: a
// control character (CR and LF included) or a non-ASCII character would split
// or corrupt the header, so [NewClient] returns a [*ConfigurationError].
// Default: none.
func WithUserAgentSuffix(suffix string) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.userAgentSuffix = suffix
	}}
}

// WithLogger sets a hook for human-readable request diagnostics. The SDK calls
// it synchronously with one string per request attempt, retry or response; a
// message never contains the API key or a webhook signing key. Default: none.
// The hook should not panic; the SDK doesn't catch a panic it raises.
func WithLogger(logger func(string)) ClientOption {
	return ClientOption{apply: func(s *settings) {
		s.logger = logger
	}}
}

// RequestOption configures one call: [WithCallRequestTimeout],
// [WithCallMaxRetries], [WithCallMaxRetryWait] or [WithWaitTimeout].
type RequestOption struct {
	apply func(*callSettings)
}

// WaitOption is the option type of [WithWaitTimeout]. It is an alias of
// [RequestOption], so every call option works on every method.
type WaitOption = RequestOption

// callSettings are what a call's options record.
type callSettings struct {
	requestTimeout    time.Duration
	requestTimeoutSet bool
	maxRetries        int
	maxRetriesSet     bool
	maxRetryWait      time.Duration
	maxRetryWaitSet   bool
	waitTimeout       time.Duration
	waitTimeoutSet    bool
}

// waitTimeoutOr returns the wait timeout, or def when none was set.
func (s callSettings) waitTimeoutOr(def time.Duration) time.Duration {
	if s.waitTimeoutSet {
		return s.waitTimeout
	}
	return def
}

// WithCallRequestTimeout overrides [WithRequestTimeout] for one call: it
// applies to every attempt, retry and poll of the call. It must be positive; a
// zero or negative value is an [*InvalidArgumentError] naming
// WithCallRequestTimeout, and nothing is sent. Default: the client's
// [WithRequestTimeout] or its default.
func WithCallRequestTimeout(timeout time.Duration) RequestOption {
	return RequestOption{apply: func(s *callSettings) {
		s.requestTimeout, s.requestTimeoutSet = timeout, true
	}}
}

// WithCallMaxRetries overrides [WithMaxRetries] for one call: it applies to
// every attempt and retry of the call. 0 turns those retries off; a negative
// value is an [*InvalidArgumentError] naming WithCallMaxRetries, and nothing
// is sent. Default: the client's [WithMaxRetries] or its default.
func WithCallMaxRetries(maxRetries int) RequestOption {
	return RequestOption{apply: func(s *callSettings) {
		s.maxRetries, s.maxRetriesSet = maxRetries, true
	}}
}

// WithCallMaxRetryWait overrides [WithMaxRetryWait] for one call: it applies
// to every 429 the call waits out. 0 is valid; a negative value is an
// [*InvalidArgumentError] naming WithCallMaxRetryWait, and nothing is sent.
// Default: the client's [WithMaxRetryWait] or its default.
func WithCallMaxRetryWait(wait time.Duration) RequestOption {
	return RequestOption{apply: func(s *callSettings) {
		s.maxRetryWait, s.maxRetryWaitSet = wait, true
	}}
}

// WithWaitTimeout sets the overall time limit of [Client.PerformSearch] and
// [Client.WaitForSearch], measured from the start of the call and including
// reading the final body. Once the search ID is known, a wait that runs out
// returns a [*SearchWaitTimeoutError]. Before that, it returns a
// [*SearchOutcomeUnknownError] after an ambiguous attempt, the 429's
// [*APIError] matching [ErrRateLimit] when it ends a 429 sleep, and an
// [*APITimeoutError] otherwise.
//
// WaitForSearch's first GET isn't capped by it, so 0 is valid: WaitForSearch
// reads the search once and returns it if it is complete, or a
// [*SearchWaitTimeoutError] at once. A negative timeout is an
// [*InvalidArgumentError] and nothing is sent. A value below about 100 seconds
// makes [Client.PerformSearch] send its POST with async and poll, as a
// [WithRequestTimeout] does. Default: 20 minutes.
func WithWaitTimeout(timeout time.Duration) WaitOption {
	return WaitOption{apply: func(s *callSettings) {
		s.waitTimeout, s.waitTimeoutSet = timeout, true
	}}
}

// applyCallOptions applies a call's options and validates them.
func applyCallOptions(opts []RequestOption) (callSettings, error) {
	var s callSettings
	for _, opt := range opts {
		if opt.apply != nil {
			opt.apply(&s)
		}
	}
	switch {
	case s.requestTimeoutSet && s.requestTimeout <= 0:
		return s, invalidArgument("WithCallRequestTimeout", "WithCallRequestTimeout must be a duration above zero.")
	case s.maxRetriesSet && s.maxRetries < 0:
		return s, invalidArgument("WithCallMaxRetries", "WithCallMaxRetries must be zero or more.")
	case s.maxRetryWaitSet && s.maxRetryWait < 0:
		return s, invalidArgument("WithCallMaxRetryWait", "WithCallMaxRetryWait must be zero or more.")
	case s.waitTimeoutSet && s.waitTimeout < 0:
		return s, invalidArgument("WithWaitTimeout", "WithWaitTimeout must be zero or more.")
	}
	return s, nil
}

// WebhookOption configures [VerifyWebhook] and [VerifyWebhookRequest].
type WebhookOption struct {
	apply func(*webhookSettings)
}

// webhookSettings are what the webhook options record.
type webhookSettings struct {
	maxBodyBytes    int64
	maxBodyBytesSet bool
	// now is the clock the tolerance check reads.
	now func() time.Time
}

// WithMaxBodyBytes sets the body cap of [VerifyWebhookRequest]: past it the
// read stops and the call returns a [*WebhookBodyTooLargeError].
// [VerifyWebhook] has no cap, because the caller already holds the body.
// [VerifyWebhookRequest] rejects a negative value with an
// [*InvalidArgumentError]. Default: 1 GiB (1073741824 bytes).
func WithMaxBodyBytes(maxBodyBytes int64) WebhookOption {
	return WebhookOption{apply: func(s *webhookSettings) {
		s.maxBodyBytes, s.maxBodyBytesSet = maxBodyBytes, true
	}}
}
