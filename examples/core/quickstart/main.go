// snippet:start quickstart ctor.fromEnv op.performSearch helper.Query.isSuccess helper.Query.resultsDepthFirst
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
		[]string{"how to brew coffee"},
		&alsoasked.SearchOptions{Language: alsoasked.LanguageEn, Region: alsoasked.RegionGB},
	)
	if err != nil {
		log.Fatal(err)
	}
	for _, query := range search.Queries {
		fmt.Println(query.Term)
		if !query.IsSuccess() {
			fmt.Println("  status:", query.Status)
		}
		for result := range query.ResultsDepthFirst() {
			fmt.Println("  " + result.Question)
		}
	}
	if credits := search.Meta.Credits; credits != nil {
		fmt.Println("Credits left:", *credits)
	}
}

// snippet:end
