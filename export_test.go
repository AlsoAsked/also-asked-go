package alsoasked

import "time"

// WithWebhookNowForTesting gives the external tests the webhook clock option.
func WithWebhookNowForTesting(now time.Time) WebhookOption {
	return withWebhookNow(func() time.Time { return now })
}
