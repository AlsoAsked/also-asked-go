package main

import (
	"context"
	"fmt"
	"log"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func main() {
	// snippet:start configuration ctor.fromEnv op.getAccount
	client, err := alsoasked.NewClientFromEnv(
		alsoasked.WithEnvironment(alsoasked.EnvironmentSandbox),
		// Production: leave WithMaxRetries at its default; 0 turns the client's retries off, so CI sees errors at once.
		alsoasked.WithMaxRetries(0),
	)
	if err != nil {
		log.Fatal(err)
	}
	account, err := client.GetAccount(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Credits:", account.Credits)
	// snippet:end
}
