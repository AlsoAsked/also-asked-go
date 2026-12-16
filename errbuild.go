package alsoasked

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// provesNoSearch lists the typed bodies that prove no search exists under the
// key, each only on its own status.
var provesNoSearch = map[int]map[string]bool{
	http.StatusBadRequest:          {"invalid_body": true},
	http.StatusPaymentRequired:     {"insufficient_credits": true},
	http.StatusUnprocessableEntity: {"validation": true, "idempotency_key_mismatch": true},
}

// requestErrors builds every error a request can end with, from the exchange
// and the response it ended on.
type requestErrors struct {
	now    func() time.Time
	apiKey func() string
}

// answerFields are the response metadata an error carries.
type answerFields struct {
	requestID  string
	rayID      string
	credits    *int64
	rateLimit  *RateLimit
	retryAfter *time.Duration
}

// retryAfter returns the parsed Retry-After of a response.
func (e *requestErrors) retryAfter(r *reply) *time.Duration {
	now := r.arrivedAt
	if now.IsZero() {
		now = e.now()
	}
	if d, ok := parseRetryAfter(r, now); ok {
		return &d
	}
	return nil
}

// answer returns the metadata and Retry-After an error carries: those of the
// response it ended on, or for an error without one, those of the request's
// last response, whose Retry-After counts from when it arrived.
func (e *requestErrors) answer(ex *exchange, r *reply, key string) (meta *ResponseMeta, retryAfter *time.Duration) {
	if r != nil {
		return metaOf(r, key, ex.replayedFor(r)), e.retryAfter(r)
	}
	last := ex.lastReply
	if last == nil {
		return nil, nil
	}
	if d, ok := parseRetryAfter(last, last.arrivedAt); ok {
		retryAfter = &d
	}
	return metaOf(last, key, ex.replayedFor(last)), retryAfter
}

// fieldsOf returns the fields every error carries from the metadata and
// Retry-After. The request ID is the response's, or else the last one the
// call saw, so a timeout after an answered attempt still carries one.
func fieldsOf(meta *ResponseMeta, retryAfter *time.Duration, requestIDs []string) answerFields {
	f := answerFields{retryAfter: retryAfter}
	if meta != nil {
		f.requestID, f.rayID, f.credits, f.rateLimit = meta.RequestID, meta.RayID, meta.Credits, meta.RateLimit
	}
	if f.requestID == "" && len(requestIDs) > 0 {
		f.requestID = requestIDs[len(requestIDs)-1]
	}
	return f
}

// classified is how a response's status and body classify it.
type classified struct {
	retryable bool
	// rateLimit is whether the response is the rate-limit class.
	rateLimit    bool
	typedMessage string
	hasMessage   bool
}

func classifyResponse(status int, typed *typedBody) classified {
	retryable := isRetryableServerStatus(status)
	if !typed.hasKind {
		if status == http.StatusTooManyRequests {
			return classified{retryable: true, rateLimit: true}
		}
		return classified{retryable: retryable}
	}
	message, hasMessage := typed.object["message"].(string)
	out := classified{typedMessage: message, hasMessage: hasMessage}
	// Every 429 is a rate limit, whatever its type; the error's Type keeps the body's own.
	if status == http.StatusTooManyRequests {
		out.retryable, out.rateLimit = true, true
		return out
	}
	_, known := sentinelByType[typed.kind]
	switch {
	case typed.kind == "rate_limit_exceeded":
		out.retryable, out.rateLimit = true, true
	case typed.kind == "internal_server":
		out.retryable = true
	case known:
		out.retryable = false
	default:
		out.retryable = retryable
	}
	return out
}

