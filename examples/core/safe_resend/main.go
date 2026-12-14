// Resend an ambiguous POST with the same key and inputs after a *SearchOutcomeUnknownError.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	// snippet:start safe_resend op.performSearch
	// Production: leave WithMaxRetries at its default of 2; 0 shows the unknown outcome at once.
	client, err := alsoasked.NewClientFromEnv(alsoasked.WithMaxRetries(0))
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	search, err := client.PerformSearch(ctx, []string{"When to plant out broad beans?"}, nil)
	if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
		fmt.Println("Outcome unknown; resending with the same key")
		// The same terms in the same order, the same options and the key, before unknown.RetryBefore.
		options := unknown.SearchInputs.Options
		options.IdempotencyKey = unknown.IdempotencyKey
		search, err = client.PerformSearch(ctx, unknown.SearchInputs.Terms, &options)
	}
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
