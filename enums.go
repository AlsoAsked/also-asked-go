package alsoasked

// Environment is the API a key belongs to: live or sandbox. It is an open enum:
// a value this version has no constant for keeps its raw string.
type Environment string

const (
	// EnvironmentLive is the live API ("live"), at https://alsoaskedapi.com/v1.1.
	EnvironmentLive Environment = "live"
	// EnvironmentSandbox is the sandbox API ("sandbox"), at
	// https://sandbox.alsoaskedapi.com/v1.1.
	EnvironmentSandbox Environment = "sandbox"
)

// PlanType is the plan of an account. It is an open enum: a value this version
// has no constant for keeps its raw string.
type PlanType string

const (
	// PlanTypeFree is the free plan ("free").
	PlanTypeFree PlanType = "free"
	// PlanTypeBasic is the Basic plan ("basic").
	PlanTypeBasic PlanType = "basic"
	// PlanTypeLite is the Lite plan ("lite").
	PlanTypeLite PlanType = "lite"
	// PlanTypePro is the Pro plan ("pro").
	PlanTypePro PlanType = "pro"
)

// SearchStatus is the status of a search. It is an open enum: a value this
// version has no constant for keeps its raw string, and [Search.IsComplete]
// decides from the queries whether such a search is complete.
type SearchStatus string

const (
	// SearchStatusQueueing means the search is waiting to be queued ("queueing").
	SearchStatusQueueing SearchStatus = "queueing"
	// SearchStatusPending means the search is queued ("pending").
	SearchStatusPending SearchStatus = "pending"
	// SearchStatusRunning means the search is running ("running").
	SearchStatusRunning SearchStatus = "running"
	// SearchStatusFetching means the search is fetching its results ("fetching").
	SearchStatusFetching SearchStatus = "fetching"
	// SearchStatusError means the search is complete and every term failed
	// ("error").
	SearchStatusError SearchStatus = "error"
	// SearchStatusNoResults means the search is complete and found no questions
	// ("no_results").
	SearchStatusNoResults SearchStatus = "no_results"
	// SearchStatusSuccess means the search is complete ("success"); some of its
	// queries can still have failed.
	SearchStatusSuccess SearchStatus = "success"
)

// QueryStatus is the status of one term's query. It is an open enum: a value
// this version has no constant for keeps its raw string.
type QueryStatus string

const (
	// QueryStatusSuccess means the term's questions were found ("success"); the
	// results can still be empty.
	QueryStatusSuccess QueryStatus = "success"
	// QueryStatusNoResults means the term has no questions ("no_results").
	QueryStatusNoResults QueryStatus = "no_results"
	// QueryStatusError means the term failed ("error"); the server refunds it.
	QueryStatusError QueryStatus = "error"
)

// WebhookEventType is the event type of a webhook event, from the signed body's
// event_type field. It is an open enum: a value this version has no constant
// for keeps its raw string. Branch on the search status, not on it.
type WebhookEventType string

const (
	// WebhookEventTypeSearchCreated is sent when a search is created
	// ("search_created").
	WebhookEventTypeSearchCreated WebhookEventType = "search_created"
	// WebhookEventTypeSearchStarted is sent when a search starts
	// ("search_started").
	WebhookEventTypeSearchStarted WebhookEventType = "search_started"
	// WebhookEventTypeSearchSucceeded is sent when a search completes
	// ("search_succeeded").
	WebhookEventTypeSearchSucceeded WebhookEventType = "search_succeeded"
	// WebhookEventTypeSearchFailed is sent when a search fails ("search_failed").
	WebhookEventTypeSearchFailed WebhookEventType = "search_failed"
)

// WebhookFormat is the body format of a webhook event, derived by the SDK: v1.1
// when the body has an event_id, otherwise v1.
type WebhookFormat string

const (
	// WebhookFormatV1 is the v1 body of a search made through API v1 ("v1"), parsed
	// best-effort.
	WebhookFormatV1 WebhookFormat = "v1"
	// WebhookFormatV11 is the v1.1 body ("v1.1").
	WebhookFormatV11 WebhookFormat = "v1.1"
)

// WebhookVerificationReason says why [VerifyWebhook] refused a delivery, in
// [WebhookVerificationError.Reason].
type WebhookVerificationReason string

const (
	// WebhookVerificationReasonMissingHeader means the signature or timestamp
	// header is missing ("missing_header").
	WebhookVerificationReasonMissingHeader WebhookVerificationReason = "missing_header"
	// WebhookVerificationReasonInvalidTimestamp means the timestamp header isn't 1
	// to 12 ASCII digits ("invalid_timestamp").
	WebhookVerificationReasonInvalidTimestamp WebhookVerificationReason = "invalid_timestamp"
	// WebhookVerificationReasonInvalidSignatureFormat means the signature header
	// isn't 96 hex characters ("invalid_signature_format").
	WebhookVerificationReasonInvalidSignatureFormat WebhookVerificationReason = "invalid_signature_format"
	// WebhookVerificationReasonSignatureMismatch means the signature doesn't match
	// the body and timestamp ("signature_mismatch"); the usual cause is a body that
	// was parsed and serialised again.
	WebhookVerificationReasonSignatureMismatch WebhookVerificationReason = "signature_mismatch"
	// WebhookVerificationReasonTimestampOutsideTolerance means the delivery is
	// authentic but more than 300 seconds from the local clock
	// ("timestamp_outside_tolerance").
	WebhookVerificationReasonTimestampOutsideTolerance WebhookVerificationReason = "timestamp_outside_tolerance"
)
