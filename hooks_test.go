package alsoasked

// withSeams replaces the seams of the client NewClient builds: clock, sleep,
// randomness, key generation and the observers. Only tests use it.
func withSeams(s seams) ClientOption {
	return ClientOption{apply: func(settings *settings) {
		settings.seams = &s
	}}
}
