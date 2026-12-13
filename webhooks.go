package alsoasked

import "net/http"

// VerifyWebhook verifies a webhook delivery, then parses it. rawBody is the
// request body exactly as received; headers are the request headers, looked up
// case-insensitively; signingKey is the webhook signing key, usually from
// ALSOASKED_WEBHOOK_SIGNING_KEY.
//
// The checks run in a fixed order: both headers are present, the timestamp is
// well-formed, the signature is well-formed, the signature (HMAC-SHA384 over
// the body, a dot and the timestamp, compared in constant time) matches, and
// the timestamp is within 300 seconds of the local clock, either way. A header
// value is trimmed of spaces and tabs, and one that is then empty counts as
// missing. A failure is a [*WebhookVerificationError]; answer it with 401. An
// authentic body that is empty, starts with a UTF-8 byte order mark or can't be
// decoded is a [*WebhookMalformedBodyError]; answer it with a 2xx and log it. A
// signing key that is empty, or whose first or last character is a space or
// outside printable ASCII, is a [*ConfigurationError]; the key is never
// trimmed.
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
// Past the cap it stops reading and returns a [*WebhookBodyTooLargeError],
// before any header check; answer it with 413. It takes the body as received,
// so no middleware may have read or decoded it.
func VerifyWebhookRequest(r *http.Request, signingKey string, opts ...WebhookOption) (*WebhookEvent, error) {
	panic(notImplemented)
}