// untypedMessage returns the message of a response without a usable typed body.
func untypedMessage(r *reply, body jsonObject, retryAfter *time.Duration) string {
	status := strconv.Itoa(r.status)
	contentType, hasContentType := r.singleValue("Content-Type")
	if body != nil {
		if message, ok := body["message"].(string); ok {
			return message
		}
		if _, isNumber := body["status"].(json.Number); isNumber {
			return cloudflareMessage(r, body, retryAfter)
		}
	}
	switch {
	case r.status == http.StatusNotFound || r.status == http.StatusMethodNotAllowed:
		return "The AlsoAsked API didn't send this " + status + " response. Check the base URL and the HTTP method."
	case r.status == http.StatusForbidden:
		if !hasContentType {
			contentType = "no content type"
		}
		return "The request was blocked before it reached the AlsoAsked API (" + status + ", " + contentType + ")."
	case !hasContentType:
		return "The AlsoAsked API returned " + status + " with an empty body."
	}
	return "The AlsoAsked API returned " + status + " with a " + contentType + " body."
}

// cloudflareMessage returns the message of an RFC 9457 body from Cloudflare,
// whose status is an integer.
func cloudflareMessage(r *reply, body jsonObject, retryAfter *time.Duration) string {
	status := strconv.Itoa(r.status)
	code := "unknown"
	switch v := body["error_code"].(type) {
	case string:
		code = v
	case json.Number:
		if n, ok := asInteger(v); ok {
			code = strconv.FormatInt(n, 10)
		} else if f, ok := asFloat(v); ok {
			code = strconv.FormatFloat(f, 'f', -1, 64)
		}
	}
	ray := r.observedRayID()
	if ray == "" {
		ray = "unknown"
	}
	message := "Cloudflare returned error " + code + " (" + status + "). Ray ID " + ray + "."
	if r.status == http.StatusTooManyRequests && retryAfter != nil {
		message += " Retry after " + secondsCeil(*retryAfter) + " seconds."
	}
	return message
}

// statesWait reports whether the untyped message already states the wait: a
// Cloudflare 429 with a usable Retry-After.
func statesWait(r *reply, body jsonObject, retryAfter *time.Duration) bool {
	if r.status != http.StatusTooManyRequests || retryAfter == nil || body == nil {
		return false
	}
	_, isNumber := body["status"].(json.Number)
	return isNumber
}

// trailingHint returns the wait sentence a rate-limit message ends with.
func trailingHint(c classified, r *reply, body jsonObject, retryAfter *time.Duration) string {
	if !c.rateLimit || (!c.hasMessage && statesWait(r, body, retryAfter)) {
		return ""
	}
	if retryAfter == nil {
		return " The response had no Retry-After; wait before retrying."
	}
	return " Retry after " + secondsCeil(*retryAfter) + " seconds."
}

// errorFor builds the contract's error for a response that isn't a success:
// an outcome-unknown error when an earlier attempt of a POST was ambiguous.
func (e *requestErrors) errorFor(r *reply, ex *exchange) error {
	pending := ex.ambiguousPost()
	identity, err := e.responseError(r, ex)
	typed := r.parsedBody()
	proven := typed.hasKind && provesNoSearch[r.status][typed.kind]
	if pending != nil && (r.isRedirect() || !proven) {
		return e.outcomeUnknown(ex, pending, r, err, nil, identity)
	}
	return err
}

