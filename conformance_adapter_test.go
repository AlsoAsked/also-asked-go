package alsoasked

import (
	"context"
	"time"
)

// cfRunnerSeams are the internal seams a scenario replaces; a nil or zero field
// leaves the library's own in place.
type cfRunnerSeams struct {
	now                 func() time.Time
	sleep               func(ctx context.Context, d time.Duration) error
	random              func() float64
	newKey              func() string
	bodyInactivityLimit time.Duration
	onAttempt           func(timeToHeaders time.Duration)
}

// cfSeamOptions turns the seams into the client options that attach them.
func cfSeamOptions(s cfRunnerSeams) []ClientOption {
	set := realSeams()
	if s.now != nil {
		set.now = s.now
	}
	if s.sleep != nil {
		set.sleep = s.sleep
	}
	if s.random != nil {
		set.random = s.random
	}
	if s.newKey != nil {
		set.newKey = s.newKey
	}
	if s.bodyInactivityLimit > 0 {
		set.bodyInactivityLimit = s.bodyInactivityLimit
	}
	if s.onAttempt != nil {
		set.onAttempt = s.onAttempt
	}
	return []ClientOption{withSeams(set)}
}

// cfWebhookNowOptions turns the webhook clock into the options that set it.
func cfWebhookNowOptions(now func() time.Time) []WebhookOption {
	return []WebhookOption{withWebhookNow(now)}
}

// cfClientBaseURL is the base URL a client sends to.
func cfClientBaseURL(c *Client) string {
	return c.cfg.baseURL
}

// cfResolvedDefaults is the constructed client's resolved options and
// limits, in the contract's "defaults" dump, durations in seconds.
func cfResolvedDefaults(c *Client) cfJSONObject {
	cfg := c.cfg
	var requestTimeout any = cfJSONObject{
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
	return cfJSONObject{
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
