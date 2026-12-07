// Package alsoasked is the Go client for the AlsoAsked API v1.1: perform
// searches, read the search history and verify webhook events.
//
// Import it with the explicit alias:
//
//	import alsoasked "github.com/AlsoAsked/also-asked-go"
//
// This version is a signature-only stub: every call panics with "not
// implemented", and nothing is published.
//
// Errors: responses come back as [*APIError], matched with [errors.Is] on the
// Err sentinels ([ErrRateLimit], [ErrValidation] and the rest); errors that
// carry data are typed and matched with [errors.As] or [errors.AsType]
// ([*SearchOutcomeUnknownError], [*APIConnectionError] and the rest). There is
// no catch-all error type.
package alsoasked

// notImplemented is the panic value of every stub body.
const notImplemented = "alsoasked: not implemented (signature-only stub)"
