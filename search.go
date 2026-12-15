package alsoasked

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/url"
	"time"
	"unicode/utf8"
)

// searchWire is the JSON body of POST /search; omitzero leaves out every input
// the caller didn't set, and sends a set 0 or false.
type searchWire struct {
	Terms          []string `json:"terms"`
	Language       Language `json:"language,omitzero"`
	Region         Region   `json:"region,omitzero"`
	Depth          *int     `json:"depth,omitzero"`
	Fresh          *bool    `json:"fresh,omitzero"`
	NotifyWebhooks *bool    `json:"notify_webhooks,omitzero"`
	Latitude       *float64 `json:"latitude,omitzero"`
	Longitude      *float64 `json:"longitude,omitzero"`
	Async          bool     `json:"async"`
}

// searchBody returns a function that builds the body of an attempt from inputs,
// which no caller shares.
func searchBody(inputs SearchInputs) func(async bool) ([]byte, error) {
	options := &inputs.Options
	wire := searchWire{
		Terms:          inputs.Terms,
		Language:       options.Language,
		Region:         options.Region,
		Depth:          options.Depth,
		Fresh:          options.Fresh,
		NotifyWebhooks: options.NotifyWebhooks,
	}
	if options.Coordinates != nil {
		wire.Latitude, wire.Longitude = &options.Coordinates.Latitude, &options.Coordinates.Longitude
	}
	return func(async bool) ([]byte, error) {
		wire.Async = async
		var buf bytes.Buffer
		encoder := json.NewEncoder(&buf)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(&wire); err != nil {
			return nil, err //nolint:wrapcheck // Reported as the attempt's failure.
		}
		return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
	}
}

// copySearchInputs returns the terms and options as sent, without the key and
// sharing nothing with the caller's.
func copySearchInputs(terms []string, options *SearchOptions) SearchInputs {
	sent := SearchOptions{Language: options.Language, Region: options.Region}
	if options.Depth != nil {
		depth := *options.Depth
		sent.Depth = &depth
	}
	if options.Fresh != nil {
		fresh := *options.Fresh
		sent.Fresh = &fresh
	}
	if options.NotifyWebhooks != nil {
		notify := *options.NotifyWebhooks
		sent.NotifyWebhooks = &notify
	}
	if options.Coordinates != nil {
		coordinates := *options.Coordinates
		sent.Coordinates = &coordinates
	}
	return SearchInputs{Terms: append([]string(nil), terms...), Options: sent}
}

// searchPath returns the path of a search, with its ID percent-encoded: a
// validated ID needs no encoding, and one the server sent is never trusted to.
func searchPath(searchID string) string {
	return "/search/" + url.PathEscape(searchID)
}

// validateSearchID checks a search ID before it reaches the URL path.
func validateSearchID(searchID string) error {
	if searchID == "" {
		return invalidArgument("searchID", "searchID must be a non-empty run of ASCII letters and digits.")
	}
	for i := range len(searchID) {
		b := searchID[i]
		if (b < '0' || b > '9') && (b < 'A' || b > 'Z') && (b < 'a' || b > 'z') {
			return invalidArgument("searchID", "searchID must be a non-empty run of ASCII letters and digits.")
		}
	}
	return nil
}

// validateIdempotencyKey checks an idempotency key's format, without trimming
// or rewriting it.
func validateIdempotencyKey(key string) error {
	valid := key != "" && len(key) <= maxKeyLength
	for i := 0; valid && i < len(key); i++ {
		b := key[i]
		valid = b > ' ' && b < 0x7f && b != '"' && b != ',' && b != '\\'
	}
	if !valid {
		return invalidArgument("IdempotencyKey", "SearchOptions.IdempotencyKey must be 1 to 255 visible ASCII "+
			"characters, with no space, double quote, comma, backslash, CR or LF.")
	}
	return nil
}

// maxKeyLength is the longest idempotency key.
const maxKeyLength = 255

// validateTerms checks terms and returns a copy: a non-empty list of strings
// that are valid UTF-8, because JSON would rewrite anything else.
func validateTerms(terms []string) ([]string, error) {
	if len(terms) == 0 {
		return nil, invalidArgument("terms", "terms must be a non-empty list of strings.")
	}
	for _, term := range terms {
		if !utf8.ValidString(term) {
			return nil, invalidArgument("terms", "terms must be valid UTF-8 text.")
		}
	}
	return append([]string(nil), terms...), nil
}

// validateCoordinates rejects non-finite coordinates locally; the server
// checks the ranges.
func validateCoordinates(coordinates *Coordinates) error {
	if coordinates == nil {
		return nil
	}
	for _, v := range []float64{coordinates.Latitude, coordinates.Longitude} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return invalidArgument("Coordinates", "SearchOptions.Coordinates must hold two finite numbers.")
		}
	}
	return nil
}

// waitLimit applies the wait options and returns the wait timeout.
func waitLimit(opts []WaitOption) (waitSettings, error) {
	var s waitSettings
	for _, opt := range opts {
		if opt.apply != nil {
			opt.apply(&s)
		}
	}
	if s.timeoutSet && s.timeout < 0 {
		return s, invalidArgument("WithWaitTimeout", "WithWaitTimeout must be zero or more.")
	}
	return s, nil
}

