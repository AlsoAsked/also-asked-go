package alsoasked

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	signatureHeader = "X-AlsoAsked-Signature"
	timestampHeader = "X-AlsoAsked-Timestamp"
	// signatureHexLength is the length of a signature in hex: 48 bytes.
	signatureHexLength = 96
	// maxTimestampDigits is the longest timestamp header.
	maxTimestampDigits = 12
)

// VerifyWebhook verifies a webhook delivery, then parses it. rawBody is the
// request body exactly as received; headers are the request headers, looked up
// case-insensitively; signingKey is the webhook signing key, usually from
// ALSOASKED_WEBHOOK_SIGNING_KEY.
//
// The checks run in a fixed order: both headers are present, the timestamp is
// well-formed, the signature is well-formed, the timestamp is within 300
// seconds of the local clock either way, the signature (HMAC-SHA384 over the
// body, a dot and the timestamp, compared in constant time) matches, and the
// body parses. A header
// value is trimmed of spaces and tabs, and one that is then empty counts as
// missing. A failure is a [*WebhookVerificationError]; answer it with 401. An
// authentic body that is empty, starts with a UTF-8 byte order mark or can't be
// decoded is a [*WebhookMalformedBodyError]; answer it with a 2xx and log it. A
// signing key that is empty, or whose first or last character is a space or
// outside printable ASCII, is a [*ConfigurationError]; the key is never
// trimmed.
//
// VerifyWebhook has no body cap: the caller already holds the body. Call it
// inside the request handler and queue the event's Search.ID, never the raw
// request.
func VerifyWebhook(
	rawBody []byte, headers http.Header, signingKey string, opts ...WebhookOption,
) (*WebhookEvent, error) {
	if err := validateSigningKey(signingKey); err != nil {
		return nil, err
	}
	return verifyBytes(rawBody, headers, signingKey, applyWebhookOptions(opts))
}

// VerifyWebhookRequest checks r's headers in the order [VerifyWebhook] does,
// then reads the body under the body cap ([WithMaxBodyBytes], 1 GiB by
// default) and verifies the signature, as [VerifyWebhook] does. A missing or
// malformed header, or a timestamp outside the tolerance, is returned before
// the body is read. Past the cap it stops reading and returns a
// [*WebhookBodyTooLargeError]; answer it with 413. It takes the body as
// received, so no middleware may have read or decoded it. An invalid signing
// key is a [*ConfigurationError] and a negative WithMaxBodyBytes is an
// [*InvalidArgumentError], both before reading the body. Any other error that
// isn't one of the webhook errors is the body's read error, wrapped (a client
// that disconnected, or an [*http.MaxBytesError] from your own middleware);
// answer it with 500.
func VerifyWebhookRequest(r *http.Request, signingKey string, opts ...WebhookOption) (*WebhookEvent, error) {
	settings := applyWebhookOptions(opts)
	if err := validateSigningKey(signingKey); err != nil {
		return nil, err
	}
	if settings.maxBodyBytes < 0 {
		return nil, invalidArgument("WithMaxBodyBytes", "WithMaxBodyBytes must be zero or more.")
	}
	timestamp, signature, err := webhookChecks(r.Header, settings)
	if err != nil {
		return nil, err
	}
	body, err := readCapped(r, settings.maxBodyBytes)
	if err != nil {
		return nil, err
	}
	return verifyChecked(body, timestamp, signature, signingKey)
}

// applyWebhookOptions applies the options over the defaults.
func applyWebhookOptions(opts []WebhookOption) webhookSettings {
	settings := webhookSettings{maxBodyBytes: webhookMaxBodyBytes, now: time.Now}
	for _, opt := range opts {
		if opt.apply != nil {
			opt.apply(&settings)
		}
	}
	return settings
}

// readCapped reads a request's body under the cap: a declared length over it
// is refused before any read, and reading stops one byte past it.
func readCapped(r *http.Request, limit int64) ([]byte, error) {
	tooLarge := &WebhookBodyTooLargeError{MaxBodyBytes: limit}
	declared := declaredBodyLength(r)
	if r.Body == nil || r.Body == http.NoBody {
		if declared > limit {
			return nil, tooLarge
		}
		return nil, nil
	}
	defer r.Body.Close()
	if declared > limit {
		return nil, tooLarge
	}
	reader := io.Reader(r.Body)
	if limit < 1<<62 {
		reader = io.LimitReader(r.Body, limit+1)
	}
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("alsoasked: read the webhook body: %w", err)
	}
	if int64(len(body)) > limit {
		return nil, tooLarge
	}
	return body, nil
}

// declaredBodyLength returns the body length a request declares, from its
// ContentLength or its Content-Length header.
func declaredBodyLength(r *http.Request) int64 {
	declared := r.ContentLength
	if declared < 0 {
		if value, ok := headerFirstValue(r.Header, "Content-Length"); ok && allDigits(value) {
			if n, err := strconv.ParseInt(value, 10, 64); err == nil {
				declared = n
			}
		}
	}
	return declared
}

