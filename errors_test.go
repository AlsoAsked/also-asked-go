package alsoasked

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
)

// These tests document how errors.Is and errors.As behave on the error types.
// They build the errors directly and never call a stub body: errors.Is and
// errors.As call only the Is and Unwrap methods.

// TestErrorsIsMatchesTheSentinelOfTheType shows [errors.Is], [errors.As] and
// [errors.AsType] on a typed response.
func TestErrorsIsMatchesTheSentinelOfTheType(t *testing.T) {
	t.Parallel()
	err := fmt.Errorf("listing searches: %w", &APIError{Type: "rate_limit_exceeded", StatusCode: http.StatusTooManyRequests})
	if !errors.Is(err, ErrRateLimit) {
		t.Error("a typed 429 doesn't match ErrRateLimit")
	}
	if errors.Is(err, ErrServer) {
		t.Error("a typed 429 matches ErrServer")
	}
	// The classic form and the Go 1.26 generic form reach the same *APIError.
	var classic *APIError
	if !errors.As(err, &classic) || classic.StatusCode != http.StatusTooManyRequests {
		t.Error("errors.As doesn't reach the *APIError")
	}
	if generic, ok := errors.AsType[*APIError](err); !ok || generic != classic {
		t.Error("errors.AsType doesn't reach the same *APIError")
	}
}

// TestErrorsIsOnUntypedResponses shows that any 429 matches ErrRateLimit and
// that an untyped or unknown response matches no other sentinel.
func TestErrorsIsOnUntypedResponses(t *testing.T) {
	t.Parallel()
	untyped429 := &APIError{StatusCode: http.StatusTooManyRequests}
	if !errors.Is(untyped429, ErrRateLimit) {
		t.Error("an untyped 429 doesn't match ErrRateLimit")
	}
	untyped500 := &APIError{StatusCode: http.StatusInternalServerError}
	for _, sentinel := range sentinelByType {
		if errors.Is(untyped500, sentinel) {
			t.Errorf("an untyped 500 matches %v", sentinel)
		}
	}
	// Any 429 is a rate-limit error, whatever its type (plan section 2.5); other
	// unknown types match nothing.
	unknown429 := &APIError{Type: "a_type_from_a_later_server", StatusCode: http.StatusTooManyRequests}
	if !errors.Is(unknown429, ErrRateLimit) {
		t.Error("a 429 with an unknown type doesn't match ErrRateLimit")
	}
	unknown503 := &APIError{Type: "a_type_from_a_later_server", StatusCode: http.StatusServiceUnavailable}
	if errors.Is(unknown503, ErrServer) {
		t.Error("an unknown type matches ErrServer")
	}
}

// TestErrorsAsMatchesATimeoutAsAConnectionError shows that a timeout matches
// both its own type and APIConnectionError, and reaches the stack's error.
func TestErrorsAsMatchesATimeoutAsAConnectionError(t *testing.T) {
	t.Parallel()
	timeout := &APITimeoutError{APIConnectionError: APIConnectionError{Attempts: 3, cause: context.DeadlineExceeded}}
	err := fmt.Errorf("getting the account: %w", timeout)
	if got, ok := errors.AsType[*APITimeoutError](err); !ok || got != timeout {
		t.Error("errors.AsType doesn't reach the *APITimeoutError")
	}
	connection, ok := errors.AsType[*APIConnectionError](err)
	if !ok || connection.Attempts != 3 {
		t.Error("an *APITimeoutError doesn't match as *APIConnectionError")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error("the chain doesn't reach the HTTP stack's error")
	}
	if _, ok := errors.AsType[*APITimeoutError](&APIConnectionError{}); ok {
		t.Error("a plain *APIConnectionError matches as *APITimeoutError")
	}
}

// TestSearchOutcomeUnknownDoesNotWrapTheLastResponse shows that a sentinel
// never matches an outcome-unknown error: the last response's error is its
// Cause, and only the context's error is in the chain.
func TestSearchOutcomeUnknownDoesNotWrapTheLastResponse(t *testing.T) {
	t.Parallel()
	last := &APIError{Type: "internal_server", StatusCode: http.StatusInternalServerError}
	err := fmt.Errorf("searching: %w", &SearchOutcomeUnknownError{IdempotencyKey: "key-1", Cause: last})
	lost, ok := errors.AsType[*SearchOutcomeUnknownError](err)
	if !ok || lost.IdempotencyKey != "key-1" {
		t.Fatal("errors.AsType doesn't reach the *SearchOutcomeUnknownError")
	}
	if !errors.Is(lost.Cause, last) {
		t.Error("Cause isn't the last response's error")
	}
	// A retry loop built on the sentinels must not resend a search that may have
	// been created and charged, so neither the sentinel nor *APIError matches.
	if errors.Is(err, ErrServer) {
		t.Error("the outcome-unknown error matches ErrServer through the last response")
	}
	if _, ok := errors.AsType[*APIError](err); ok {
		t.Error("the outcome-unknown error matches as *APIError")
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		t.Error("an outcome-unknown error the context didn't end matches a context error")
	}
}

// TestSearchOutcomeUnknownUnwrapsToTheContextError shows that an
// outcome-unknown error the context ended matches the context's error.
func TestSearchOutcomeUnknownUnwrapsToTheContextError(t *testing.T) {
	t.Parallel()
	for _, ctxErr := range []error{context.Canceled, context.DeadlineExceeded} {
		err := error(&SearchOutcomeUnknownError{
			Cause:  &APIConnectionError{cause: ctxErr},
			ctxErr: ctxErr,
		})
		if !errors.Is(err, ctxErr) {
			t.Errorf("the outcome-unknown error doesn't match %v", ctxErr)
		}
		if _, ok := errors.AsType[*APIConnectionError](err); ok {
			t.Errorf("the outcome-unknown error ended by %v matches as *APIConnectionError", ctxErr)
		}
	}
}

// TestAny429MatchesOnlyErrRateLimit shows that a 429 with another known type
// is a rate-limit error and matches that type's sentinel no more.
func TestAny429MatchesOnlyErrRateLimit(t *testing.T) {
	t.Parallel()
	err := &APIError{Type: "not_found", StatusCode: http.StatusTooManyRequests}
	if !errors.Is(err, ErrRateLimit) {
		t.Error("a 429 typed not_found doesn't match ErrRateLimit")
	}
	if errors.Is(err, ErrNotFound) {
		t.Error("a 429 typed not_found matches ErrNotFound")
	}
}
