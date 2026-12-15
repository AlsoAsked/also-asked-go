package alsoasked

import (
	"net/http"
	"time"
)

// isRetryableServerStatus reports whether a 5xx status is retried. 525 and 526
// are Cloudflare's failed TLS handshake and invalid certificate toward the
// origin: a retry meets the same fault, so they are raised at once.
func isRetryableServerStatus(status int) bool {
	return status >= 500 && status < 600 && status != 525 && status != 526
}

type actionKind int

const (
	actionDone actionKind = iota
	actionRaise
	actionRetry
)

// action is what the policy decides for one response.
type action struct {
	kind actionKind
	// delay returns the sleep; calling it draws the jitter, so call it only for
	// a retry that is slept.
	delay       func() time.Duration
	ambiguous   bool
	conflict    bool
	rateLimited bool
}

// classification is what the policy reads from a response.
type classification struct {
	status int
	// typedStatus is the body's status of a non-2xx response, when it is a string.
	typedStatus     string
	isPost          bool
	poll            bool
	retryAfter      *time.Duration
	retryNumber     int
	conflictAttempt int
	maxRetryWait    time.Duration
}

// backoff returns the jittered exponential backoff of a 1-based retry number;
// draw is in [0, 1).
func backoff(retryNumber int, draw float64) time.Duration {
	d := backoffBase
	for i := 1; i < retryNumber && d < backoffCap; i++ {
		d *= 2
	}
	return time.Duration(float64(min(d, backoffCap)) * (0.5 + 0.5*draw))
}

// jitter returns the jitter added to a Retry-After sleep; draw is in [0, 1).
func jitter(draw float64) time.Duration {
	return time.Duration(draw * float64(retryAfterJitter))
}

// conflictDelay returns the un-jittered wait before a 409 retry.
func conflictDelay(retryAfter *time.Duration, attempt int) time.Duration {
	d := conflictMinimumWait
	if retryAfter != nil {
		d = max(d, *retryAfter)
	}
	for i := 1; i < attempt && d < conflictIntervalCap; i++ {
		d *= 2
	}
	return min(d, conflictIntervalCap)
}

// classify decides what to do with one response; draw returns a value in [0,
// 1) for jitter.
func classify(in classification, draw func() float64) action {
	status := in.status
	switch {
	case status >= http.StatusOK && status < http.StatusMultipleChoices:
		return action{kind: actionDone}
	case status >= http.StatusMultipleChoices && status < http.StatusBadRequest:
		return action{kind: actionRaise}
	case status == http.StatusConflict && in.isPost && in.typedStatus == "idempotency_key_in_progress":
		return action{
			kind:      actionRetry,
			delay:     func() time.Duration { return conflictDelay(in.retryAfter, in.conflictAttempt) + jitter(draw()) },
			ambiguous: true,
			conflict:  true,
		}
	case status == http.StatusTooManyRequests:
		if !in.poll && in.retryAfter != nil && *in.retryAfter > in.maxRetryWait {
			return action{kind: actionRaise}
		}
		delay := func() time.Duration {
			if in.retryAfter == nil {
				return backoff(in.retryNumber, draw())
			}
			return *in.retryAfter + jitter(draw())
		}
		return action{kind: actionRetry, delay: delay, rateLimited: true}
	case isRetryableServerStatus(status):
		return action{
			kind:      actionRetry,
			delay:     func() time.Duration { return backoff(in.retryNumber, draw()) },
			ambiguous: in.isPost && in.typedStatus != "internal_server",
		}
	}
	return action{kind: actionRaise}
}

// boundedDelay cuts a sleep at the earliest active bound; cut reports whether
// a bound cut it short. A nil bound is inactive.
func boundedDelay(delay time.Duration, bounds ...*bound) (sleep time.Duration, cut bool) {
	remaining, active := time.Duration(0), false
	for _, b := range bounds {
		if b == nil {
			continue
		}
		left := b.remaining()
		if !active || left < remaining {
			remaining, active = left, true
		}
	}
	if active && delay >= remaining {
		return max(0, remaining), true
	}
	return delay, false
}
