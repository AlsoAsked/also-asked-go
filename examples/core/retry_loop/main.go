// Your own retry loop, with the idempotency key created once, outside the loop.

// snippet:start retry_loop op.performSearch helper.newIdempotencyKey
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	// The loop below does the retrying, so the client's own retries are off; for the SDK's retries, leave
	// WithMaxRetries at its default of 2.
	client, err := alsoasked.NewClientFromEnv(alsoasked.WithMaxRetries(0))
	if err != nil {
		log.Fatal(err)
	}
	terms := []string{"When to plant out broad beans?"}
	options := &alsoasked.SearchOptions{IdempotencyKey: client.NewIdempotencyKey()}

	for attempt := 1; ; attempt++ {
		search, err := client.PerformSearch(context.Background(), terms, options)
		if err == nil {
			status := "unknown"
			if search.Status != nil {
				status = string(*search.Status)
			}
			fmt.Printf("Search %s: %s\n", search.ID, status)
			return
		}
		_, unknown := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err)
		apiErr, isAPIError := errors.AsType[*alsoasked.APIError](err)
		retryable := isAPIError && apiErr.Retryable
		if attempt == 3 || (!unknown && !retryable) {
			log.Fatal(err)
		}
		if unknown {
			fmt.Printf("Attempt %d had an unknown outcome; resending with the same key\n", attempt)
		} else {
			fmt.Printf("Attempt %d failed; retrying\n", attempt)
		}
		time.Sleep(time.Duration(1<<attempt) * 10 * time.Millisecond) // Production: seconds, not milliseconds.
	}
}

// snippet:end
