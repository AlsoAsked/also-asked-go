// Command idempotency_key creates the idempotency key before the call and keeps it with the job.
package main

import (
	"context"
	"fmt"
	"log"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	// snippet:start idempotency_key helper.newIdempotencyKey
	terms := []string{"When to plant out broad beans?"}

	// Once, when you create the job. Store it with the job.
	key := client.NewIdempotencyKey()

	// Each time the job runs. A repeat returns the search the key created and doesn't charge again.
	search, err := client.PerformSearch(context.Background(), terms, &alsoasked.SearchOptions{IdempotencyKey: key})
	if err != nil {
		log.Fatal(err)
	}
	status := "unknown"
	if search.Status != nil {
		status = string(*search.Status)
	}
	fmt.Printf("Search %s: %s\n", search.ID, status)
	// snippet:end
}
