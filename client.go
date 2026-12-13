package alsoasked

import (
	"context"
	"iter"
)

// Client is an AlsoAsked API client. Create one with [NewClient] or
// [NewClientFromEnv] and share it: it is immutable and safe for concurrent use.
//
// Every method takes a [context.Context] first. Cancelling it, or its deadline
// passing, ends the call and its sleeps and polls; it neither stops nor refunds
// a search the server already has, and a generated idempotency key is lost
// unless you read it from the error or passed your own.
type Client struct {
	_ [0]func() // Not comparable; the configuration comes with the first real body.
}

// NewClient returns a client for apiKey. The key's prefix picks the API:
// aa-live- the live API, aa-sandbox- the sandbox. [WithBaseURL] turns that
// inference and the prefix check off.
//
// It returns a [*ConfigurationError] for an empty key, a key with whitespace,
// control characters or any character outside printable ASCII, an unknown
// prefix without [WithBaseURL], a base URL that [WithBaseURL] refuses, a
// [WithEnvironment] that doesn't match the key, a [WithRequestTimeout] of zero
// or below, a negative [WithMaxRetries] or [WithMaxRetryWait], or a
// [WithUserAgentSuffix] that isn't printable ASCII. No error message contains
// the key.
func NewClient(apiKey string, opts ...ClientOption) (*Client, error) {
	panic(notImplemented)
}

// NewClientFromEnv returns a client for the key in ALSOASKED_API_KEY. A
// non-empty ALSOASKED_BASE_URL acts as [WithBaseURL], untrimmed, and a
// WithBaseURL in opts wins over it, so ALSOASKED_BASE_URL is then not read.
// Errors are those of [NewClient]. The key is never read from the environment
// anywhere else.
func NewClientFromEnv(opts ...ClientOption) (*Client, error) {
	panic(notImplemented)
}

// Environment returns the API the client talks to: the one the key's prefix
// names, or the one [WithEnvironment] set. It is "" for a custom base URL when
// neither says.
func (c *Client) Environment() Environment {
	panic(notImplemented)
}

// Close releases the idle connections of the HTTP client the SDK created. It
// never closes a client passed with [WithHTTPClient]. Calling it is optional.
// After Close, every call returns a [*ConfigurationError] that says the client
// is closed, and sends nothing, with an injected client too.
func (c *Client) Close() error {
	panic(notImplemented)
}

// GetAccount returns the account the API key belongs to (GET /account).
//
// Worst case under the defaults: about 2.5 minutes to the last response headers
// (three attempts with backoff or 429 sleeps); reading the body adds time that
// only the body inactivity limit bounds. Bound the call with ctx.
func (c *Client) GetAccount(ctx context.Context, opts ...RequestOption) (*Account, error) {
	panic(notImplemented)
}

// ListSearches returns one page of the search history, newest first (GET
// /search). page counts from 1 and count is 1 to 100; a zero leaves the input
// out, so the server's defaults apply: page 1 and 10 searches. The page's
// Meta.RateLimit paces a long walk; [Client.IterateSearches] walks the whole
// history.
//
// Worst case under the defaults: about 2.5 minutes to the last response
// headers. Bound the call with ctx.
func (c *Client) ListSearches(ctx context.Context, page, count int, opts ...RequestOption) (*SearchPage, error) {
	panic(notImplemented)
}

// IterateSearches yields every search in the search history, newest first,
// deleted ones included ([SearchSummary.IsDeleted]). It starts at page (0 means
// 1) and requests count searches per page (0 means 100), skips searches it has
// already yielded, and stops on an empty or short page.
//
// A 429 is slept out up to [WithMaxRetryWait], like every call; beyond it the
// iterator yields an [*APIError] matching [ErrRateLimit] whose Page is the page
// to resume from, and stops. Items carry no Meta: to pace a large walk, use
// [Client.ListSearches].
func (c *Client) IterateSearches(
	ctx context.Context, page, count int, opts ...RequestOption,
) iter.Seq2[*SearchSummary, error] {
	panic(notImplemented)
}

// GetSearch returns a search with its queries (GET /search/{id}). searchID must
// be a non-empty run of ASCII letters and digits; otherwise it returns an
// [*InvalidArgumentError] and sends nothing. A search that isn't in the search
// history is an [*APIError] matching [ErrNotFound].
//
// Worst case under the defaults: about 2.5 minutes to the last response
// headers. A large search's body can take longer to read, which only ctx
// bounds.
func (c *Client) GetSearch(ctx context.Context, searchID string, opts ...RequestOption) (*Search, error) {
	panic(notImplemented)
}

// DeleteSearch deletes a search from the search history (DELETE /search/{id})
// and returns the response's metadata, which callers may ignore. A search that
// isn't in the search history is an [*APIError] matching [ErrNotFound].
//
// Worst case under the defaults: about 2.5 minutes to the last response
// headers. Bound the call with ctx.
func (c *Client) DeleteSearch(ctx context.Context, searchID string, opts ...RequestOption) (*ResponseMeta, error) {
	panic(notImplemented)
}

