// Print the account's credits and plan, and the rate limit the response reports.

// snippet:start get_account op.getAccount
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
	account, err := client.GetAccount(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Plan:", account.PlanType)
	fmt.Printf("Credits: %d (plan %d, pay as you go %d)\n", account.Credits, account.PlanCredits, account.PayAsYouGoCredits)
	if meta := account.Meta; meta != nil && meta.RateLimit != nil {
		fmt.Printf("Rate limit: %d of %d left\n", meta.RateLimit.Remaining, meta.RateLimit.Limit)
	}
}

// snippet:end
