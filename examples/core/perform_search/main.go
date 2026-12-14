// Perform a search with every search input set.

// snippet:start perform_search op.performSearch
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
	search, err := client.PerformSearch(
		context.Background(),
		[]string{"When to plant out broad beans?", "How to grow broad beans?", "When to harvest broad beans?"},
		&alsoasked.SearchOptions{
			Language:       alsoasked.LanguageEn,
			Region:         alsoasked.RegionGB,
			Depth:          new(3),
			Fresh:          new(false),
			NotifyWebhooks: new(true),
			Coordinates:    &alsoasked.Coordinates{Latitude: 51.5072, Longitude: -0.1276},
		},
	)
	if err != nil {
		log.Fatal(err)
	}
	for _, query := range search.Queries {
		fmt.Printf("%s: %s\n", query.Term, query.Status)
		if query.IsSuccess() {
			for result := range query.ResultsDepthFirst() {
				fmt.Println("  " + result.Question)
			}
		}
	}
}

// snippet:end
