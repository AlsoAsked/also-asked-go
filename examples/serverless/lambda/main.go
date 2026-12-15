// A Lambda-style handler: start the search and answer 202, and let the webhook deliver the result.

// snippet:start serverless op.startSearch option.maxRetryWait
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// request and response stand in for the event types of your platform, such as the API Gateway ones.
type request struct {
	Terms          []string
	IdempotencyKey string // The caller's own key for this request, so a retried invocation can't charge twice.
}

type response struct {
	StatusCode     int
	RetryAfter     string
	IdempotencyKey string
	SearchID       string
}

func main() {
	// Create the client once per execution environment, outside the handler.
	client, err := alsoasked.NewClientFromEnv(
		// Serverless: a handler must not sleep through a rate limit, so a usable Retry-After longer than 0 returns the
		// rate limit error at once and the handler answers 429. A 429 with no usable Retry-After still retries with
		// backoff, so pair this with WithMaxRetries(0) when the handler must never retry. Elsewhere, leave
		// WithMaxRetryWait at its default of 60 seconds.
		alsoasked.WithMaxRetryWait(0),
	)
	if err != nil {
		log.Fatal(err)
	}
	// On Lambda, lambda.Start(handler) calls the handler with each invocation's context.
	result := handler(context.Background(), client, request{
		Terms:          []string{"When to plant out broad beans?"},
		IdempotencyKey: "serverless-example-request-1",
	})
	fmt.Println(result.StatusCode, result.IdempotencyKey, result.SearchID)
}

// handler starts a search and returns at once. Use StartSearch and a webhook, not PerformSearch, which waits 15 to 30
// seconds or more.
func handler(ctx context.Context, client *alsoasked.Client, in request) response {
	// A deadline on each call, below the invocation's own: the context also carries the platform's deadline.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	search, err := client.StartSearch(ctx, in.Terms, &alsoasked.SearchOptions{IdempotencyKey: in.IdempotencyKey})
	if err != nil {
		return failure(err, in.IdempotencyKey)
	}
	return response{StatusCode: http.StatusAccepted, IdempotencyKey: in.IdempotencyKey, SearchID: search.ID}
}

// failure answers a refused call.
func failure(err error, key string) response {
	if apiErr, ok := errors.AsType[*alsoasked.APIError](err); ok && errors.Is(err, alsoasked.ErrRateLimit) {
		result := response{StatusCode: http.StatusTooManyRequests, IdempotencyKey: key}
		if apiErr.RetryAfter != nil {
			result.RetryAfter = strconv.Itoa(int(apiErr.RetryAfter.Seconds()))
		}
		return result
	}
	// The outcome is unknown or the call failed: the caller sends the same request again with the same key.
	log.Printf("start search: %v", err)
	return response{StatusCode: http.StatusBadGateway, IdempotencyKey: key}
}

// snippet:end
