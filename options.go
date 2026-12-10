package alsoasked

import (
	"net/http"
	"time"
)

// ClientOption configures a [Client]; pass them to [NewClient] or
// [NewClientFromEnv].
type ClientOption struct {
	_ [0]func() // The option's setting comes with the first real body.
}

// WithEnvironment asserts the API the key belongs to: [NewClient] returns a
// [*ConfigurationError] when the key's prefix names the other one. Tests should
// pass [EnvironmentSandbox], so a live key fails locally. Default: none, the
// environment is inferred from the key.
func WithEnvironment(environment Environment) ClientOption {
	panic(notImplemented)
}

// WithBaseURL sets the API's base URL: an https origin plus the version path,
// such as https://sandbox.alsoaskedapi.com/v1.1. Plain http is allowed only to
// a loopback host. It turns off the key-prefix inference and check. Default:
// from the key's prefix.
func WithBaseURL(baseURL string) ClientOption {
	panic(notImplemented)
}

// WithRequestTimeout sets the time limit of each attempt, measured to the
// response headers; when set, it applies to every request. Default: 130 seconds
// for a synchronous POST /search, 30 seconds for everything else.
func WithRequestTimeout(timeout time.Duration) ClientOption {
	panic(notImplemented)
}

// WithMaxRetries sets how many times a request is retried after no response, a
// 5xx or a 429; 0 turns retries off. idempotency_key_in_progress 409 retries
// don't count. Default: 2.
func WithMaxRetries(maxRetries int) ClientOption {
	panic(notImplemented)
}

// WithMaxRetryWait sets the longest 429 Retry-After the SDK sleeps before a
// retry; beyond it the call returns the [ErrRateLimit] error at once. 0 is
// valid, for serverless handlers. Polls inside PerformSearch and WaitForSearch
// wait out a Retry-After up to the wait timeout instead. Default: 60 seconds.
// Under the defaults a call blocks for at most about 2.5 minutes to its last
// response headers (4.2 for a one-term PerformSearch's POST).
func WithMaxRetryWait(wait time.Duration) ClientOption {
	panic(notImplemented)
}

// WithHTTPClient sets the HTTP client used for the transport (TLS, proxy,
// connection pool). The SDK uses a shallow copy with its own CheckRedirect,
// which never follows a redirect, and no Timeout, sharing the Transport and
// Jar; the time limits come from [WithRequestTimeout]. Default: a client on a
// copy of [http.DefaultTransport].
func WithHTTPClient(client *http.Client) ClientOption {
	panic(notImplemented)
}

// WithUserAgentSuffix appends suffix, after a space, to the User-Agent
// also-asked-go/<version> (go/<version>). Default: none.
func WithUserAgentSuffix(suffix string) ClientOption {
	panic(notImplemented)
}

// RequestOption configures one call. No options exist yet; the type is there so
// options can be added without changing any method's signature.
type RequestOption struct {
	_ [0]func() // No options exist yet.
}

// WaitOption configures the wait calls, [Client.PerformSearch] and
// [Client.WaitForSearch]. No other method takes one.
type WaitOption struct {
	_ [0]func() // The option's setting comes with the first real body.
}

// WithWaitTimeout sets the overall time limit of [Client.PerformSearch] and
// [Client.WaitForSearch], measured from the start of the call and including
// reading the final body; the call then returns a [*SearchWaitTimeoutError] (or
// a [*SearchOutcomeUnknownError] before the search ID is known). Default: 20
// minutes.
func WithWaitTimeout(timeout time.Duration) WaitOption {
	panic(notImplemented)
}

// WebhookOption configures [VerifyWebhook] and [VerifyWebhookRequest].
type WebhookOption struct {
	_ [0]func() // The option's setting comes with the first real body.
}

// WithMaxBodyBytes sets the body cap of [VerifyWebhookRequest]: past it the
// read stops and the call returns a [*WebhookBodyTooLargeError].
// [VerifyWebhook] has no cap, because the caller already holds the body.
// Default: 1 GiB (1073741824 bytes).
func WithMaxBodyBytes(maxBodyBytes int64) WebhookOption {
	panic(notImplemented)
}
