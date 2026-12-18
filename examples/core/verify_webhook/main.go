// Verify a webhook event from its raw bytes and headers, as a handler would, with no framework.

// snippet:start verify_webhook helper.verifyWebhook helper.signWebhookForTesting helper.sampleWebhookBody
package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

func main() {
	signingKey := os.Getenv("ALSOASKED_WEBHOOK_SIGNING_KEY")
	body := alsoaskedtest.SampleWebhookBody()
	signed := alsoaskedtest.SignWebhookForTesting(body, signingKey, time.Now())

	// A delivery without the signature headers is rejected.
	handle(body, http.Header{"Content-Type": {"application/json"}}, signingKey, alsoasked.EnvironmentLive)
	// A signed delivery from another environment is acknowledged and ignored.
	handle(body, signed, signingKey, alsoasked.EnvironmentSandbox)
	// A signed delivery from this app's environment is accepted.
	handle(body, signed, signingKey, alsoasked.EnvironmentLive)
}

// handle prints what to answer a delivery with.
//
//nolint:unparam // The example shows the status each delivery gets even though main prints only the messages.
func handle(rawBody []byte, headers http.Header, signingKey string, appEnvironment alsoasked.Environment) int {
	event, err := alsoasked.VerifyWebhook(rawBody, headers, signingKey)
	if err != nil {
		return refused(err)
	}
	// One signing key signs live and sandbox: ignore the other environment's events, and any with no environment.
	if event.Environment == nil || *event.Environment != appEnvironment {
		fmt.Println("Ignored an event that is not from", appEnvironment)
		return http.StatusOK
	}
	fmt.Printf("Event %s for search %s\n", event.EventID, event.Search.ID)
	return http.StatusOK
}

// refused returns the status for a delivery that VerifyWebhook refused.
func refused(err error) int {
	if verification, ok := errors.AsType[*alsoasked.WebhookVerificationError](err); ok {
		fmt.Println("Rejected:", verification.Reason)
		return http.StatusUnauthorized
	}
	if _, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); ok {
		fmt.Println("Malformed body; log it and answer 2xx so it is not redelivered")
		return http.StatusOK
	}
	fmt.Println("Unexpected error:", err)
	return http.StatusInternalServerError
}

// snippet:end