// webhookHeaders returns the trimmed timestamp and signature, or the first
// header error in the fixed check order.
func webhookHeaders(headers http.Header) (timestamp, signature string, err error) {
	timestamp, hasTimestamp := webhookHeader(headers, timestampHeader)
	signature, hasSignature := webhookHeader(headers, signatureHeader)
	switch {
	case !hasTimestamp || !hasSignature:
		return "", "", &WebhookVerificationError{Reason: WebhookVerificationReasonMissingHeader}
	case !validTimestamp(timestamp):
		return "", "", &WebhookVerificationError{Reason: WebhookVerificationReasonInvalidTimestamp}
	case !isHex(signature, signatureHexLength):
		return "", "", &WebhookVerificationError{Reason: WebhookVerificationReasonInvalidSignatureFormat}
	}
	return timestamp, signature, nil
}

// webhookChecks runs the header-format and tolerance checks in the fixed
// order.
func webhookChecks(headers http.Header, settings webhookSettings) (timestamp, signature string, err error) {
	timestamp, signature, err = webhookHeaders(headers)
	if err != nil {
		return "", "", err
	}
	if outsideTolerance(timestamp, settings) {
		return "", "", &WebhookVerificationError{Reason: WebhookVerificationReasonTimestampOutsideTolerance}
	}
	return timestamp, signature, nil
}

// signatureMismatchError is the error for a signature that doesn't match.
func signatureMismatchError(signingKey string) error {
	return &WebhookVerificationError{
		Reason:     WebhookVerificationReasonSignatureMismatch,
		apiKeyHint: !isHex(signingKey, signatureHexLength),
	}
}

// outsideTolerance reports whether a well-formed timestamp is more than
// webhookTolerance away from the clock, either way.
func outsideTolerance(timestamp string, settings webhookSettings) bool {
	seconds, _ := strconv.ParseInt(timestamp, 10, 64)
	age := settings.now().Sub(time.Unix(seconds, 0))
	return age > webhookTolerance*time.Second || age < -webhookTolerance*time.Second
}

// verifyBytes runs the checks of VerifyWebhook, after its signing key check, in
// their fixed order.
func verifyBytes(rawBody []byte, headers http.Header, signingKey string, settings webhookSettings) (*WebhookEvent, error) {
	timestamp, signature, err := webhookChecks(headers, settings)
	if err != nil {
		return nil, err
	}
	return verifyChecked(rawBody, timestamp, signature, signingKey)
}

// verifyChecked checks the signature and parses the body after the header
// checks have passed.
func verifyChecked(rawBody []byte, timestamp, signature, signingKey string) (*WebhookEvent, error) {
	if !signatureMatches(rawBody, signingKey, timestamp, signature) {
		return nil, signatureMismatchError(signingKey)
	}
	event, err := readWebhook(rawBody)
	if err != nil {
		malformed := &WebhookMalformedBodyError{}
		if errors.Is(err, errWebhookV1) {
			malformed.v1 = true
		}
		return nil, malformed
	}
	return event, nil
}

// validateSigningKey refuses an empty key and one whose first or last
// character is a space or outside printable ASCII. The key is never trimmed.
func validateSigningKey(signingKey string) error {
	if signingKey == "" || signingKey[0] <= ' ' || signingKey[0] > '~' ||
		signingKey[len(signingKey)-1] <= ' ' || signingKey[len(signingKey)-1] > '~' {
		return configurationError(
			"The webhook signing key is empty, or starts or ends with a space or a character outside printable ASCII.",
		)
	}
	return nil
}

// webhookHeader returns a header's first value, trimmed of spaces and tabs: a
// list-valued header uses its first value, and so does a single value that
// joins several with a comma. A value that is empty after trimming counts as
// missing.
func webhookHeader(headers http.Header, name string) (string, bool) {
	value, ok := headerFirstValue(headers, name)
	if !ok {
		return "", false
	}
	first, _, _ := strings.Cut(value, ",")
	first = strings.Trim(first, " \t")
	return first, first != ""
}

// headerFirstValue looks a header up case-insensitively by scanning the keys;
// it returns the first value of the first key in sorted order that matches.
func headerFirstValue(headers http.Header, name string) (string, bool) {
	var keys []string
	for key := range headers {
		if strings.EqualFold(key, name) {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	for _, key := range keys {
		if values := headers[key]; len(values) > 0 {
			return values[0], true
		}
	}
	return "", false
}

// validTimestamp reports whether s is 1 to 12 ASCII digits.
func validTimestamp(s string) bool {
	return len(s) <= maxTimestampDigits && allDigits(s)
}

// isHex reports whether s is exactly n hexadecimal characters.
func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// signatureMatches checks, in constant time, that signatureHex is the
// HMAC-SHA384 of the body, a dot and the timestamp, keyed with the signing
// key's characters (never hex-decoded).
func signatureMatches(body []byte, signingKey, timestamp, signatureHex string) bool {
	provided, err := hex.DecodeString(signatureHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha512.New384, []byte(signingKey))
	mac.Write(body)
	mac.Write([]byte("."))
	mac.Write([]byte(timestamp))
	return hmac.Equal(mac.Sum(nil), provided)
}
