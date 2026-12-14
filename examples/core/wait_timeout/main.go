// A wait bound ends in a *SearchWaitTimeoutError; keep waiting with the same search ID.

// snippet:start wait_timeout helper.waitForSearch op.performSearch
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
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	// Production: leave WithWaitTimeout at its default of 20 minutes; 3 seconds shows the timeout path here.
	search, err := client.PerformSearch(ctx, []string{"When to plant out broad beans?"}, nil, alsoasked.WithWaitTimeout(3*time.Second))
	if timeout, ok := errors.AsType[*alsoasked.SearchWaitTimeoutError](err); ok {
		fmt.Println("Still running:", timeout.SearchID)
		// The search exists and is paid for: wait for it, don't perform it again.
		search, err = client.WaitForSearch(ctx, timeout.SearchID)
	}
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
