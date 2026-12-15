// Package alsoasked is the Go client for the AlsoAsked API v1.1: perform
// searches, read the search history and verify webhook events.
//
// Import it with the explicit alias:
//
//	import alsoasked "github.com/AlsoAsked/also-asked-go"
//
// A client reads ALSOASKED_API_KEY (and optionally ALSOASKED_BASE_URL) with
// [NewClientFromEnv], or takes the key directly with [NewClient]. The key's
// prefix picks the live or sandbox API; [WithBaseURL] points it elsewhere.
//
// Errors: API error responses come back as [*APIError], matched with
// [errors.Is] on the Err sentinels ([ErrRateLimit], [ErrValidation] and the
// rest); errors that carry data are typed and matched with [errors.As] or
// [errors.AsType] ([*SearchOutcomeUnknownError], [*APIConnectionError] and the
// rest). A 3xx or a 2xx body that doesn't decode is a
// [*UnexpectedResponseError]. There is no catch-all error type.
package alsoasked
