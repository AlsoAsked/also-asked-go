package alsoasked

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"
)

// Client is an AlsoAsked API client. Create one with [NewClient] or
// [NewClientFromEnv] and share it: it is immutable and safe for concurrent use.
//
// Every API call takes a [context.Context] first. Cancelling it, or its
// deadline
// passing, ends the call and its sleeps and polls; it neither stops nor refunds
// a search the server already has, and a generated idempotency key is lost
// unless you read it from the error or passed your own.
type Client struct {
	_ [0]func() // Not comparable.

	// cfg is a pointer, so printing a client shows no configuration, the key included.
	cfg      *config
	http     *http.Client
	ownsHTTP bool
	errs     *requestErrors
	loop     *retryLoop
	closed   atomic.Bool
	active   atomic.Int64
}

// NewClient returns a client for apiKey. The key's prefix picks the API:
// aa-live- the live API, aa-sandbox- the sandbox. [WithBaseURL] turns base-URL
// inference and the prefix check off; the environment is still inferred from a
// recognised prefix and checked against [WithEnvironment].
//
// It returns a [*ConfigurationError] for an empty key, a key with whitespace,
// control characters or any character outside printable ASCII, an unknown
// prefix without [WithBaseURL], a base URL that [WithBaseURL] refuses, a
// [WithEnvironment] that doesn't match the key, a [WithRequestTimeout] of zero
// or below, a negative [WithMaxRetries] or [WithMaxRetryWait], or a
// [WithUserAgentSuffix] that isn't printable ASCII. No error message contains
// the key.
func NewClient(apiKey string, opts ...ClientOption) (*Client, error) {
	cfg, err := newConfig(apiKey, opts)
	if err != nil {
		return nil, err
	}
	return clientFromConfig(cfg), nil
}

// clientFromConfig builds the client around validated configuration.
func clientFromConfig(cfg *config) *Client {
	client, owns := newHTTPClient(cfg.httpClient)
	errs := &requestErrors{now: cfg.seams.now, apiKey: cfg.apiKey}
	return &Client{
		cfg:      cfg,
		http:     client,
		ownsHTTP: owns,
		errs:     errs,
		loop:     &retryLoop{transport: &transport{cfg: cfg, client: client}, errs: errs, seams: &cfg.seams},
	}
}

// NewClientFromEnv returns a client for the key in ALSOASKED_API_KEY. A
// non-empty ALSOASKED_BASE_URL acts as [WithBaseURL], untrimmed, and a
// WithBaseURL in opts wins over it, so ALSOASKED_BASE_URL is then not read.
// Errors are those of [NewClient], or a [*ConfigurationError] when
// ALSOASKED_API_KEY is unset. The key is never read from the environment
// anywhere else.
func NewClientFromEnv(opts ...ClientOption) (*Client, error) {
	apiKey := environmentValue(apiKeyVariable)
	if apiKey == "" {
		return nil, configurationError("The environment variable " + apiKeyVariable +
			" is not set. Create a key at https://alsoasked.com/developer/keys.")
	}
	var given settings
	for _, opt := range opts {
		if opt.apply != nil {
			opt.apply(&given)
		}
	}
	if !given.baseURLSet {
		if baseURL := environmentValue(baseURLVariable); baseURL != "" {
			WithBaseURL(baseURL).apply(&given)
		}
	}
	cfg, err := newConfigFromSettings(apiKey, &given)
	if err != nil {
		return nil, err
	}
	return clientFromConfig(cfg), nil
}

// newHTTPClient returns the client the SDK sends with: a shallow copy of the
// injected one with its own CheckRedirect and no Timeout, sharing its Transport
// and Jar, or a client on a copy of the default transport. owns says that the
// SDK created the connection pool.
func newHTTPClient(injected *http.Client) (client *http.Client, owns bool) {
	if injected != nil {
		clone := *injected
		clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		clone.Timeout = 0
		return &clone, false
	}
	client = &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	//nolint:forbidigo // The SDK's own client starts from a copy of the default transport.
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		client.Transport = base.Clone()
		return client, true
	}
	client.Transport = http.DefaultTransport //nolint:forbidigo // The default transport isn't an *http.Transport.
	return client, false
}

