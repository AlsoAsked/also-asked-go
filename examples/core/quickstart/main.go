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
	search, err := client.PerformSearch(context.Background(), []string{"how to brew coffee"}, nil)
	if err != nil {
		log.Fatal(err)
	}
	for _, query := range search.Queries {
		if query.IsSuccess() {
			fmt.Println(query.Term)
			for result := range query.ResultsDepthFirst() {
				fmt.Println("  " + result.Question)
			}
		} else {
			fmt.Printf("%s: %s\n", query.Term, query.Status)
		}
	}
	if credits := search.Meta.Credits; credits != nil {
		fmt.Println("credits:", *credits)
	}
}

// snippet:end