// responseError builds the error a response that isn't a success gives on its
// own, before the outcome rule of a search POST: the redirect error of a 3xx,
// or the typed or untyped API error.
func (e *requestErrors) responseError(r *reply, ex *exchange) (*requestIdentity, error) {
	spec := ex.spec
	identity := ex.identity()
	if r.isRedirect() {
		return identity, e.unexpected(r, ex, "", identity)
	}
	typed := r.parsedBody()
	retryAfter := e.retryAfter(r)
	meta := metaOf(r, spec.idempotencyKey, ex.replayedFor(r))
	c := classifyResponse(r.status, typed)
	message := c.typedMessage
	if !c.hasMessage {
		message = untypedMessage(r, typed.object, retryAfter)
	}
	// A not_found poll says the search is gone, so waiting for it would 404 again.
	known := ex.knownSentence()
	if typed.kind == "not_found" {
		known = ""
	}
	message = e.redact(message + trailingHint(c, r, typed.object, retryAfter) + known + requestSuffix(identity, e.now()))
	if state := ex.searchState(); state != nil {
		state.rememberResponse(meta, identity, retryAfter)
	}
	f := fieldsOf(meta, retryAfter, identity.requestIDs)
	apiErr := &APIError{
		Type:           e.redact(typed.kind),
		StatusCode:     r.status,
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RequestIDs:     e.redactValues(identity.requestIDs),
		RayIDs:         e.redactValues(identity.rayIDs),
		Attempts:       ex.attemptNumber,
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		IdempotencyKey: spec.idempotencyKey,
		SearchID:       ex.searchID(),
		Retryable:      c.retryable && !ex.searchKnown(),
		message:        message,
	}
	if !typed.hasKind {
		contentType, _ := r.singleValue("Content-Type")
		apiErr.ContentType = e.redact(contentType)
		apiErr.BodyExcerpt = e.redact(bodyExcerpt(r.body))
	}
	if r.status != http.StatusTooManyRequests {
		switch typed.kind {
		case "method_not_allowed":
			allow, _ := r.singleValue("Allow")
			apiErr.Allow = e.redact(allow)
		case "validation":
			apiErr.FieldErrors = e.redactFieldErrors(decodeFieldErrors(typed.object["errors"]))
		}
	}
	return identity, apiErr
}

// lastAttemptError returns the error the last attempt of a request ended with
// on its own: the response's error, or the connection or timeout error of an
// attempt that got no whole response. It is the cause of an outcome-unknown
// error that a bound raises after that attempt.
func (e *requestErrors) lastAttemptError(ex *exchange) error {
	last := ex.lastSent
	if last == nil {
		return nil
	}
	if last.kind != sentWhole {
		return e.connectionError(ex, last)
	}
	if last.reply.status < http.StatusMultipleChoices {
		return nil
	}
	_, err := e.responseError(last.reply, ex)
	return err
}

// unexpected builds the error for a response the SDK can't use: a 3xx, or a
// body that doesn't decode. resendKey names the key a POST must be resent with.
func (e *requestErrors) unexpected(r *reply, ex *exchange, resendKey string, identity *requestIdentity) *UnexpectedResponseError {
	spec := ex.spec
	if identity == nil {
		identity = ex.identity()
	}
	suffix := ex.knownSentence() + requestSuffix(identity, e.now())
	var message string
	if r.isRedirect() {
		location, has := r.singleValue("Location")
		message = redirectMessage(location, has, suffix)
	} else {
		message = decodeFailureMessage(r.status, resendKey, r.undecodedEncoding(), suffix)
	}
	message = e.redact(message)
	retryAfter := e.retryAfter(r)
	f := fieldsOf(metaOf(r, spec.idempotencyKey, ex.replayedFor(r)), retryAfter, identity.requestIDs)
	err := &UnexpectedResponseError{
		StatusCode:     r.status,
		BodyExcerpt:    e.redact(bodyExcerpt(r.body)),
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RequestIDs:     e.redactValues(identity.requestIDs),
		RayIDs:         e.redactValues(identity.rayIDs),
		Attempts:       ex.attemptNumber,
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		IdempotencyKey: spec.idempotencyKey,
		SearchID:       ex.searchID(),
		message:        message,
	}
	contentType, _ := r.singleValue("Content-Type")
	err.ContentType = e.redact(contentType)
	if r.isRedirect() {
		location, _ := r.singleValue("Location")
		err.Location = e.redact(location)
	}
	return err
}

// ctxErrOf returns the context error a call that ended by its context carries.
func ctxErrOf(byCtx bool) error {
	if byCtx {
		return context.DeadlineExceeded
	}
	return nil
}

