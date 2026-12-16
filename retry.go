package alsoasked

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// endKind says whether, and how, the caller's context ended a call.
type endKind int

const (
	endNone endKind = iota
	endCancel
	endDeadline
)

// retryLoop sends a request with the contract's retry policy, one attempt at a
// time over a transport.
type retryLoop struct {
	transport *transport
	errs      *requestErrors
	seams     *seams
}

// logf calls the client's logger with one formatted diagnostic, when one is
// set.
func (l *retryLoop) logf(format string, args ...any) {
	l.transport.cfg.log("alsoasked: " + fmt.Sprintf(format, args...))
}

// logAttempt reports the outcome of one attempt.
func (l *retryLoop) logAttempt(spec *requestSpec, ex *exchange, s *sent) {
	switch {
	case s.local:
		l.logf("%s %s attempt %d failed locally: %v", spec.method, spec.path, ex.attemptNumber, s.err)
	case s.reply == nil:
		l.logf("%s %s attempt %d failed: %v", spec.method, spec.path, ex.attemptNumber, s.err)
	case s.kind == sentWhole:
		l.logf("%s %s attempt %d responded %d", spec.method, spec.path, ex.attemptNumber, s.reply.status)
	default:
		l.logf("%s %s attempt %d responded %d with an incomplete body: %v",
			spec.method, spec.path, ex.attemptNumber, s.reply.status, s.err)
	}
}

// ctxEnd tells a deadline from a cancel by comparing the clock seam with the
// context's deadline, never by ctx.Err(): a context derived from a deadline
// context can report [context.Canceled] when the deadline passes.
func (l *retryLoop) ctxEnd(ctx context.Context) endKind {
	if deadline, ok := ctx.Deadline(); ok && !l.seams.now().Before(deadline) {
		return endDeadline
	}
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return endDeadline
		}
		return endCancel
	}
	return endNone
}

// endError returns the error that ends the call when its context has ended or
// the wait bound has passed, and nil otherwise. r is the response a wait-bound
// or deadline error reports.
func (l *retryLoop) endError(ctx context.Context, ex *exchange, r *reply, includeWait bool) error {
	switch l.ctxEnd(ctx) {
	case endCancel:
		return l.errs.cancelled(ex, ctx.Err())
	case endDeadline:
		return l.errs.deadline(ex, r, true)
	case endNone:
	}
	if includeWait && ex.spec.waitBound.expired() {
		return l.errs.deadline(ex, r, false)
	}
	return nil
}

// request sends one logical request with the contract's retry policy.
func (l *retryLoop) request(ctx context.Context, spec *requestSpec) (*outcome, error) {
	ex := &exchange{spec: spec}
	for {
		// A sleep that returned late, past the bound, ends the call with the 429 it was waiting out. The first
		// attempt of a request that the wait timeout doesn't cap goes out whatever the bound.
		var rateLimited *reply
		if ex.lastReply != nil && ex.lastReply.status == http.StatusTooManyRequests {
			rateLimited = ex.lastReply
		}
		skipWait := spec.firstAttemptUnbounded && ex.attemptNumber == 0
		if err := l.endError(ctx, ex, rateLimited, !skipWait); err != nil {
			return nil, err
		}
		ex.attemptNumber++
		l.logf("%s %s attempt %d", spec.method, spec.path, ex.attemptNumber)
		s := l.transport.attempt(ctx, ex)
		l.logAttempt(spec, ex, s)
		if s.local {
			ex.attemptNumber--
			if pending := ex.ambiguousPost(); pending != nil {
				return nil, l.errs.outcomeUnknown(ex, pending, nil, s.err, nil, nil)
			}
			return nil, s.err //nolint:wrapcheck // A local build failure has no API error class.
		}
		ex.lastAttemptAt = s.sentAt
		ex.lastSent = s
		done, err := l.step(ctx, ex, s)
		if err != nil {
			return nil, err
		}
		if done != nil {
			return done, nil
		}
	}
}

// step handles one attempt: it returns the finished request, an error that
// ends it, or neither when another attempt follows.
func (l *retryLoop) step(ctx context.Context, ex *exchange, s *sent) (*outcome, error) {
	if s.kind != sentNone {
		ex.record(s.reply)
		ex.lastResponseAt = s.reply.arrivedAt
	}
	if state := ex.searchState(); state != nil {
		state.remember(ex.identity())
	}
	// A 2xx whose body never arrived whole can't be used.
	if s.kind == sentNone || (s.kind == sentPartial && s.reply.status < http.StatusMultipleChoices) {
		return nil, l.retryConnection(ctx, ex, s)
	}
	return l.handleResponse(ctx, ex, s)
}

func (l *retryLoop) handleResponse(ctx context.Context, ex *exchange, s *sent) (*outcome, error) {
	r := s.reply
	whole := s.kind == sentWhole
	if whole {
		confirmed, err := l.confirmedDeleted(ctx, ex, r, s.timeout)
		if err != nil {
			return nil, err
		}
		if confirmed {
			return l.done(ex, r), nil
		}
	}
	act := l.classify(ex, r)
	switch {
	case act.kind == actionDone && whole:
		return l.done(ex, r), nil
	case act.kind == actionRetry:
		return nil, l.retry(ctx, ex, act, r)
	}
	return nil, l.errs.errorFor(r, ex)
}

func (*retryLoop) done(ex *exchange, r *reply) *outcome {
	return &outcome{reply: r, meta: metaOf(r, ex.spec.idempotencyKey, ex.replayedFor(r)), exchange: ex}
}

