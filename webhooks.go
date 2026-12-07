package alsoasked

import "net/http"

// VerifyWebhook verifies a webhook delivery, then parses it. rawBody is the
// request body exactly as received; headers are the request headers, looked up
// case-insensitively; signingKey is the webhook signing key, usually from
// ALSOASKED_WEBHOOK_SIGNING_KEY.
//
// The checks run in a fixed order: the headers are present and well-formed, the
// signature (HMAC-SHA384 over the body, a dot and the timestamp, compared in
// constant time) matches, and the timestamp is within 300 seconds of the local
// clock, either way. A failure is a [*WebhookVerificationError]; answer it with
// 401. An authentic body that is empty or can't be decoded is a
// [*WebhookMalformedBodyError]; answer it with a 2xx and log it. A blank
// signing key, or one with whitespace at either end, is a
// [*ConfigurationError].
//
// VerifyWebhook has no body cap: the caller already holds the body. Call it
// inside the request handler and queue the event's Search.ID, never the raw
// request.
func VerifyWebhook(
	rawBody []byte, headers http.Header, signingKey string, opts ...WebhookOption,
) (*WebhookEvent, error) {
	panic(notImplemented)
}

// VerifyWebhookRequest reads r's body under the body cap ([WithMaxBodyBytes], 1
// GiB by default) and verifies it with r's headers, as [VerifyWebhook] does.
// Past the cap it stops reading and returns a [*WebhookBodyTooLargeError];
// answer it with 413. It takes the body as received, so no middleware may have
// read or decoded it.
func VerifyWebhookRequest(r *http.Request, signingKey string, opts ...WebhookOption) (*WebhookEvent, error) {
	panic(notImplemented)
}
