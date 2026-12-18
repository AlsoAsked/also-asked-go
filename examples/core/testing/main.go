// Test your own code with an injected http.RoundTripper and a signed webhook.

// snippet:start testing helper.verifyWebhook helper.signWebhookForTesting helper.sampleWebhookBody option.httpClient
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

const signingKey = "a-test-signing-key"

// fakeTransport answers every request with an account, without a network.
type fakeTransport struct{}

// RoundTrip returns the account response.
func (fakeTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	const account = `{"id":"6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb","name":"Example","email":"example@example.com",` +
		`"plan_type":"pro","credits":110,"web_credits":100,"api_credits":10,` +
		`"credits_reset_at":"2023-02-01T00:00:00+00:00","registered_at":"2023-01-01T00:00:00+00:00"}`
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       io.NopCloser(strings.NewReader(account)),
		Request:    request,
	}, nil
}

func main() {
	client, err := alsoasked.NewClient(
		"aa-sandbox-0000000000000000",
		alsoasked.WithHTTPClient(&http.Client{Transport: fakeTransport{}}),
	)
	if err != nil {
		log.Fatal(err)
	}
	account, err := client.GetAccount(context.Background())
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Credits:", account.Credits)

	body := alsoaskedtest.SampleWebhookBody()
	now := time.Now()
	deliveries := []struct {
		label  string
		sent   []byte
		signed time.Time
	}{
		{"valid", body, now},
		{"tampered", append(bytes.Clone(body), ' '), now},
		{"stale", body, now.Add(-10 * time.Minute)},
	}
	for _, delivery := range deliveries {
		// Signs the original body at the time shown: the tampered delivery sends different bytes.
		headers := alsoaskedtest.SignWebhookForTesting(body, signingKey, delivery.signed)
		event, err := alsoasked.VerifyWebhook(delivery.sent, headers, signingKey)
		if verification, ok := errors.AsType[*alsoasked.WebhookVerificationError](err); ok {
			fmt.Printf("%s: %s\n", delivery.label, verification.Reason)
			continue
		}
		if err != nil {
			log.Fatal(err)
		}
		if event.Environment == nil {
			fmt.Printf("%s: %s with no environment\n", delivery.label, event.EventID)
			continue
		}
		// A handler set up for the sandbox ignores this live event: compare event.Environment.
		fmt.Printf("%s: %s from %s\n", delivery.label, event.EventID, *event.Environment)
	}
}

// snippet:end
