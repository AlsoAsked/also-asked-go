package alsoasked

import "time"

// withSeams replaces the seams of the client NewClient builds: clock, sleep,
// randomness, key generation and the observers. Only tests use it.
func withSeams(s seams) ClientOption {
	return ClientOption{apply: func(settings *settings) {
		settings.seams = &s
	}}
}

// withWebhookNow replaces the clock that the tolerance check of VerifyWebhook
// and VerifyWebhookRequest reads. Only tests use it.
func withWebhookNow(now func() time.Time) WebhookOption {
	return WebhookOption{apply: func(settings *webhookSettings) {
		settings.now = now
	}}
}