// deadline builds the error of a call whose time limit passed: a wait-timeout
// error once the search is known, an outcome-unknown error for an ambiguous
// POST, the 429's own error for a rate-limited call, and a timeout otherwise.
// byCtx says the context's deadline passed, not the wait timeout.
func (e *requestErrors) deadline(ex *exchange, r *reply, byCtx bool) error {
	spec := ex.spec
	meta, retryAfter := e.answer(ex, r, spec.idempotencyKey)
	if known := ex.searchID(); known != "" {
		return e.deadlineKnown(ex, known, meta, retryAfter, byCtx)
	}
	if pending := ex.ambiguousPost(); pending != nil {
		return e.outcomeUnknown(ex, pending, r, e.lastAttemptError(ex), ctxErrOf(byCtx), nil)
	}
	if r != nil && r.status == http.StatusTooManyRequests {
		err := e.errorFor(r, ex)
		if byCtx {
			if apiErr, ok := errors.AsType[*APIError](err); ok {
				apiErr.cause = context.DeadlineExceeded
			}
		}
		return err
	}
	cause := error(errWaitTimeout)
	if byCtx {
		cause = context.DeadlineExceeded
	}
	f := fieldsOf(meta, retryAfter, ex.requestIDs)
	suffix := requestSuffix(ex.identity(), e.now())
	if ex.attemptNumber == 0 {
		suffix = notSentSuffix(ex.identity())
	}
	return &APITimeoutError{APIConnectionError: APIConnectionError{
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RequestIDs:     e.redactValues(ex.requestIDs),
		RayIDs:         e.redactValues(ex.rayIDs),
		Attempts:       ex.attemptNumber,
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		IdempotencyKey: spec.idempotencyKey,
		SearchID:       ex.searchID(),
		Retryable:      true,
		cause:          cause,
		message:        e.redact(deadlineMessage(suffix)),
	}}
}

// deadlineKnown builds a deadline error once the search ID is known.
func (e *requestErrors) deadlineKnown(
	ex *exchange, known string, meta *ResponseMeta, retryAfter *time.Duration, byCtx bool,
) error {
	spec := ex.spec
	state := ex.searchState()
	var identity *requestIdentity
	if state != nil {
		identity = state.lastIdentity
	}
	notSent := false
	// Before this request's first attempt the last response is the previous request's; after one, it is this
	// request's last response, and a request that got none carries none.
	if ex.attemptNumber > 0 {
		identity = ex.identity()
	} else if state != nil {
		meta = state.lastMeta
		retryAfter = state.lastRetryAfter
		if identity == nil {
			notSent = true
			identity = &requestIdentity{method: http.MethodGet, path: searchPath(known)}
		}
	}
	var last *Search
	if state != nil {
		last = state.lastSearch
	}
	return e.waitTimeoutError(
		known, spec.idempotencyKey, last, identity, meta, retryAfter, ctxErrOf(byCtx), notSent,
	)
}

// cancelled builds the error of a call that its context's cancellation ended:
// an outcome-unknown error carrying the key when a POST may have created the
// search, and the context's error otherwise.
func (e *requestErrors) cancelled(ex *exchange, ctxErr error) error {
	if pending := ex.ambiguousPost(); pending != nil {
		return e.outcomeUnknown(ex, pending, nil, e.lastAttemptError(ex), ctxErr, nil)
	}
	return ctxErr
}

// connection builds the error of an attempt that got no whole response, once
// the retries are used up; an outcome-unknown error for an ambiguous POST.
func (e *requestErrors) connection(ex *exchange, s *sent) error {
	var r *reply
	if s.kind == sentPartial {
		r = s.reply
	}
	failure := e.connectionError(ex, s)
	if pending := ex.ambiguousPost(); pending != nil {
		return e.outcomeUnknown(ex, pending, r, failure, nil, nil)
	}
	return failure
}

