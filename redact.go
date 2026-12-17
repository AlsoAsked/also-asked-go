package alsoasked

import (
	"errors"
	"fmt"
	"strings"
)

// redactedSecret replaces an API key that a log line or transport cause would
// otherwise echo.
const redactedSecret = "[redacted]"

// redactSecret replaces every copy of secret in text.
func redactSecret(text, secret string) string {
	if secret == "" {
		return text
	}
	return strings.ReplaceAll(text, secret, redactedSecret)
}

// scrubCause removes the API key from a transport error, which can carry the
// request, while keeping [errors.Is] and [errors.As] working.
func scrubCause(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	leaks := strings.Contains(err.Error(), secret) ||
		strings.Contains(fmt.Sprintf("%#v", err), secret)
	if !leaks {
		return err
	}
	return &scrubbedError{message: redactSecret(err.Error(), secret), cause: err}
}

// scrubbedError hides the key-bearing transport error from every string, debug
// and JSON form, while Is and As still delegate to it.
type scrubbedError struct {
	message string
	cause   error
}

// Error returns the scrubbed message.
func (e *scrubbedError) Error() string {
	return e.message
}

// GoString returns the scrubbed message for %#v.
func (e *scrubbedError) GoString() string {
	return e.message
}

// Is reports whether target matches the wrapped error.
func (e *scrubbedError) Is(target error) bool {
	return errors.Is(e.cause, target)
}

// As delegates to the wrapped error.
func (e *scrubbedError) As(target any) bool {
	return errors.As(e.cause, target)
}