func (l *retryLoop) classify(ex *exchange, r *reply) action {
	typedStatus := ""
	if r.status >= http.StatusMultipleChoices {
		typedStatus = r.parsedBody().kind
	}
	// A poll's 429 spends no retry, so its backoff grows with its run of 429s.
	retryNumber := ex.retryNumber + 1
	if ex.isPoll() && r.status == http.StatusTooManyRequests {
		retryNumber = ex.rateLimitStreak
	}
	return classify(classification{
		status:          r.status,
		typedStatus:     typedStatus,
		isPost:          ex.isPost(),
		poll:            ex.isPoll(),
		retryAfter:      l.errs.retryAfter(r),
		retryNumber:     retryNumber,
		conflictAttempt: ex.conflictAttempt + 1,
		maxRetryWait:    ex.spec.maxRetryWait,
	}, l.seams.random)
}

// sleepCut sleeps delay, cut at the active bounds, and reports whether a bound
// cut it short. A cancel returns the call's error; the context's deadline
// counts as a bound.
func (l *retryLoop) sleepCut(
	ctx context.Context, ex *exchange, delay func() time.Duration, bounds []*bound,
) (cut bool, err error) {
	switch l.ctxEnd(ctx) {
	case endCancel:
		return false, l.errs.cancelled(ex, ctx.Err())
	case endDeadline:
		return true, nil
	case endNone:
	}
	for _, b := range bounds {
		if b.expired() {
			return true, nil
		}
	}
	sleep, cut := boundedDelay(delay(), bounds...)
	if sleepErr := l.seams.sleep(ctx, sleep); sleepErr != nil {
		switch l.ctxEnd(ctx) {
		case endCancel:
			return false, l.errs.cancelled(ex, ctx.Err())
		case endDeadline:
			return true, nil
		case endNone:
			return false, sleepErr //nolint:wrapcheck // A replaced sleep seam's own error.
		}
	}
	return cut, nil
}

// retry sleeps before the next attempt of a response that is retried.
func (l *retryLoop) retry(ctx context.Context, ex *exchange, act action, r *reply) error {
	spec := ex.spec
	if !act.rateLimited {
		ex.sawUncertainFailure = true
	}
	if act.ambiguous {
		ex.markAmbiguous()
	}
	pollRateLimit := ex.isPoll() && act.rateLimited
	if act.conflict {
		ex.conflictAttempt++
	} else if !pollRateLimit && !ex.useRetry() {
		return l.errs.errorFor(r, ex)
	}
	// Only a 409's sleep is cut at the conflict budget; 429 and backoff sleeps answer to the wait timeout.
	bounds := []*bound{spec.waitBound, spec.ctxBound}
	if act.conflict && spec.search != nil {
		bounds = append(bounds, spec.search.conflictBound)
	}
	cut, err := l.sleepCut(ctx, ex, act.delay, bounds)
	if err != nil {
		return err
	}
	if cut {
		return l.errs.deadline(ex, r, l.ctxEnd(ctx) == endDeadline)
	}
	if act.conflict && spec.search != nil {
		if err := l.endError(ctx, ex, r, true); err != nil {
			return err
		}
		if spec.search.conflictBound.expired() {
			return l.errs.deadline(ex, r, l.ctxEnd(ctx) == endDeadline)
		}
	}
	l.logf("%s %s attempt %d retrying after response %d", spec.method, spec.path, ex.attemptNumber, r.status)
	return nil
}

// retryConnection retries an attempt that got no whole response.
func (l *retryLoop) retryConnection(ctx context.Context, ex *exchange, s *sent) error {
	spec := ex.spec
	ex.markAmbiguous()
	ex.sawUncertainFailure = true
	var partial *reply
	if s.kind == sentPartial {
		partial = s.reply
	}
	if err := l.endError(ctx, ex, partial, true); err != nil {
		return err
	}
	if !ex.useRetry() {
		return l.errs.connection(ex, s)
	}
	delay := func() time.Duration { return backoff(ex.retryNumber, l.seams.random()) }
	cut, err := l.sleepCut(ctx, ex, delay, []*bound{spec.waitBound, spec.ctxBound})
	if err != nil {
		return err
	}
	if cut {
		return l.errs.deadline(ex, partial, l.ctxEnd(ctx) == endDeadline)
	}
	l.logf("%s %s attempt %d retrying after no usable response", spec.method, spec.path, ex.attemptNumber)
	return nil
}

// confirmedDeleted confirms, with one GET, the deletion of a retried DELETE
// that got a typed not_found.
func (l *retryLoop) confirmedDeleted(
	ctx context.Context, ex *exchange, r *reply, requestTimeout time.Duration,
) (bool, error) {
	spec := ex.spec
	if spec.deleteSearchID == "" || r.status != http.StatusNotFound || ex.attemptNumber <= 1 ||
		!ex.sawUncertainFailure || r.parsedBody().kind != "not_found" {
		return false, nil
	}
	confirmation, err := l.request(ctx, &requestSpec{
		method:         http.MethodGet,
		path:           searchPath(spec.deleteSearchID),
		requestTimeout: requestTimeout,
		maxRetries:     spec.maxRetries,
		maxRetryWait:   spec.maxRetryWait,
		waitBound:      spec.waitBound,
		ctxBound:       spec.ctxBound,
	})
	if err != nil {
		if l.ctxEnd(ctx) != endNone {
			return false, err
		}
		return false, nil
	}
	var body struct {
		Deleted optBool `json:"deleted"`
	}
	_ = json.Unmarshal(confirmation.reply.body, &body)
	return body.Deleted.v, nil
}
