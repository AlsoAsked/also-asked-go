// About 1,000 terms in batches: start each batch, wait for it, pace by the rate limit and stop at a long rate limit.

// snippet:start bulk_search op.startSearch helper.waitForSearch
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

const batchSize = 100

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	terms := make([]string, 1000)
	for number := range terms {
		terms[number] = fmt.Sprintf("how to grow broad beans %d", number)
	}

	var stillRunning []string
	for start := 0; start < len(terms); start += batchSize {
		number := start / batchSize
		started, err := startBatch(ctx, client, terms[start:min(start+batchSize, len(terms))])
		if apiErr, ok := errors.AsType[*alsoasked.APIError](err); ok && errors.Is(err, alsoasked.ErrRateLimit) {
			// Longer than WithMaxRetryWait: stop here and start again from this batch later.
			var wait time.Duration
			if apiErr.RetryAfter != nil {
				wait = *apiErr.RetryAfter
			}
			fmt.Printf("Rate limited at batch %d; start again from it after %s\n", number, wait)
			break
		}
		if err != nil {
			log.Fatal(err)
		}

		search, err := client.WaitForSearch(ctx, started.ID)
		if timeout, ok := errors.AsType[*alsoasked.SearchWaitTimeoutError](err); ok {
			// The batch is still running: keep its ID, and get it later with GetSearch.
			stillRunning = append(stillRunning, timeout.SearchID)
			continue
		}
		if err != nil {
			log.Fatal(err)
		}
		status := "unknown"
		if search.Status != nil {
			status = string(*search.Status)
		}
		fmt.Printf("Batch %d: %s %s\n", number, search.ID, status)
		if meta := search.Meta; meta != nil && meta.RateLimit != nil {
			fmt.Printf("  %d requests left\n", meta.RateLimit.Remaining)
			if meta.RateLimit.Remaining == 0 {
				time.Sleep(time.Until(meta.RateLimit.ResetAt))
			}
		}
	}
	if len(stillRunning) > 0 {
		fmt.Println("Still running:", strings.Join(stillRunning, ", "))
	}
}

// startBatch starts one batch. After an unknown outcome it sends the batch once more with the same key, so it can't
// start twice.
func startBatch(ctx context.Context, client *alsoasked.Client, batch []string) (*alsoasked.Search, error) {
	// NotifyWebhooks false keeps webhook bodies of this size off your endpoint: poll with WaitForSearch instead.
	options := &alsoasked.SearchOptions{NotifyWebhooks: new(false)}
	search, err := client.StartSearch(ctx, batch, options)
	if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
		options.IdempotencyKey = unknown.IdempotencyKey
		return client.StartSearch(ctx, batch, options)
	}
	return search, err
}

// snippet:end
