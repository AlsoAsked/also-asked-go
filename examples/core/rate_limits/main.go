// Let the client wait out a short 429, then read the budget from the response.

// snippet:start rate_limits op.getAccount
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
	// WithMaxRetryWait is the longest Retry-After the client sleeps through (60 seconds by default); a longer usable
	// one, or any usable one with 0, returns the rate limit error at once. A 429 with no usable Retry-After still
	// retries with backoff.
	client, err := alsoasked.NewClientFromEnv(alsoasked.WithMaxRetryWait(60 * time.Second))
	if err != nil {
		log.Fatal(err)
	}
	account, err := client.GetAccount(context.Background())
	if err != nil {
		if apiErr, ok := errors.AsType[*alsoasked.APIError](err); ok && errors.Is(err, alsoasked.ErrRateLimit) && apiErr.RetryAfter != nil {
			fmt.Println("Rate limited; retry after", *apiErr.RetryAfter)
		}
		log.Fatal(err)
	}
	if meta := account.Meta; meta != nil && meta.RateLimit != nil {
		fmt.Printf("%d of %d requests left\n", meta.RateLimit.Remaining, meta.RateLimit.Limit)
		if meta.RateLimit.Remaining == 0 {
			// ResetAt is the end of the window: pace a long run by waiting for it.
			time.Sleep(time.Until(meta.RateLimit.ResetAt))
		}
	}
	fmt.Println("Credits:", account.Credits)
}

// snippet:end