// connectionError builds the timeout or connection error of an attempt that
// got no whole response, with the stack's cause.
func (e *requestErrors) connectionError(ex *exchange, s *sent) error {
	spec := ex.spec
	meta, retryAfter := e.answer(ex, nil, spec.idempotencyKey)
	f := fieldsOf(meta, retryAfter, ex.requestIDs)
	conn := APIConnectionError{
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RequestIDs:     e.redactValues(ex.requestIDs),
		RayIDs:         e.redactValues(ex.rayIDs),
		Attempts:       ex.attemptNumber,
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		IdempotencyKey: spec.idempotencyKey,
		SearchID:       ex.searchID(),
		Retryable:      !ex.searchKnown(),
		cause:          s.err,
		message:        e.redact(connectionMessage(s.timedOut, ex.knownSentence()+requestSuffix(ex.identity(), e.now()))),
	}
	if s.timedOut {
		return &APITimeoutError{APIConnectionError: conn}
	}
	return &conn
}

// outcomeUnknown wraps the last error of an ambiguous POST /search in the
// outcome-unknown error. r is the response the POST ended on, or nil when its
// last attempt got none: then the request's last response gives the metadata.
// ctxErr is the context's error when the context ended the call.
func (e *requestErrors) outcomeUnknown(
	ex *exchange, pending *pendingPost, r *reply, cause, ctxErr error, identity *requestIdentity,
) *SearchOutcomeUnknownError {
	if identity == nil {
		identity = ex.identity()
	}
	state := pending.state
	meta, retryAfter := e.answer(ex, r, pending.key)
	f := fieldsOf(meta, retryAfter, identity.requestIDs)
	last := r
	if last == nil {
		last = ex.lastReply
	}
	conflict := last != nil && last.status == http.StatusConflict &&
		last.parsedBody().kind == "idempotency_key_in_progress"
	message := e.redact(outcomeUnknownMessage(
		pending.key, state.firstSentAt, conflict, ex.attemptNumber,
		requestSuffix(identity, e.now()),
	))
	return &SearchOutcomeUnknownError{
		IdempotencyKey: pending.key,
		SearchInputs:   state.inputs,
		FirstSentAt:    state.firstSentAt.UTC(),
		RetryBefore:    state.firstSentAt.Add(idempotencyKeyRetention).UTC(),
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RequestIDs:     e.redactValues(identity.requestIDs),
		RayIDs:         e.redactValues(identity.rayIDs),
		Attempts:       ex.attemptNumber,
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		SearchID:       state.searchID,
		Cause:          cause,
		ctxErr:         ctxErr,
		message:        message,
	}
}

// waitTimeoutError builds the error of a wait that outlived its bound. ctxErr
// is the context's error when the caller's context ended the wait, and nil
// when the wait timeout did.
func (e *requestErrors) waitTimeoutError(
	searchID, key string, last *Search, identity *requestIdentity, meta *ResponseMeta, retryAfter *time.Duration,
	ctxErr error, notSent bool,
) *SearchWaitTimeoutError {
	suffix := ""
	var requestIDs []string
	if notSent {
		suffix = notSentSuffix(identity)
	} else if identity != nil {
		suffix = requestSuffix(identity, e.now())
		requestIDs = identity.requestIDs
	}
	f := fieldsOf(meta, retryAfter, requestIDs)
	return &SearchWaitTimeoutError{
		SearchID:       searchID,
		LastSearch:     e.redactSearchError(last),
		IdempotencyKey: key,
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		message:        e.redact(waitTimeoutMessage(searchID, suffix)),
		ctxErr:         ctxErr,
	}
}

// deletedError builds the error for a search that is deleted.
func (e *requestErrors) deletedError(
	searchID, key string, identity *requestIdentity, meta *ResponseMeta, retryAfter *time.Duration,
	whileWaiting bool,
) *SearchDeletedError {
	f := fieldsOf(meta, retryAfter, identity.requestIDs)
	return &SearchDeletedError{
		SearchID:       searchID,
		IdempotencyKey: key,
		RequestID:      e.redact(f.requestID),
		RayID:          e.redact(f.rayID),
		RetryAfter:     f.retryAfter,
		RateLimit:      f.rateLimit,
		Credits:        f.credits,
		message:        e.redact(deletedMessage(searchID, whileWaiting, requestSuffix(identity, e.now()))),
	}
}
