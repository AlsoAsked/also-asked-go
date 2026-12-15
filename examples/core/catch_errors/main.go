// Command catch_errors shows the few error branches most handlers need.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	// snippet:start catch_errors op.performSearch
	search, err := client.PerformSearch(context.Background(), []string{"how to make cold brew"}, nil)
	if err == nil {
		fmt.Printf("Search %s is complete\n", search.ID)
		return
	}
	// The search may have been created and charged: resend it with this key, never a new one.
	if unknown, ok := errors.AsType[*alsoasked.SearchOutcomeUnknownError](err); ok {
		fmt.Println("The search may exist; send it again with the idempotency key", unknown.IdempotencyKey)
		return
	}
	// The classic errors.As; errors.AsType (Go 1.26) does the same without the variable.
	var apiErr *alsoasked.APIError
	switch {
	case !errors.As(err, &apiErr):
		fmt.Println(err) // The API sent no error response: a connection failure, a timeout, a bad argument.
	case errors.Is(err, alsoasked.ErrInsufficientCredits):
		fmt.Println("Out of credits")
	case errors.Is(err, alsoasked.ErrRateLimit) && apiErr.RetryAfter != nil:
		fmt.Println("Rate limited; retry after", *apiErr.RetryAfter)
	case errors.Is(err, alsoasked.ErrValidation):
		for _, fieldError := range apiErr.FieldErrors {
			if fieldError.Field != nil {
				fmt.Print(*fieldError.Field, ": ")
			}
			fmt.Println(fieldError.Message)
		}
	default:
		fmt.Printf("%v (request ID %q)\n", err, apiErr.RequestID)
	}
	// snippet:end
}
