package alsoasked

import "os"

const (
	apiKeyVariable  = "ALSOASKED_API_KEY" //nolint:gosec // The variable's name, not a credential.
	baseURLVariable = "ALSOASKED_BASE_URL"
)

// environmentValue returns an environment variable's value, or "" when it is
// unset. It is the one place the SDK reads the environment.
func environmentValue(name string) string {
	return os.Getenv(name) //nolint:forbidigo // The one place the environment is read.
}
