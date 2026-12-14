package alsoasked

import "time"

// The base URLs of the two APIs, inferred from the key's prefix.
const (
	liveBaseURL    = "https://alsoaskedapi.com/v1.1"
	sandboxBaseURL = "https://sandbox.alsoaskedapi.com/v1.1"
)

// The key prefixes of the two APIs.
const (
	liveKeyPrefix    = "aa-live-"
	sandboxKeyPrefix = "aa-sandbox-"
)

// The SDK's defaults and limits, as conformance/contract/defaults.json states
// them.
const (
	// requestTimeoutSyncPost is the time to headers of a synchronous POST /search.
	requestTimeoutSyncPost = 130 * time.Second
	// requestTimeoutOther is the time to headers of every other request.
	requestTimeoutOther = 30 * time.Second
	// maxRetriesDefault is the default of WithMaxRetries.
	maxRetriesDefault = 2
	// maxRetryWaitDefault is the default of WithMaxRetryWait.
	maxRetryWaitDefault = 60 * time.Second
	// waitTimeoutDefault is the default of WithWaitTimeout.
	waitTimeoutDefault = 20 * time.Minute
	// backoffBase is the first retry's backoff, before jitter.
	backoffBase = time.Second
	// backoffCap is the largest backoff, before jitter.
	backoffCap = 8 * time.Second
	// conflictMinimumWait is the floor of a 409's Retry-After.
	conflictMinimumWait = time.Second
	// conflictIntervalCap is the largest wait between 409 retries.
	conflictIntervalCap = 30 * time.Second
	// startSearchConflictBudget is how long StartSearch keeps retrying a 409.
	startSearchConflictBudget = 15 * time.Second
	// bodyInactivityLimit is the longest gap without body bytes.
	bodyInactivityLimit = 30 * time.Second
	// serverSynchronousWait is how long the server holds a synchronous POST.
	serverSynchronousWait = 90 * time.Second
	// asyncFirstMargin is added to serverSynchronousWait in the async-first rule.
	asyncFirstMargin = 10 * time.Second
	// pollInterval is the wait between the polls after pollGaps.
	pollInterval = 60 * time.Second
	// bodyExcerptLimit is the most code points of a body excerpt.
	bodyExcerptLimit = 500
	// webhookMaxBodyBytes is the default body cap of VerifyWebhookRequest.
	webhookMaxBodyBytes int64 = 1 << 30
	// webhookTolerance is the timestamp tolerance of a webhook, in seconds.
	webhookTolerance = 300
	// idempotencyKeyRetention is how long a search exists under its key.
	idempotencyKeyRetention = 24 * time.Hour
	// idempotencyKeyClaimTimeout is when the server frees an abandoned key claim.
	idempotencyKeyClaimTimeout = 6 * time.Minute
	// iterateSearchesCount is the default page size of IterateSearches.
	iterateSearchesCount = 100
	// retryAfterJitter is the largest jitter added to a Retry-After sleep.
	retryAfterJitter = time.Second
	// maxRetryAfter is the longest Retry-After the SDK uses or reports: 365 days.
	maxRetryAfter = 365 * 24 * time.Hour
)

// pollGaps are the waits before the first polls; pollInterval follows.
var pollGaps = [...]time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second}
