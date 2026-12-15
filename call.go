package alsoasked

import (
	"net/http"
	"time"
)

// bound is a limit on the time a call may take, read from the clock seam. A
// nil *bound is no limit.
type bound struct {
	now func() time.Time
	end time.Time
}

// newBound returns a bound that ends d after now.
func newBound(now func() time.Time, d time.Duration) *bound {
	return &bound{now: now, end: now().Add(max(0, d))}
}

// newBoundAt returns a bound that ends at end.
func newBoundAt(now func() time.Time, end time.Time) *bound {
	return &bound{now: now, end: end}
}

// remaining returns the time left, never below zero.
func (b *bound) remaining() time.Duration {
	if b == nil {
		return 0
	}
	return max(0, b.end.Sub(b.now()))
}

// expired reports whether no time is left; a nil bound never expires.
func (b *bound) expired() bool {
	return b != nil && b.remaining() <= 0
}

// outcome is a successful response, its metadata and the exchange that got it.
type outcome struct {
	reply    *reply
	meta     *ResponseMeta
	exchange *exchange
}

// searchState is what one search call keeps across its POST and its wait.
type searchState struct {
	// idempotencyKey is the key the POST sent; "" for a wait on a search the
	// caller already has.
	idempotencyKey string
	inputs         SearchInputs
	firstSentAt    time.Time
	// asyncFirst is whether the first POST asks for async: a start, or a search
	// of several terms.
	asyncFirst bool
	// performing is whether PerformSearch owns the call: a poll error it
	// raises carries the search ID, so it is never retryable and says the
	// search was created. WaitForSearch's isn't.
	performing     bool
	searchID       string
	ambiguous      bool
	replayed       bool
	lastSearch     *Search
	lastMeta       *ResponseMeta
	lastRetryAfter *time.Duration
	lastIdentity   *requestIdentity
}

// startState is the state of a call that POSTs a search.
func startState(key string, inputs SearchInputs, firstSentAt time.Time, asyncFirst bool) *searchState {
	return &searchState{idempotencyKey: key, inputs: inputs, firstSentAt: firstSentAt, asyncFirst: asyncFirst}
}

// resumeState is the state of a call that only waits for a search that exists.
func resumeState(searchID string, firstSentAt time.Time) *searchState {
	return &searchState{searchID: searchID, firstSentAt: firstSentAt}
}

// remember records who the request was, for an error raised later.
func (s *searchState) remember(identity *requestIdentity) {
	s.lastIdentity = identity
}

// rememberResponse records the metadata and identity of the last response.
func (s *searchState) rememberResponse(
	meta *ResponseMeta, identity *requestIdentity, retryAfter *time.Duration,
) {
	s.lastMeta = meta
	s.lastRetryAfter = retryAfter
	s.lastIdentity = identity
}

// started records the search a POST created or replayed.
func (s *searchState) started(search *Search, meta *ResponseMeta, retryAfter *time.Duration) {
	s.searchID = search.ID
	s.lastSearch = search
	s.lastMeta = meta
	s.lastRetryAfter = retryAfter
	s.replayed = meta.Replayed
}

// polled records the search a poll read.
func (s *searchState) polled(search *Search, meta *ResponseMeta, retryAfter *time.Duration) {
	s.lastSearch = search
	s.lastMeta = meta
	s.lastRetryAfter = retryAfter
}

// searchCall is what only a search's POST or poll needs on top of a plain
// request.
type searchCall struct {
	state *searchState
	// poll is true for a poll of a running search.
	poll bool
	// conflictBound is the budget for 409 responses to a StartSearch POST.
	conflictBound *bound
	// asyncDecider decides from an attempt's time to headers whether the POST
	// asks for async.
	asyncDecider func(timeToHeaders time.Duration) bool
}

// wantsAsync reports whether an attempt's POST asks for async.
func (c *searchCall) wantsAsync(timeToHeaders time.Duration) bool {
	return c.state.asyncFirst || c.state.ambiguous || (c.asyncDecider != nil && c.asyncDecider(timeToHeaders))
}

// requestSpec is what a caller asks the transport to send: fixed before the
// first attempt.
type requestSpec struct {
	method string
	// path is the path after the base URL, without the query.
	path string
	// query is the query string with its leading ?, or "".
	query string
	// body builds the JSON body for an attempt; nil for a request without one.
	body           func(async bool) ([]byte, error)
	idempotencyKey string
	// requestTimeout is the time to headers of each attempt.
	requestTimeout time.Duration
	// timeoutIsDefault is whether requestTimeout is the default, which the SDK
	// shortens for an async POST.
	timeoutIsDefault bool
	maxRetries       int
	maxRetryWait     time.Duration
	// waitBound is the wait-timeout bound of a PerformSearch, WaitForSearch or poll.
	waitBound *bound
	// ctxBound is the context's deadline on the clock seam, if it has one.
	ctxBound *bound
	// firstAttemptUnbounded is whether the first attempt ignores the wait bound:
	// the first GET of WaitForSearch.
	firstAttemptUnbounded bool
	// search is the search POST or poll this request is, or nil.
	search *searchCall
	// deleteSearchID is the search a DELETE removes, which a retried DELETE
	// confirms with one GET.
	deleteSearchID string
}