// Environment returns the API the client talks to: the one the key's prefix
// names, or the one [WithEnvironment] set. It is "" for a custom base URL when
// neither says.
func (c *Client) Environment() Environment {
	return c.cfg.environment
}

// Close releases the idle connections of the HTTP client the SDK created. It
// never closes a client passed with [WithHTTPClient]. Calling it is optional.
// After Close, every call returns a [*ConfigurationError] that says the client
// is closed, and sends nothing, with an injected client too. A call already in
// progress finishes; when the last in-flight call ends, Close closes the owned
// client's idle connections.
func (c *Client) Close() error {
	c.closed.Store(true)
	if c.ownsHTTP && c.active.Load() == 0 {
		c.http.CloseIdleConnections()
	}
	return nil
}

// beginCall records an in-flight call and returns the function that ends it.
// When Close was called while a call was in progress, ending the last one
// closes the owned client's idle connections.
func (c *Client) beginCall() func() {
	c.active.Add(1)
	return func() {
		if c.active.Add(-1) == 0 && c.closed.Load() && c.ownsHTTP {
			c.http.CloseIdleConnections()
		}
	}
}

// ensureOpen returns the closed client's error, so a call after Close sends
// nothing.
func (c *Client) ensureOpen() error {
	if c.closed.Load() {
		return configurationError("The client is closed; create a new client to send requests.")
	}
	return nil
}

// ctxBound returns the context's deadline as a bound on the clock seam, or nil.
func (c *Client) ctxBound(ctx context.Context) *bound {
	if deadline, ok := ctx.Deadline(); ok {
		return newBoundAt(c.cfg.seams.now, deadline)
	}
	return nil
}

// newSpec returns a request with the client's limits for whatever the call
// doesn't set.
func (c *Client) newSpec(ctx context.Context, method, path string) *requestSpec {
	timeout := requestTimeoutOther
	if c.cfg.requestTimeout > 0 {
		timeout = c.cfg.requestTimeout
	}
	return &requestSpec{
		method:           method,
		path:             path,
		requestTimeout:   timeout,
		timeoutIsDefault: c.cfg.requestTimeout == 0,
		maxRetries:       c.cfg.maxRetries,
		maxRetryWait:     c.cfg.maxRetryWait,
		ctxBound:         c.ctxBound(ctx),
	}
}

