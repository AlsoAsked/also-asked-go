// Package alsoaskedtest helps test code that handles AlsoAsked webhook events.
// Import it only from tests.
//
// This version is a signature-only stub: every call panics with "not
// implemented".
package alsoaskedtest

import (
	"net/http"
	"time"
)

// notImplemented is the panic value of every stub body.
const notImplemented = "alsoasked: not implemented (signature-only stub)"

// SignWebhookForTesting returns the X-AlsoAsked-Signature and
// X-AlsoAsked-Timestamp headers AlsoAsked would send with rawBody at timestamp,
// signed with signingKey, so a test can deliver a valid, a tampered, a stale or
// an other-environment event to its handler.
func SignWebhookForTesting(rawBody []byte, signingKey string, timestamp time.Time) http.Header {
	panic(notImplemented)
}

// SampleWebhookBody returns a new copy of a sample v1.1 webhook body: a
// successful sandbox search, for handler tests with [SignWebhookForTesting].
func SampleWebhookBody() []byte {
	panic(notImplemented)
}
