// Walk the whole search history, and resume from the error's page after a rate limit.

// snippet:start iterate_searches helper.iterateSearches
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
	client, err := alsoasked.NewClientFromEnv(
		// Production: leave WithMaxRetryWait at its default; 0 returns the first rate limit at once, to show the resume below.
		alsoasked.WithMaxRetryWait(0),
	)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	seen := map[string]bool{}
	page := 1
	for page != 0 {
		resumeAt := 0
		for summary, err := range client.IterateSearches(ctx, page, 2) {
			if err != nil {
				apiErr, ok := errors.AsType[*alsoasked.APIError](err)
				if !ok || !errors.Is(err, alsoasked.ErrRateLimit) || apiErr.RetryAfter == nil {
					log.Fatal(err)
				}
				fmt.Println("Rate limited; retry after", *apiErr.RetryAfter)
				time.Sleep(*apiErr.RetryAfter)
				// The error's Page is the page to resume from.
				resumeAt = apiErr.Page
				break
			}
			if seen[summary.ID] {
				continue
			}
			seen[summary.ID] = true
			if summary.IsDeleted() {
				fmt.Printf("%s: deleted\n", summary.ID)
			} else {
				status := "unknown"
				if summary.Status != nil {
					status = string(*summary.Status)
				}
				fmt.Printf("%s: %s\n", summary.ID, status)
			}
		}
		page = resumeAt
	}
}

// snippet:end