// GetAccount returns the account the API key belongs to (GET /account).
//
// Worst case under the defaults: about 2.5 minutes to the last response headers
// (three attempts with backoff or 429 sleeps); reading the body adds time that
// only the body inactivity limit bounds. Bound the call with ctx.
func (c *Client) GetAccount(ctx context.Context, opts ...RequestOption) (*Account, error) {
	if err := c.ensureOpen(); err != nil {
		return nil, err
	}
	done := c.beginCall()
	defer done()
	out, err := c.loop.request(ctx, c.newSpec(ctx, http.MethodGet, "/account"))
	if err != nil {
		return nil, err
	}
	return decodeBody(c.errs, out, "", readAccount)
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
	if err := c.ensureOpen(); err != nil {
		return nil, err
	}
	done := c.beginCall()
	defer done()
	spec := c.newSpec(ctx, http.MethodGet, "/search")
	var query string
	if page != 0 {
		query = "?page=" + strconv.Itoa(page)
	}
	if count != 0 {
		separator := "?"
		if query != "" {
			separator = "&"
		}
		query += separator + "count=" + strconv.Itoa(count)
	}
	spec.query = query
	out, err := c.loop.request(ctx, spec)
	if err != nil {
		return nil, err
	}
	return decodeBody(c.errs, out, "", readPage)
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
//
// Worst case under the defaults: about 2.5 minutes to each page's last response
// headers, and no total bound; bound the walk with ctx.
func (c *Client) IterateSearches(
	ctx context.Context, page, count int, opts ...RequestOption,
) iter.Seq2[*SearchSummary, error] {
	if page == 0 {
		page = 1
	}
	if count == 0 {
		count = iterateSearchesCount
	}
	return func(yield func(*SearchSummary, error) bool) {
		seen := make(map[string]struct{})
		for current := page; ; current++ {
			results, err := c.iteratePage(ctx, current, count, opts)
			if err != nil {
				yield(nil, err)
				return
			}
			if !yieldNew(results, seen, yield) || len(results) == 0 || len(results) < count {
				return
			}
		}
	}
}

// yieldNew yields the searches of a page that aren't in seen yet, and adds
// them; it returns false once yield does.
func yieldNew(results []SearchSummary, seen map[string]struct{}, yield func(*SearchSummary, error) bool) bool {
	for i := range results {
		if _, duplicate := seen[results[i].ID]; duplicate {
			continue
		}
		seen[results[i].ID] = struct{}{}
		if !yield(&results[i], nil) {
			return false
		}
	}
	return true
}

// iteratePage reads one page of IterateSearches. A 429 that ends the call
// carries the page to resume from.
func (c *Client) iteratePage(ctx context.Context, page, count int, opts []RequestOption) ([]SearchSummary, error) {
	result, err := c.ListSearches(ctx, page, count, opts...)
	if err != nil {
		if apiErr, ok := errors.AsType[*APIError](err); ok && errors.Is(err, ErrRateLimit) {
			apiErr.Page = page
		}
		return nil, err
	}
	return result.Results, nil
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
	if err := c.ensureOpen(); err != nil {
		return nil, err
	}
	done := c.beginCall()
	defer done()
	if err := validateSearchID(searchID); err != nil {
		return nil, err
	}
	out, err := c.loop.request(ctx, c.newSpec(ctx, http.MethodGet, searchPath(searchID)))
	if err != nil {
		return nil, err
	}
	return decodeBody(c.errs, out, "", readSearch)
}

// DeleteSearch deletes a search from the search history (DELETE /search/{id})
// and returns the response's metadata, which callers may ignore. A search that
// isn't in the search history is an [*APIError] matching [ErrNotFound].
//
// Worst case under the defaults: about 2.5 minutes to the last response
// headers. Bound the call with ctx.
func (c *Client) DeleteSearch(ctx context.Context, searchID string, opts ...RequestOption) (*ResponseMeta, error) {
	if err := c.ensureOpen(); err != nil {
		return nil, err
	}
	done := c.beginCall()
	defer done()
	if err := validateSearchID(searchID); err != nil {
		return nil, err
	}
	spec := c.newSpec(ctx, http.MethodDelete, searchPath(searchID))
	spec.deleteSearchID = searchID
	out, err := c.loop.request(ctx, spec)
	if err != nil {
		return nil, err
	}
	return out.meta, nil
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
// two or more, or a ctx deadline, [WithRequestTimeout] or [WithWaitTimeout]
// below about 100 seconds, are sent with async and polled. It returns the
// complete search, which can hold failed queries, or an error.
//
// terms is a non-empty ordered list; the SDK never trims, deduplicates or
// rewrites terms. The server trims whitespace and invisible characters at the
// start and end of each term, so send trimmed terms, or trim them before
// matching [Query.Term] to your terms. Identical terms are sent as given, and
// the server refuses them with an [*APIError] matching [ErrValidation] on
// terms. options may be nil.
//
// No usable response from POST /search after an ambiguous attempt is a
// [*SearchOutcomeUnknownError]: the search may have been created and charged.
// To get it without paying twice, call PerformSearch again with the same terms
// in the same order, the same options and SearchOptions.IdempotencyKey set to
// the error's IdempotencyKey, before its RetryBefore. A wait that runs out is a
// [*SearchWaitTimeoutError]; call [Client.WaitForSearch] with its SearchID
// rather than performing the search again.
//
// Any other error that carries a SearchID, such as a poll's 500 or a lost
// connection, means the POST created and charged the search. These errors
// have Retryable false whatever their type, and their message says to call
// [Client.WaitForSearch] with that SearchID. A typed not_found is the
// exception: it says the search is gone, so it has no such advice. The error's
// IdempotencyKey is the key the search was sent with.
//
// A poll's typed 500 still matches [ErrServer], so a retry loop must check
// Retryable or SearchID, never only [errors.Is] with ErrServer. A poll's 429 is
// waited out, so a time limit that cuts the wait is a
// [*SearchWaitTimeoutError].
func (c *Client) PerformSearch(
	ctx context.Context, terms []string, options *SearchOptions, opts ...WaitOption,
) (*Search, error) {
	return c.performOrStart(ctx, terms, options, true, opts)
}

// StartSearch costs one credit per unique term without stored results at depth
// 1 or 2, and four at depth 3; with Fresh, every term is charged. On the
// sandbox every term costs sandbox credits, and terms that become equal only
// after the server's trimming count once; identical terms are refused.
//
// StartSearch creates a search with async (POST /search) and returns at once:
// the search isn't complete. Get the outcome from a webhook or
// [Client.WaitForSearch]. terms is a non-empty ordered list, sent as given: the
// SDK never trims it, and the server trims whitespace and invisible characters
// at the start and end of each term, so send trimmed terms, or trim them before
// matching [Query.Term] to your terms. Identical terms get an [*APIError]
// matching [ErrValidation]. options may be nil. [WithWaitTimeout] doesn't
// apply: StartSearch has no wait limit.
//
// No usable response from POST /search after an ambiguous attempt is a
// [*SearchOutcomeUnknownError]: the search may have been created and charged.
// To get it without paying twice, call StartSearch or PerformSearch again with
// the same terms in the same order, the same options and
// SearchOptions.IdempotencyKey set to the error's IdempotencyKey, before its
// RetryBefore: StartSearch returns the search at once, PerformSearch replays it
// and waits for it, which is what the error's message advises.
//
// Worst case under the defaults: about 2.8 minutes to the last response
// headers, the 15-second budget of an idempotency_key_in_progress 409 included.
// Any other 409 is never retried. When ctx's deadline ends the call, the error
// is a [*SearchOutcomeUnknownError] after an ambiguous attempt, the 429's
// [*APIError] when it ends a 429 sleep, and an [*APITimeoutError] otherwise.
func (c *Client) StartSearch(
	ctx context.Context, terms []string, options *SearchOptions, opts ...RequestOption,
) (*Search, error) {
	return c.performOrStart(ctx, terms, options, false, nil)
}

// searchRequest is the validated input of PerformSearch and StartSearch.
type searchRequest struct {
	terms       []string
	key         string
	waitTimeout time.Duration
}

// validateSearch checks the inputs of a search call before anything is sent:
// the terms, then the idempotency key (generated when the caller gave none),
// the coordinates and, for a call that waits, the wait timeout.
func (c *Client) validateSearch(
	terms []string, options *SearchOptions, wait bool, waitOpts []WaitOption,
) (searchRequest, error) {
	values, err := validateTerms(terms)
	if err != nil {
		return searchRequest{}, err
	}
	key := options.IdempotencyKey
	if key == "" {
		key = c.cfg.seams.newKey()
	}
	if keyErr := validateIdempotencyKey(key); keyErr != nil {
		return searchRequest{}, keyErr
	}
	if coordinatesErr := validateCoordinates(options.Coordinates); coordinatesErr != nil {
		return searchRequest{}, coordinatesErr
	}
	request := searchRequest{terms: values, key: key}
	if wait {
		settings, waitErr := waitLimit(waitOpts)
		if waitErr != nil {
			return searchRequest{}, waitErr
		}
		request.waitTimeout = settings.timeoutOr(waitTimeoutDefault)
	}
	return request, nil
}

// performOrStart is PerformSearch with wait, StartSearch without.
func (c *Client) performOrStart(
	ctx context.Context, terms []string, options *SearchOptions, wait bool, waitOpts []WaitOption,
) (*Search, error) {
	if err := c.ensureOpen(); err != nil {
		return nil, err
	}
	done := c.beginCall()
	defer done()
	if options == nil {
		options = &SearchOptions{}
	}
	request, err := c.validateSearch(terms, options, wait, waitOpts)
	if err != nil {
		return nil, err
	}
	values, key := request.terms, request.key
	now := c.cfg.seams.now
	state := startState(key, copySearchInputs(values, options), now(), !wait || len(values) > 1)
	state.performing = wait
	waitBound := newBound(now, request.waitTimeout)

	spec := c.newSpec(ctx, http.MethodPost, "/search")
	spec.body = searchBody(state.inputs)
	spec.idempotencyKey = key
	spec.search = &searchCall{state: state, asyncDecider: c.asyncDecider(waitBound, spec.ctxBound)}
	if wait {
		// StartSearch has no wait bound: maxRetries, maxRetryWait and its 409 budget bound it.
		spec.waitBound = waitBound
		if len(values) == 1 && c.cfg.requestTimeout == 0 {
			spec.requestTimeout = requestTimeoutSyncPost
		}
	} else {
		spec.search.conflictBound = newBound(now, startSearchConflictBudget)
	}
	out, err := c.loop.request(ctx, spec)
	if err != nil {
		return nil, err
	}
	search, finished, err := c.startedSearch(out, state, wait)
	if err != nil || finished {
		return search, err
	}
	return c.wait(ctx, search.ID, state, waitBound, false)
}

// asyncDecider decides whether a POST asks for async: whenever a limit it can
// read is below the server's synchronous wait plus a margin.
func (*Client) asyncDecider(waitBound, ctxBound *bound) func(time.Duration) bool {
	const threshold = serverSynchronousWait + asyncFirstMargin
	return func(timeToHeaders time.Duration) bool {
		return timeToHeaders < threshold || waitBound.remaining() < threshold ||
			(ctxBound != nil && ctxBound.remaining() < threshold)
	}
}

// WaitForSearch polls an existing search until it is complete (GET
// /search/{id}): the first GET at once, then gaps of 5, 10, 20 and 40 seconds
// after the previous response arrives, then every 60 seconds, up to
// [WithWaitTimeout] (20 minutes by default) or ctx's deadline. A deleted search
// is a [*SearchDeletedError], a missing one an [*APIError] matching
// [ErrNotFound], and a wait that runs out a [*SearchWaitTimeoutError] with the
// last search seen.
// The first GET is read even with a [WithWaitTimeout] of 0, unless ctx has
// already ended; then no request is sent. It is the call to make after a
// [Client.PerformSearch] error that carries a SearchID: the search exists, so
// don't perform it again, except a typed not_found, which means the search is
// gone.
func (c *Client) WaitForSearch(ctx context.Context, searchID string, opts ...WaitOption) (*Search, error) {
	if err := c.ensureOpen(); err != nil {
		return nil, err
	}
	done := c.beginCall()
	defer done()
	if err := validateSearchID(searchID); err != nil {
		return nil, err
	}
	settings, err := waitLimit(opts)
	if err != nil {
		return nil, err
	}
	now := c.cfg.seams.now
	state := resumeState(searchID, now())
	return c.wait(ctx, searchID, state, newBound(now, settings.timeoutOr(waitTimeoutDefault)), true)
}

// NewIdempotencyKey returns a new random idempotency key (a UUID v4 from the
// operating system's random source). Create it before the call and store it, so
// your own retry, a queue redelivery or a cron re-run can pass it again in
// SearchOptions.IdempotencyKey. It sends no request and works after
// [Client.Close].
func (c *Client) NewIdempotencyKey() string {
	return c.cfg.seams.newKey()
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
