package alsoasked

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// requestIdentity holds the facts that identify a request in an error
// message: the sentence at the end of every message that follows a request.
type requestIdentity struct {
	requestIDs     []string
	rayIDs         []string
	method         string
	path           string
	lastResponseAt time.Time // The zero time means no response.
	lastAttemptAt  time.Time // The zero time means no attempt.
}

func configurationError(message string) *ConfigurationError {
	return &ConfigurationError{message: message}
}

func invalidArgument(argument, message string) *InvalidArgumentError {
	return &InvalidArgumentError{Argument: argument, message: message}
}

// rfc3339 formats t in UTC, to the second.
func rfc3339(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

// performWithKey is the call that resends a search with its key.
func performWithKey(key string) string {
	return `PerformSearch(ctx, terms, &alsoasked.SearchOptions{IdempotencyKey: "` + key + `"})`
}

// waitForSearchCall is the call that keeps waiting for a search.
func waitForSearchCall(searchID string) string {
	return `WaitForSearch(ctx, "` + searchID + `")`
}

// searchKnownSentence is the sentence an error of PerformSearch holds once the
// search exists, preceded by a space.
func searchKnownSentence(searchID string) string {
	return " Search " + searchID + " was created. To keep waiting for it, call " + waitForSearchCall(searchID) +
		"; don't perform it again."
}

// bodyExcerpt returns the first code points of a body, decoded as UTF-8 with
// replacement.
func bodyExcerpt(body []byte) string {
	if len(body) >= 3 && body[0] == 0xEF && body[1] == 0xBB && body[2] == 0xBF {
		body = body[3:]
	}
	var out strings.Builder
	for count := 0; count < bodyExcerptLimit && len(body) > 0; count++ {
		r, size := utf8.DecodeRune(body)
		out.WriteRune(r)
		body = body[size:]
	}
	return out.String()
}

// notSentSuffix returns the sentence of a call that ended before its first
// attempt, preceded by a space, with the request it would have sent first.
func notSentSuffix(id *requestIdentity) string {
	return " No request was sent: the call's time limit had passed, " + id.method + " " + id.path + "."
}

// requestSuffix returns the request-ID sentence that ends the message of every
// error from a call that sent a request, preceded by a space.
func requestSuffix(id *requestIdentity, now time.Time) string {
	where := id.method + " " + id.path
	if len(id.requestIDs) > 0 {
		return " Request IDs: " + strings.Join(id.requestIDs, ", ") + "."
	}
	if len(id.rayIDs) > 0 {
		when := firstSet(id.lastResponseAt, id.lastAttemptAt, now)
		return " No request ID; Ray ID " + id.rayIDs[len(id.rayIDs)-1] + ", last response at " + rfc3339(when) + ", " + where + "."
	}
	if !id.lastResponseAt.IsZero() {
		return " No request ID; last response at " + rfc3339(id.lastResponseAt) + ", " + where + "."
	}
	return " No response; last attempt sent at " + rfc3339(firstSet(id.lastAttemptAt, now)) + ", " + where + "."
}

// firstSet returns the first time that isn't the zero time.
func firstSet(times ...time.Time) time.Time {
	for _, t := range times {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// attemptsPhrase returns "1 attempt" or "N attempts".
func attemptsPhrase(attempts int) string {
	if attempts == 1 {
		return "1 attempt"
	}
	return strconv.Itoa(attempts) + " attempts"
}

// outcomeUnknownMessage builds the message of a POST whose outcome is unknown.
func outcomeUnknownMessage(key string, firstSentAt time.Time, conflict bool, attempts int, suffix string) string {
	retryBefore := rfc3339(firstSentAt.Add(idempotencyKeyRetention))
	lead := "No usable response from POST /search after " + attemptsPhrase(attempts)
	detail := ". The search may have been created and charged."
	ask := "To get it without paying twice, call"
	if conflict {
		detail = ": another request is still using the idempotency key. The search may have been created and charged. " +
			"The key becomes usable again within " + strconv.Itoa(int(idempotencyKeyClaimTimeout/time.Minute)) + " minutes."
		ask = "To get the search without paying twice, call"
	}
	return lead + detail + " " + ask + " " + performWithKey(key) + " again before " + retryBefore +
		", with the same terms in the same order and the same options." + suffix
}

// deadlineMessage builds the message of a call whose time limit passed before
// a response arrived.
func deadlineMessage(suffix string) string {
	return "The call's time limit passed before a response arrived." + suffix
}

// connectionMessage builds the message of an attempt with no whole response.
func connectionMessage(timedOut bool, suffix string) string {
	if timedOut {
		return "The request timed out." + suffix
	}
	return "No response from the AlsoAsked API." + suffix
}

// redirectMessage builds the message of a 3xx response, never followed.
func redirectMessage(location string, hasLocation bool, suffix string) string {
	if !hasLocation {
		return "The API redirected without a Location header; redirects are never followed." + suffix
	}
	return "The API redirected to " + location + "; redirects are never followed." + suffix
}

// waitTimeoutMessage builds the message of a wait that outlived its bound.
func waitTimeoutMessage(searchID, suffix string) string {
	return "Search " + searchID + " is still running. Call " + waitForSearchCall(searchID) +
		" to keep waiting; don't perform it again." + suffix
}

// deletedMessage builds the message of a search that is deleted.
func deletedMessage(searchID string, whileWaiting bool, suffix string) string {
	if whileWaiting {
		return "Search " + searchID + " was deleted while waiting for it. Perform a new search to get results." + suffix
	}
	return "Search " + searchID + " was deleted. Perform a new search with a new IdempotencyKey." + suffix
}

// decodeFailureMessage builds the message of a response whose body doesn't
// decode. resendKey, when set, names the key a POST must be resent with.
func decodeFailureMessage(status int, resendKey, encoding, suffix string) string {
	body := "a body that doesn't decode"
	if encoding != "" {
		body = "a body with Content-Encoding " + encoding + ", which can't be decoded"
	}
	if resendKey != "" {
		return "POST /search returned " + strconv.Itoa(status) + " with " + body +
			", after an attempt whose outcome was unknown. The search may have been created and charged. " +
			"To get it without paying twice, call " + performWithKey(resendKey) + " again within " +
			strconv.Itoa(int(idempotencyKeyRetention/time.Hour)) +
			" hours of the first attempt, with the same terms in the same order and the same options." + suffix
	}
	return "The AlsoAsked API returned HTTP " + strconv.Itoa(status) + " with " + body + "." + suffix
}

// webhookVerificationMessage builds the message of a failed verification.
func webhookVerificationMessage(reason WebhookVerificationReason, apiKeyHint bool) string {
	switch reason {
	case WebhookVerificationReasonMissingHeader:
		return "The webhook signature or timestamp header is missing."
	case WebhookVerificationReasonInvalidTimestamp:
		return "The webhook timestamp header isn't 1 to 12 ASCII digits."
	case WebhookVerificationReasonInvalidSignatureFormat:
		return "The webhook signature header isn't 96 hexadecimal characters."
	case WebhookVerificationReasonSignatureMismatch:
		if apiKeyHint {
			return "The webhook signature doesn't match the body, and the signing key doesn't look like a webhook " +
				"signing key (96 hex characters); this looks like an API key."
		}
		return "The webhook signature doesn't match the body. The usual cause is a body that was parsed and " +
			"serialised again: verify the raw request body."
	case WebhookVerificationReasonTimestampOutsideTolerance:
		return "The webhook is authentic but its timestamp is more than " + strconv.Itoa(webhookTolerance) +
			" seconds old or ahead."
	}
	return "The webhook failed verification (" + string(reason) + ")."
}

// secondsCeil returns a duration in whole seconds, rounded up.
func secondsCeil(d time.Duration) string {
	return strconv.FormatInt(int64((d+time.Second-1)/time.Second), 10)
}
