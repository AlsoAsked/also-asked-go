// Bound a call with the request timeout and a context deadline, and resend with the key made before the call.

// snippet:start timeouts_and_cancellation op.performSearch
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
	terms := []string{"When to plant out broad beans?"}
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	// Created before the call, so it survives a timeout or a cancel.
	options := &alsoasked.SearchOptions{IdempotencyKey: client.NewIdempotencyKey()}

	impatient, err := alsoasked.NewClientFromEnv(
		// Production: leave WithRequestTimeout at its default (30 seconds, 130 for PerformSearch); 1 ms reaches the
		// timeout path here.
		alsoasked.WithRequestTimeout(time.Millisecond),
		alsoasked.WithMaxRetries(0), // Production: leave at the default of 2; 0 shows the first timeout at once.
	)
	if err != nil {
		log.Fatal(err)
	}
	if _, callErr := impatient.GetAccount(context.Background()); callErr != nil {
		if timeout, ok := errors.AsType[*alsoasked.APITimeoutError](callErr); ok {
			fmt.Println("Timed out; attempts:", timeout.Attempts)
		}
	}
	if _, callErr := impatient.PerformSearch(context.Background(), terms, options); callErr != nil {
		if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](callErr); ok {
			fmt.Println("Outcome unknown; the error carries the key:", unknown.IdempotencyKey == options.IdempotencyKey)
		}
	}

	// A context deadline bounds the whole call, retries included. Cancelling doesn't stop or refund a search, and the
	// key still identifies it.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	search, err := client.PerformSearch(ctx, terms, options)
	if err != nil {
		log.Fatal(err)
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Printf("Search %s: %s\n", search.ID, status)
}

// snippet:end