// decodeBody decodes a successful body, turning one that doesn't decode into
// an UnexpectedResponseError. resendKey names the key a POST must be resent
// with.
func decodeBody[T any](
	errs *requestErrors, out *outcome, resendKey string, decode func([]byte, *ResponseMeta) (*T, error),
) (*T, error) {
	if out.reply.undecodedEncoding() == "" {
		if value, err := decode(out.reply.body, out.meta); err == nil {
			return value, nil
		}
	}
	return nil, errs.unexpected(out.reply, out.exchange, resendKey, nil)
}

// startedSearch reads the response of POST /search and updates the search
// state. It returns the search and whether the call is finished, so no wait
// follows.
func (c *Client) startedSearch(out *outcome, state *searchState, wait bool) (*Search, bool, error) {
	resendKey := ""
	if state.ambiguous {
		resendKey = state.idempotencyKey
	}
	search, err := decodeBody(c.errs, out, resendKey, readSearch)
	if err != nil {
		return nil, false, err
	}
	retryAfter := c.errs.retryAfter(out.reply)
	if search.IsDeleted() {
		if !wait {
			return search, true, nil
		}
		return nil, false, c.errs.deletedError(
			search.ID, state.idempotencyKey, out.exchange.identity(), out.meta, retryAfter, false,
		)
	}
	state.started(search, out.meta, retryAfter)
	return search, !wait || search.IsComplete(), nil
}

// polledSearch reads a poll's response and updates the search state. It
// returns the complete search, or nil while the search is still running.
func (c *Client) polledSearch(out *outcome, state *searchState) (*Search, error) {
	search, err := decodeBody(c.errs, out, "", readSearch)
	if err != nil {
		return nil, err
	}
	retryAfter := c.errs.retryAfter(out.reply)
	state.polled(search, out.meta, retryAfter)
	if search.IsDeleted() {
		return nil, c.errs.deletedError(
			search.ID, state.idempotencyKey, out.exchange.identity(), out.meta, retryAfter, true,
		)
	}
	if !search.IsComplete() {
		return nil, nil //nolint:nilnil // nil means the search is still running.
	}
	return search, nil
}

// waitTimedOut builds the error of a wait that outlived its bound; byCtx says
// the caller's context ended it, not the wait timeout.
func (c *Client) waitTimedOut(state *searchState, searchID string, byCtx bool) error {
	return c.errs.waitTimeoutError(
		searchID, state.idempotencyKey, state.lastSearch, state.lastIdentity, state.lastMeta,
		state.lastRetryAfter, ctxErrOf(byCtx), false,
	)
}

// wait polls a search the state knows until it is complete; the first poll
// comes at once or after the first gap.
func (c *Client) wait(
	ctx context.Context, searchID string, state *searchState, waitBound *bound, pollFirstAtOnce bool,
) (*Search, error) {
	pollIndex := 0
	// The first GET of WaitForSearch isn't capped by the wait timeout, so a zero wait timeout still reads one search.
	firstGet := pollFirstAtOnce
	for {
		if !firstGet {
			gap := pollInterval
			if pollIndex < len(pollGaps) {
				gap = pollGaps[pollIndex]
			}
			pollIndex++
			if err := c.pollGap(ctx, searchID, state, waitBound, gap); err != nil {
				return nil, err
			}
		}
		spec := c.newSpec(ctx, http.MethodGet, searchPath(searchID))
		spec.search = &searchCall{state: state, poll: true}
		spec.idempotencyKey = state.idempotencyKey
		spec.waitBound = waitBound
		spec.firstAttemptUnbounded = firstGet
		out, err := c.loop.request(ctx, spec)
		if err != nil {
			return nil, err
		}
		firstGet = false
		search, err := c.polledSearch(out, state)
		if err != nil || search != nil {
			return search, err
		}
	}
}

// pollGap sleeps the gap before a poll, cut at the wait timeout and the
// context's deadline, which end the wait with a SearchWaitTimeoutError.
func (c *Client) pollGap(
	ctx context.Context, searchID string, state *searchState, waitBound *bound, gap time.Duration,
) error {
	ctxBound := c.ctxBound(ctx)
	switch c.loop.ctxEnd(ctx) {
	case endCancel:
		return ctx.Err() //nolint:wrapcheck // The caller's own cancellation.
	case endDeadline:
		return c.waitTimedOut(state, searchID, true)
	case endNone:
	}
	if waitBound.expired() {
		return c.waitTimedOut(state, searchID, false)
	}
	sleep, cut := boundedDelay(gap, waitBound, ctxBound)
	if err := c.cfg.seams.sleep(ctx, sleep); err != nil {
		switch c.loop.ctxEnd(ctx) {
		case endCancel:
			return ctx.Err() //nolint:wrapcheck // The caller's own cancellation.
		case endDeadline:
			cut = true
		case endNone:
			return err //nolint:wrapcheck // A replaced sleep seam's own error.
		}
	}
	if cut {
		return c.waitTimedOut(state, searchID, c.loop.ctxEnd(ctx) == endDeadline)
	}
	return nil
}
