// Get one search and print every question, depth first.

// snippet:start get_search op.getSearch helper.Search.resultsDepthFirst helper.Query.resultsDepthFirst helper.Result.resultsDepthFirst helper.Search.isDeleted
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
	search, err := client.GetSearch(context.Background(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
	if err != nil {
		log.Fatal(err)
	}
	if search.IsDeleted() {
		fmt.Println("The search was deleted")
	}
	for result := range search.ResultsDepthFirst() {
		fmt.Println(result.Question)
		// result.ResultsDepthFirst() walks only that question's descendants, and a query has one too:
		// query.ResultsDepthFirst().
	}
}

// snippet:end
