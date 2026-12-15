// Package alsoaskedtest helps test code, and the shipped examples, handle
// AlsoAsked webhook events. Import it from tests and test helpers.
package alsoaskedtest

import (
	"crypto/hmac"
	"crypto/sha512"
	_ "embed" // For the sample body.
	"encoding/hex"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// sampleBody is a copy of the conformance suite's
// webhooks/bodies/server-test/full-success-depth-3-v1.1.json. A module zip
// doesn't hold the submodule, so a test compares the two.
//
//go:embed sample-webhook-body.body
var sampleBody []byte

// SignWebhookForTesting returns the X-AlsoAsked-Signature and
// X-AlsoAsked-Timestamp headers AlsoAsked would send with rawBody at timestamp,
// signed with signingKey, so a test can deliver a valid, a tampered, a stale or
// an other-environment event to its handler.
func SignWebhookForTesting(rawBody []byte, signingKey string, timestamp time.Time) http.Header {
	stamp := strconv.FormatInt(timestamp.Unix(), 10)
	mac := hmac.New(sha512.New384, []byte(signingKey))
	mac.Write(rawBody)
	mac.Write([]byte("."))
	mac.Write([]byte(stamp))
	headers := make(http.Header, 2)
	headers.Set("X-Alsoasked-Signature", hex.EncodeToString(mac.Sum(nil)))
	headers.Set("X-Alsoasked-Timestamp", stamp)
	return headers
}

// SampleWebhookBody returns a new copy of a sample v1.1 webhook body: a
// search_succeeded event for a successful live search at depth 3, the exact
// bytes of the conformance suite's full-success-depth-3-v1.1.json, for handler
// tests with [SignWebhookForTesting].
func SampleWebhookBody() []byte {
	return slices.Clone(sampleBody)
}
