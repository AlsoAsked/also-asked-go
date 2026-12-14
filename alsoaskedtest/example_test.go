package alsoaskedtest_test

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// ExampleSampleWebhookBody reads the sample event a handler test can send.
func ExampleSampleWebhookBody() {
	var event struct {
		EventType   string `json:"event_type"`
		Environment string `json:"environment"`
	}
	if err := json.Unmarshal(alsoaskedtest.SampleWebhookBody(), &event); err != nil {
		panic(err)
	}
	fmt.Println(event.EventType, event.Environment)
	// Output: search_succeeded live
}

// ExampleSignWebhookForTesting signs a body the way AlsoAsked does.
func ExampleSignWebhookForTesting() {
	body := alsoaskedtest.SampleWebhookBody()
	headers := alsoaskedtest.SignWebhookForTesting(body, "a-test-signing-key", time.Unix(1_800_000_000, 0))

	fmt.Println(headers.Get("X-Alsoasked-Timestamp"), len(headers.Get("X-Alsoasked-Signature")))
	// Output: 1800000000 96
}