// PerformSearch costs one credit per unique term without stored results at
// depth 1 or 2, and four at depth 3; with Fresh, every term is charged. On the
// sandbox every term costs sandbox credits, and terms that become equal only
// after the server's trimming count once; identical terms are refused.
//
// PerformSearch creates a search (POST /search) and waits until it is complete,
// unlike the API's operation of the same name: typically 15 to 30 seconds, and
// up to 20 minutes ([WithWaitTimeout]). In a web request, use
// [Client.StartSearch] and a webhook instead. One term is sent synchronously;
// two or more, or a ctx deadline below about 100 seconds, are sent with async
// and polled. It returns the complete search, which can hold failed queries, or
// an error.
//
// terms is a non-empty ordered list; the SDK never trims, deduplicates or
// rewrites terms. Identical terms are sent as given, and the server refuses
// them with an [*APIError] matching [ErrValidation] on terms. options may be
// nil.
//
// No usable response from POST /search after an ambiguous attempt is a
// [*SearchOutcomeUnknownError]: the search may have been created and charged.
// To get it without paying twice, call PerformSearch again with the same terms
// in the same order, the same options and SearchOptions.IdempotencyKey set to
// the error's IdempotencyKey, before its RetryBefore. A wait that runs out is a
// [*SearchWaitTimeoutError]; call [Client.WaitForSearch] with its SearchID
// rather than performing the search again.
func (c *Client) PerformSearch(
	ctx context.Context, terms []string, options *SearchOptions, opts ...WaitOption,
) (*Search, error) {
	panic(notImplemented)
}

// StartSearch costs one credit per unique term without stored results at depth
// 1 or 2, and four at depth 3; with Fresh, every term is charged. On the
// sandbox every term costs sandbox credits, and terms that become equal only
// after the server's trimming count once; identical terms are refused.
//
// StartSearch creates a search with async (POST /search) and returns at once:
// the search isn't complete. Get the outcome from a webhook or
// [Client.WaitForSearch]. terms is a non-empty ordered list, sent as given:
// identical terms get an [*APIError] matching [ErrValidation]. options may be
// nil. [WithWaitTimeout] doesn't apply: StartSearch has no wait limit.
//
// No usable response from POST /search after an ambiguous attempt is a
// [*SearchOutcomeUnknownError]: the search may have been created and charged.
// To get it without paying twice, call StartSearch again with the same terms in
// the same order, the same options and SearchOptions.IdempotencyKey set to the
// error's IdempotencyKey, before its RetryBefore.
//
// Worst case under the defaults: about 2.8 minutes to the last response
// headers, the 15-second budget of an idempotency_key_in_progress 409 included.
// Any other 409 is never retried. When ctx's deadline ends the call, the error
// is a [*SearchOutcomeUnknownError] after an ambiguous attempt, the 429's
// [*APIError] when it ends a 429 sleep, and an [*APITimeoutError] otherwise.
func (c *Client) StartSearch(
	ctx context.Context, terms []string, options *SearchOptions, opts ...RequestOption,
) (*Search, error) {
	panic(notImplemented)
}

// WaitForSearch polls an existing search until it is complete (GET
// /search/{id}): 5, 15, 35 and 75 seconds after the call starts, then every 60
// seconds, up to [WithWaitTimeout] (20 minutes by default) or ctx's deadline. A
// deleted search is a [*SearchDeletedError], a missing one an [*APIError]
// matching [ErrNotFound], and a wait that runs out a [*SearchWaitTimeoutError]
// with the last search seen. The first GET is always sent and read, even with a
// [WithWaitTimeout] of 0.
func (c *Client) WaitForSearch(ctx context.Context, searchID string, opts ...WaitOption) (*Search, error) {
	panic(notImplemented)
}

// NewIdempotencyKey returns a new random idempotency key (a UUID v4 from the
// operating system's random source). Create it before the call and store it, so
// your own retry, a queue redelivery or a cron re-run can pass it again in
// SearchOptions.IdempotencyKey.
func (c *Client) NewIdempotencyKey() string {
	panic(notImplemented)
}

// SearchOptions are the optional inputs of [Client.PerformSearch] and
// [Client.StartSearch]. A nil pointer field, or an empty Language or Region,
// leaves the input out, so the server's default applies; a nil *SearchOptions
// leaves them all out. A pointer field set to 0 or false sends that value.
type SearchOptions struct {
	// Language is the search language. Server default: en ([LanguageEn]).
	Language Language `json:"language,omitzero"`
	// Region is the search region. Server default: us ([RegionUS]).
	Region Region `json:"region,omitzero"`
	// Depth is the number of levels of questions, 1 to 3; depth 3 costs four
	// credits per term. nil leaves the input out, and new(3) sends 3 (new with a
	// value needs Go 1.26). Server default: 2.
	Depth *int `json:"depth,omitzero"`
	// Fresh refetches every term instead of using stored results, and charges every
	// term; new(true) turns it on. nil leaves the input out, and new(false) sends
	// false. Server default: false.
	Fresh *bool `json:"fresh,omitzero"`
	// NotifyWebhooks sends the search's webhook events; new(false) turns them off
	// (new with a value needs Go 1.26). Server default: true.
	NotifyWebhooks *bool `json:"notify_webhooks,omitzero"`
	// Coordinates make the search from that place. Server default: none.
	Coordinates *Coordinates `json:"coordinates,omitzero"`
	// IdempotencyKey is the key POST /search is sent with; "" makes the SDK
	// generate one per call. Pass a stored key for your own retries, a queue
	// redelivery or a cron re-run: a resend with the same terms in the same order
	// within 24 hours returns the search the key created without charging again. A
	// key reused for a different search gets an [*APIError] matching
	// [ErrIdempotencyKeyMismatch]. It is 1 to 255 visible ASCII characters, without
	// space, ", comma or backslash.
	IdempotencyKey string `json:"idempotency_key,omitzero"`
}
