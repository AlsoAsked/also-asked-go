// List one page of the search history, and read the rate limit from its response.

// snippet:start list_searches op.listSearches helper.SearchSummary.isDeleted
package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	client, err := alsoasked.NewClientFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	page, err := client.ListSearches(context.Background(), 1, 4)
	if err != nil {
		log.Fatal(err)
	}
	for _, summary := range page.Results {
		if summary.IsDeleted() {
			fmt.Printf("%s: deleted\n", summary.ID)
			continue
		}
		status := "unknown"
		if summary.Status != nil {
			status = string(*summary.Status)
		}
		fmt.Printf("%s: %s %s\n", summary.ID, status, strings.Join(summary.Terms, ", "))
	}
	fmt.Printf("Page %d of %d searches\n", page.Page, page.Total)
	if meta := page.Meta; meta != nil && meta.RateLimit != nil {
		fmt.Println("Rate limit remaining:", meta.RateLimit.Remaining)
	}
}

// snippet:end
