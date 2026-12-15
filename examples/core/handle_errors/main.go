// One branch per error class, with errors.As next to errors.AsType, printing the request ID, the Ray ID and whether
// sending the same call again is safe.

// snippet:start handle_errors op.performSearch
package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err == nil {
		var search *alsoasked.Search
		search, err = client.PerformSearch(context.Background(), []string{"how to grow broad beans", ""}, nil)
		if err == nil {
			status := "unknown"
			if search.Status != nil {
				status = string(*search.Status)
			}
			fmt.Printf("Search %s is %s\n", search.ID, status)
			return
		}
	}
	advice, requestID, rayID, retryable := describe(err)
	fmt.Println(advice)
	fmt.Printf("requestID=%s rayID=%s retryable=%t\n", requestID, rayID, retryable)
}

// describe says what to do about err, with the IDs to give support and whether sending the same call again is
// safe. Every error class has a branch, and the last return is the default for errors a later version adds.
func describe(err error) (advice, requestID, rayID string, retryable bool) {
	// The search may have been created and charged. The last response's error is e.Cause, not in the chain, so
	// no sentinel below matches it.
	if e, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
		advice = "resend with the same terms in the same order and IdempotencyKey " + e.IdempotencyKey +
			" before " + e.RetryBefore.Format(time.RFC3339)
		return advice, e.RequestID, e.RayID, e.Retryable
	}
	// The classic errors.As; errors.AsType (Go 1.26) does the same with no variable.
	var apiErr *alsoasked.APIError
	//nolint:modernize // This branch shows the classic errors.As beside errors.AsType.
	if errors.As(err, &apiErr) {
		// A poll's error from PerformSearch still matches ErrServer or another sentinel, but the search exists.
		if apiErr.SearchID != "" {
			if errors.Is(err, alsoasked.ErrNotFound) {
				return "the search " + apiErr.SearchID +
					" is gone from the search history; perform a new search with a new IdempotencyKey", apiErr.RequestID, apiErr.RayID, apiErr.Retryable
			}
			return searchCreated(apiErr.SearchID), apiErr.RequestID, apiErr.RayID, apiErr.Retryable
		}
		return responseAdvice(err, apiErr), apiErr.RequestID, apiErr.RayID, apiErr.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.SearchWaitTimeoutError](err); ok {
		return "call WaitForSearch with " + e.SearchID + "; don't perform the search again", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.SearchDeletedError](err); ok {
		return "the search was deleted", e.RequestID, e.RayID, e.Retryable
	}
	// Check the timeout before the connection error: an *APITimeoutError matches both.
	if e, ok := errors.AsType[*alsoasked.APITimeoutError](err); ok {
		if e.SearchID != "" {
			return searchCreated(e.SearchID), e.RequestID, e.RayID, e.Retryable
		}
		return "try again, or raise WithRequestTimeout", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.APIConnectionError](err); ok {
		if e.SearchID != "" {
			return searchCreated(e.SearchID), e.RequestID, e.RayID, e.Retryable
		}
		return "check the network, then try again", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.UnexpectedResponseError](err); ok {
		if e.SearchID != "" {
			return searchCreated(e.SearchID), e.RequestID, e.RayID, e.Retryable
		}
		return "give support the request ID", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.ConfigurationError](err); ok {
		return "fix the API key or the client options", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.InvalidArgumentError](err); ok {
		return "fix " + e.Argument + "; nothing was sent", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.WebhookVerificationError](err); ok {
		return "answer 401 (" + string(e.Reason) + ")", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); ok {
		return "answer 2xx and log the event", e.RequestID, e.RayID, e.Retryable
	}
	if e, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err); ok {
		return "answer 413 and log the event", e.RequestID, e.RayID, e.Retryable
	}
	return "an error this version of the example doesn't know", "", "", false
}

// searchCreated is the advice for an error of PerformSearch that carries a SearchID, except a typed not_found: the
// search exists and was charged, so performing it again would charge a second one.
func searchCreated(searchID string) string {
	return "search " + searchID + " was created: call WaitForSearch with it, and don't perform the search again"
}

// responseAdvice branches on the error type of an *APIError with errors.Is, with a default for types a later
// server adds.
func responseAdvice(err error, apiErr *alsoasked.APIError) string {
	switch {
	case errors.Is(err, alsoasked.ErrAuthentication):
		return "check the API key, and that API access is on for the account"
	case errors.Is(err, alsoasked.ErrInsufficientPlan):
		return "the plan has no API access"
	case errors.Is(err, alsoasked.ErrInsufficientCredits):
		return "buy credits, or wait for the plan's credits to reset"
	case errors.Is(err, alsoasked.ErrBadRequest):
		return "the request body wasn't valid JSON"
	case errors.Is(err, alsoasked.ErrValidation):
		messages := make([]string, 0, len(apiErr.FieldErrors))
		for _, fieldError := range apiErr.FieldErrors {
			if fieldError.Field != nil {
				messages = append(messages, *fieldError.Field+": "+fieldError.Message)
			} else {
				messages = append(messages, fieldError.Message)
			}
		}
		return strings.Join(messages, "; ")
	case errors.Is(err, alsoasked.ErrNotFound):
		return "the search isn't in the search history"
	case errors.Is(err, alsoasked.ErrUnknownEndpoint):
		return "check that the base URL ends with /v1.1"
	case errors.Is(err, alsoasked.ErrMethodNotAllowed):
		return "check the base URL; the method isn't allowed there (allowed: " + apiErr.Allow + ")"
	case errors.Is(err, alsoasked.ErrIdempotencyKeyMismatch):
		return "use a new idempotency key for a different search"
	case errors.Is(err, alsoasked.ErrRateLimit):
		return "wait for RetryAfter, then try again"
	case errors.Is(err, alsoasked.ErrServer):
		return "try again; no search was charged"
	default:
		return "HTTP " + strconv.Itoa(apiErr.StatusCode) + ": try again later, and give support the request ID"
	}
}

// snippet:end
