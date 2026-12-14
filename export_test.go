package alsoasked

import (
	"context"
	"time"
)

// WithWebhookNowForTesting gives the external tests the webhook clock option.
func WithWebhookNowForTesting(now time.Time) WebhookOption {
	return withWebhookNow(func() time.Time { return now })
}

// SDKVersion is the SDK's version, which the conformance results file records.
const SDKVersion = version

// RunnerSeams are the internal seams the conformance runner replaces; a nil
// or zero field leaves the library's own in place.
type RunnerSeams struct {
	Now                 func() time.Time
	Sleep               func(ctx context.Context, d time.Duration) error
	Random              func() float64
	NewKey              func() string
	BodyInactivityLimit time.Duration
	OnAttempt           func(timeToHeaders time.Duration)
}

// SeamOptions turns the seams into the client options that attach them.
func SeamOptions(s RunnerSeams) []ClientOption {
	set := realSeams()
	if s.Now != nil {
		set.now = s.Now
	}
	if s.Sleep != nil {
		set.sleep = s.Sleep
	}
	if s.Random != nil {
		set.random = s.Random
	}
	if s.NewKey != nil {
		set.newKey = s.NewKey
	}
	if s.BodyInactivityLimit > 0 {
		set.bodyInactivityLimit = s.BodyInactivityLimit
	}
	if s.OnAttempt != nil {
		set.onAttempt = s.OnAttempt
	}
	return []ClientOption{withSeams(set)}
}

// WebhookNowOptions turns the webhook clock into the options that set it.
func WebhookNowOptions(now func() time.Time) []WebhookOption {
	return []WebhookOption{withWebhookNow(now)}
}

// ClientBaseURL is the base URL a client sends to.
func ClientBaseURL(c *Client) string {
	return c.cfg.baseURL
}

// ResolvedDefaults is the constructed client's resolved options and limits,
// in the contract's "defaults" dump, durations in seconds.
func ResolvedDefaults(c *Client) map[string]any {
	cfg := c.cfg
	var requestTimeout any = map[string]any{
		"synchronousPerformSearchPost": requestTimeoutSyncPost.Seconds(),
		"other":                        requestTimeoutOther.Seconds(),
	}
	if cfg.requestTimeout > 0 {
		requestTimeout = cfg.requestTimeout.Seconds()
	}
	gaps := make([]any, 0, len(pollGaps))
	for _, gap := range pollGaps {
		gaps = append(gaps, gap.Seconds())
	}
	return map[string]any{
		"requestTimeout": requestTimeout, "maxRetries": cfg.maxRetries, "maxRetryWait": cfg.maxRetryWait.Seconds(),
		"waitTimeout": waitTimeoutDefault.Seconds(), "backoffBase": backoffBase.Seconds(),
		"backoffCap": backoffCap.Seconds(), "retryAfterJitter": []any{0.0, retryAfterJitter.Seconds()},
		"conflictMinimumWait": conflictMinimumWait.Seconds(), "conflictIntervalCap": conflictIntervalCap.Seconds(),
		"startSearchConflictBudget": startSearchConflictBudget.Seconds(),
		"bodyInactivityLimit":       cfg.seams.bodyInactivityLimit.Seconds(),
		"serverSynchronousWait":     serverSynchronousWait.Seconds(), "asyncFirstMargin": asyncFirstMargin.Seconds(),
		"pollGaps": gaps, "pollInterval": pollInterval.Seconds(), "bodyExcerptLength": bodyExcerptLimit,
		"webhookMaxBodyBytes": webhookMaxBodyBytes, "webhookTolerance": webhookTolerance,
		"idempotencyKeyRetention":    idempotencyKeyRetention.Seconds(),
		"idempotencyKeyClaimTimeout": idempotencyKeyClaimTimeout.Seconds(),
		"iterateSearchesCount":       iterateSearchesCount,
	}
}
