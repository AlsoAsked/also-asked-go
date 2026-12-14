// Package alsoasked is the Go client for the AlsoAsked API v1.1: perform
// searches, read the search history and verify webhook events.
//
// Import it with the explicit alias:
//
//	import alsoasked "github.com/AlsoAsked/also-asked-go"
//
// Errors: responses come back as [*APIError], matched with [errors.Is] on the
// Err sentinels ([ErrRateLimit], [ErrValidation] and the rest); errors that
// carry data are typed and matched with [errors.As] or [errors.AsType]
// ([*SearchOutcomeUnknownError], [*APIConnectionError] and the rest). There is
// no catch-all error type.
package alsoasked
