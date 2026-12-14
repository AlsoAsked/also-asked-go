// Delete a search from the search history.

// snippet:start delete_search op.deleteSearch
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
	meta, err := client.DeleteSearch(context.Background(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Deleted; request ID", meta.RequestID)
}

// snippet:end