// pendingPost is the unresolved search POST of an exchange.
type pendingPost struct {
	state *searchState
	key   string
}

// exchange is one logical request's retry state, owned by the retry loop that
// sends the spec.
type exchange struct {
	spec          *requestSpec
	requestIDs    []string
	rayIDs        []string
	attemptNumber int
	retryNumber   int
	// rateLimitStreak counts the 429s in a row at the end of the responses so
	// far; the backoff of a poll's 429 grows with it, since a poll's 429 spends
	// no retry.
	rateLimitStreak     int
	conflictAttempt     int
	sawUncertainFailure bool
	lastAttemptAt       time.Time
	lastResponseAt      time.Time
	// lastReply is the request's last response, whole or not.
	lastReply *reply
	// lastSent is what the last attempt produced.
	lastSent *sent
}

// attemptWaitBound is the wait bound of the attempt about to be sent: none for
// the first attempt of a request whose first attempt the wait timeout doesn't
// cap.
func (e *exchange) attemptWaitBound() *bound {
	if e.spec.firstAttemptUnbounded && e.attemptNumber <= 1 {
		return nil
	}
	return e.spec.waitBound
}

func (e *exchange) isPost() bool {
	return e.spec.method == http.MethodPost
}

func (e *exchange) isPoll() bool {
	return e.spec.search != nil && e.spec.search.poll
}

func (e *exchange) searchState() *searchState {
	if e.spec.search == nil {
		return nil
	}
	return e.spec.search.state
}

// searchKnown reports whether the request is a poll of PerformSearch, whose
// errors carry the search ID of a search that was created and charged.
func (e *exchange) searchKnown() bool {
	state := e.searchState()
	return state != nil && state.performing && e.isPoll() && state.searchID != ""
}

// knownSentence is the sentence that such an error's message holds before its
// request-ID sentence, preceded by a space; "" for any other request.
func (e *exchange) knownSentence() string {
	if !e.searchKnown() {
		return ""
	}
	return searchKnownSentence(e.searchState().searchID)
}

// searchID returns the search ID this request is about, when known.
func (e *exchange) searchID() string {
	if state := e.searchState(); state != nil {
		return state.searchID
	}
	return ""
}

// ambiguousPost returns the search POST whose outcome is unknown, or nil.
func (e *exchange) ambiguousPost() *pendingPost {
	state := e.searchState()
	if state == nil || !e.isPost() || !state.ambiguous || e.spec.idempotencyKey == "" {
		return nil
	}
	return &pendingPost{state: state, key: e.spec.idempotencyKey}
}

// identity returns the facts that identify this request in an error message.
func (e *exchange) identity() *requestIdentity {
	return &requestIdentity{
		requestIDs:     append([]string(nil), e.requestIDs...),
		rayIDs:         append([]string(nil), e.rayIDs...),
		method:         e.spec.method,
		path:           e.spec.path,
		lastResponseAt: e.lastResponseAt,
		lastAttemptAt:  e.lastAttemptAt,
	}
}

// replayedFor reports whether r is a search POST replay. Only the POST
// /search response reads Idempotent-Replayed; a poll carries the POST's value,
// and every other call reports false.
func (e *exchange) replayedFor(r *reply) bool {
	if e.spec.search == nil {
		return false
	}
	if e.isPost() {
		return r != nil && isReplayed(r)
	}
	if e.spec.search.poll {
		return e.spec.search.state.replayed
	}
	return false
}

// record records a response: its request and Ray IDs, and the response itself
// as the request's last.
func (e *exchange) record(r *reply) {
	e.lastReply = r
	if r.status == http.StatusTooManyRequests {
		e.rateLimitStreak++
	} else {
		e.rateLimitStreak = 0
	}
	if id := r.identifier("X-Request-Id"); id != "" {
		e.requestIDs = append(e.requestIDs, id)
	}
	if id := r.observedRayID(); id != "" {
		e.rayIDs = append(e.rayIDs, id)
	}
}

// useRetry spends one retry; it returns false, with nothing spent, when
// maxRetries retries have been used already.
func (e *exchange) useRetry() bool {
	if e.retryNumber >= e.spec.maxRetries {
		return false
	}
	e.retryNumber++
	return true
}

// markAmbiguous marks a POST as having an unknown outcome.
func (e *exchange) markAmbiguous() {
	if e.isPost() {
		if state := e.searchState(); state != nil {
			state.ambiguous = true
		}
	}
}
