// Command start_and_wait starts a search and waits for its results.
package main

import (
	"context"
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
	// snippet:start start_and_wait op.startSearch helper.waitForSearch helper.Search.isComplete
	ctx := context.Background()
	pending, err := client.StartSearch(ctx, []string{"When to plant out broad beans?"}, nil)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Started %s, complete: %t\n", pending.ID, pending.IsComplete())

	search, err := client.WaitForSearch(ctx, pending.ID, alsoasked.WithWaitTimeout(2*time.Minute))
	if err != nil {
		log.Fatal(err)
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Printf("%s: %s\n", search.ID, status)
	// snippet:end
}
