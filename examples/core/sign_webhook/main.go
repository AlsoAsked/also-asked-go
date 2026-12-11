package main

import (
	"fmt"
	"log"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

func main() {
	// snippet:start sign_webhook helper.signWebhookForTesting helper.sampleWebhookBody helper.verifyWebhook
	body := alsoaskedtest.SampleWebhookBody()
	headers := alsoaskedtest.SignWebhookForTesting(body, "a-test-signing-key", time.Now())

	event, err := alsoasked.VerifyWebhook(body, headers, "a-test-signing-key")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Event %s for search %s\n", *event.EventID, event.Search.ID)
	// snippet:end
}
