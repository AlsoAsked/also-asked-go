package alsoasked_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// TestSignedSampleBodyVerifies checks that signed sample body verifies.
func TestSignedSampleBodyVerifies(t *testing.T) {
	t.Parallel()
	const key = "a4eada62142bd9a915beed71244e83bb7651c34e0d1d29f30c40ed07480134d41b3844904db156b903ec130d1cb0a5cf"
	body := alsoaskedtest.SampleWebhookBody()
	headers := alsoaskedtest.SignWebhookForTesting(body, key, time.Now())
	event, err := alsoasked.VerifyWebhook(body, headers, key)
	if err != nil || event.Format != alsoasked.WebhookFormatV11 || event.Environment == nil ||
		*event.Environment != alsoasked.EnvironmentLive || !event.Search.IsComplete() {
		t.Fatalf("event = %+v, err = %v", event, err)
	}
	if event.EventID != "k3N8y7xBDvJMlXgy19pzKr14jGZamoQg" {
		t.Fatalf("event ID = %q", event.EventID)
	}
	// The helper returns a new copy each time.
	body[0] = 'x'
	if alsoaskedtest.SampleWebhookBody()[0] != '{' {
		t.Error("SampleWebhookBody shares its bytes")
	}
	if _, err := alsoasked.VerifyWebhook(body, headers, key); !isReason(err, alsoasked.WebhookVerificationReasonSignatureMismatch) {
		t.Errorf("a tampered body: err = %v", err)
	}
	stale := alsoaskedtest.SignWebhookForTesting(alsoaskedtest.SampleWebhookBody(), key, time.Now().Add(-time.Hour))
	if _, err := alsoasked.VerifyWebhook(alsoaskedtest.SampleWebhookBody(), stale, key); !isReason(err, alsoasked.WebhookVerificationReasonTimestampOutsideTolerance) {
		t.Errorf("a stale event: err = %v", err)
	}
}

func isReason(err error, reason alsoasked.WebhookVerificationReason) bool {
	verification, ok := errors.AsType[*alsoasked.WebhookVerificationError](err)
	return ok && verification.Reason == reason
}

// TestSampleWebhookBodyIsTheConformanceFile checks that sample webhook body
// is the conformance file.
func TestSampleWebhookBodyIsTheConformanceFile(t *testing.T) {
	t.Parallel()
	want, err := os.ReadFile(filepath.Join("conformance", "webhooks", "bodies", "server-test", "full-success-depth-3-v1.1.json"))
	if err != nil {
		t.Skip("the conformance submodule is empty: run git submodule update --init")
	}
	if !bytes.Equal(alsoaskedtest.SampleWebhookBody(), want) {
		t.Error("alsoaskedtest's sample body differs from the conformance file")
	}
}

// TestWebhookHeadersAreLookedUpWithoutCaseAndTrimmed checks that webhook
// headers are looked up without case and trimmed.
func TestWebhookHeadersAreLookedUpWithoutCaseAndTrimmed(t *testing.T) {
	t.Parallel()
	const key = "k3y-with-no-hex"
	body := alsoaskedtest.SampleWebhookBody()
	signed := alsoaskedtest.SignWebhookForTesting(body, key, time.Now())
	signature, timestamp := signed.Get("X-Alsoasked-Signature"), signed.Get("X-Alsoasked-Timestamp")

	cases := map[string]http.Header{
		"lower case":   {"x-alsoasked-signature": {signature}, "x-alsoasked-timestamp": {timestamp}},
		"spec case":    {"X-AlsoAsked-Signature": {signature}, "X-AlsoAsked-Timestamp": {timestamp}},
		"padded":       {"X-Alsoasked-Signature": {" \t" + signature + "\t "}, "X-Alsoasked-Timestamp": {timestamp + " "}},
		"first value":  {"X-Alsoasked-Signature": {signature, "other"}, "X-Alsoasked-Timestamp": {timestamp}},
		"comma joined": {"X-Alsoasked-Signature": {signature + ", other"}, "X-Alsoasked-Timestamp": {timestamp + ",1"}},
	}
	for name, header := range cases {
		if _, err := alsoasked.VerifyWebhook(body, header, key); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	missing := map[string]http.Header{
		"none":         nil,
		"blank":        {"X-Alsoasked-Signature": {"  "}, "X-Alsoasked-Timestamp": {timestamp}},
		"empty list":   {"X-Alsoasked-Signature": {}, "X-Alsoasked-Timestamp": {timestamp}},
		"no timestamp": {"X-Alsoasked-Signature": {signature}},
	}
	for name, header := range missing {
		if _, err := alsoasked.VerifyWebhook(body, header, key); !isReason(err, alsoasked.WebhookVerificationReasonMissingHeader) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestTheOutOfWindowMessageDoesNotCallTheRequestAuthentic checks that an
// out-of-window timestamp is reported neutrally: the tolerance check runs
// before the HMAC, so the request hasn't been shown to be authentic.
func TestTheOutOfWindowMessageDoesNotCallTheRequestAuthentic(t *testing.T) {
	t.Parallel()
	message := (&alsoasked.WebhookVerificationError{
		Reason: alsoasked.WebhookVerificationReasonTimestampOutsideTolerance,
	}).Error()
	if strings.Contains(strings.ToLower(message), "authentic") {
		t.Errorf("message = %q", message)
	}
	if !strings.Contains(message, "allowed window") || !strings.Contains(message, "300 seconds") {
		t.Errorf("message = %q", message)
	}
}

// TestTheDefaultWebhookBodyCapIs32MiB checks that the default body cap is
// 33554432 bytes.
func TestTheDefaultWebhookBodyCapIs32MiB(t *testing.T) {
	t.Parallel()
	const key = "k3y-with-no-hex"
	body := alsoaskedtest.SampleWebhookBody()
	headers := alsoaskedtest.SignWebhookForTesting(body, key, time.Now())
	request := &http.Request{
		Header: headers, Body: io.NopCloser(bytes.NewReader(nil)), ContentLength: 33554433,
	}
	_, err := alsoasked.VerifyWebhookRequest(request, key)
	tooLarge, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err)
	if !ok || tooLarge.MaxBodyBytes != 33554432 {
		t.Errorf("err = %v", err)
	}
}

// TestWebhookChecksRunInTheFixedOrder checks that webhook checks run in the
// fixed order.
func TestWebhookChecksRunInTheFixedOrder(t *testing.T) {
	t.Parallel()
	const key = "k3y-with-no-hex"
	body := []byte(`{}`)
	good := alsoaskedtest.SignWebhookForTesting(body, key, time.Now())
	signature := good.Get("X-Alsoasked-Signature")
	bad := http.Header{"X-Alsoasked-Timestamp": {"12a"}, "X-Alsoasked-Signature": {"zz"}}
	if _, err := alsoasked.VerifyWebhook(body, bad, key); !isReason(err, alsoasked.WebhookVerificationReasonInvalidTimestamp) {
		t.Errorf("both malformed: %v", err)
	}
	for _, timestamp := range []string{"1234567890123", "-1", "１２"} {
		header := http.Header{"X-Alsoasked-Timestamp": {timestamp}, "X-Alsoasked-Signature": {signature}}
		if _, err := alsoasked.VerifyWebhook(body, header, key); !isReason(err, alsoasked.WebhookVerificationReasonInvalidTimestamp) {
			t.Errorf("timestamp %q: %v", timestamp, err)
		}
	}
	short := http.Header{"X-Alsoasked-Timestamp": good["X-Alsoasked-Timestamp"], "X-Alsoasked-Signature": {signature[:95]}}
	if _, err := alsoasked.VerifyWebhook(body, short, key); !isReason(err, alsoasked.WebhookVerificationReasonInvalidSignatureFormat) {
		t.Errorf("short signature: %v", err)
	}
	// The tolerance comes before the signature.
	stale := alsoaskedtest.SignWebhookForTesting(body, key, time.Now().Add(-time.Hour))
	staleWrong := http.Header{
		"X-Alsoasked-Timestamp": stale["X-Alsoasked-Timestamp"],
		"X-Alsoasked-Signature": {strings.Repeat("a", 96)},
	}
	if _, err := alsoasked.VerifyWebhook(body, staleWrong, key); !isReason(err, alsoasked.WebhookVerificationReasonTimestampOutsideTolerance) {
		t.Errorf("stale and wrong signature: %v", err)
	}
	freshWrong := http.Header{
		"X-Alsoasked-Timestamp": good["X-Alsoasked-Timestamp"],
		"X-Alsoasked-Signature": {strings.Repeat("a", 96)},
	}
	if _, err := alsoasked.VerifyWebhook(body, freshWrong, key); !isReason(err, alsoasked.WebhookVerificationReasonSignatureMismatch) {
		t.Errorf("fresh and wrong signature: %v", err)
	}
	// An authentic body that isn't an object is malformed, not a verification failure.
	if _, err := alsoasked.VerifyWebhook([]byte(`[]`), alsoaskedtest.SignWebhookForTesting([]byte(`[]`), key, time.Now()), key); !isMalformed(err) {
		t.Errorf("a non-object body: %v", err)
	}
}

// TestAV1BodyIsMalformedWithTheAPIv1Message checks that a body without
// event_id is refused as created through API v1.
func TestAV1BodyIsMalformedWithTheAPIv1Message(t *testing.T) {
	t.Parallel()
	const key = "k3y-with-no-hex"
	body := []byte(`{"id":"a","status":"success","queries":[]}`)
	headers := alsoaskedtest.SignWebhookForTesting(body, key, time.Now())
	_, err := alsoasked.VerifyWebhook(body, headers, key)
	if !isMalformed(err) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "API v1") {
		t.Errorf("message = %q", err)
	}
}

func isMalformed(err error) bool {
	_, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err)
	return ok
}

// TestWebhookMessagesNeverHoldTheKey checks that webhook messages never hold
// the key.
func TestWebhookMessagesNeverHoldTheKey(t *testing.T) {
	t.Parallel()
	const key = "aa-live-secretsecretsecret"
	headers := alsoaskedtest.SignWebhookForTesting([]byte(`{}`), key, time.Now())
	headers.Set("X-Alsoasked-Signature", strings.Repeat("a", 96))
	_, err := alsoasked.VerifyWebhook([]byte(`{}`), headers, key)
	if !isReason(err, alsoasked.WebhookVerificationReasonSignatureMismatch) {
		t.Fatalf("err = %v", err)
	}
	if got := err.Error(); !strings.Contains(got, "looks like an API key") || strings.Contains(got, key) {
		t.Errorf("message = %q", got)
	}
}

// TestVerifyWebhookRequestCapsTheBody checks that verify webhook request
// caps the body.
func TestVerifyWebhookRequestCapsTheBody(t *testing.T) {
	t.Parallel()
	const key = "k3y-with-no-hex"
	body := alsoaskedtest.SampleWebhookBody()
	headers := alsoaskedtest.SignWebhookForTesting(body, key, time.Now())
	size := int64(len(body))

	request := func(declared int64) *http.Request {
		return &http.Request{Header: headers, Body: io.NopCloser(bytes.NewReader(body)), ContentLength: declared}
	}
	if _, err := alsoasked.VerifyWebhookRequest(request(-1), key, alsoasked.WithMaxBodyBytes(size)); err != nil {
		t.Errorf("a body at the cap: %v", err)
	}
	for _, declared := range []int64{-1, size} {
		_, err := alsoasked.VerifyWebhookRequest(request(declared), key, alsoasked.WithMaxBodyBytes(size-1))
		tooLarge, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err)
		if !ok || tooLarge.MaxBodyBytes != size-1 {
			t.Errorf("declared %d: err = %v", declared, err)
		}
	}
	// The header checks run before the body, so an unsigned over-cap body is
	// missing_header and is never read.
	unsigned := &http.Request{Body: io.NopCloser(unreadableBody{}), ContentLength: -1}
	if _, err := alsoasked.VerifyWebhookRequest(unsigned, key, alsoasked.WithMaxBodyBytes(10)); !isReason(err, alsoasked.WebhookVerificationReasonMissingHeader) {
		t.Errorf("an unsigned over-cap body: %v", err)
	}
	staleHeaders := alsoaskedtest.SignWebhookForTesting(body, key, time.Now().Add(-time.Hour))
	staleRequest := &http.Request{Header: staleHeaders, Body: io.NopCloser(unreadableBody{}), ContentLength: -1}
	if _, err := alsoasked.VerifyWebhookRequest(staleRequest, key); !isReason(err, alsoasked.WebhookVerificationReasonTimestampOutsideTolerance) {
		t.Errorf("a stale request: %v", err)
	}
	if _, err := alsoasked.VerifyWebhookRequest(&http.Request{Header: headers}, key); !isReason(err, alsoasked.WebhookVerificationReasonSignatureMismatch) {
		t.Errorf("a request without a body: %v", err)
	}
	if _, err := alsoasked.VerifyWebhookRequest(request(-1), "", alsoasked.WithMaxBodyBytes(size)); !isConfiguration(err) {
		t.Errorf("an empty key: %v", err)
	}
	if _, err := alsoasked.VerifyWebhookRequest(request(-1), key, alsoasked.WithMaxBodyBytes(-1)); err == nil {
		t.Error("a negative cap is accepted")
	}
}

// unreadableBody fails if anything tries to read it.
type unreadableBody struct{}

func (unreadableBody) Read([]byte) (int, error) {
	return 0, errors.New("the body was read")
}

func isConfiguration(err error) bool {
	_, ok := errors.AsType[*alsoasked.ConfigurationError](err)
	return ok
}

// TestSigningKeysAreCheckedAtBothEnds checks that signing keys are checked
// at both ends.
func TestSigningKeysAreCheckedAtBothEnds(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"", " key", "key ", "\tkey", "key\n", "\ufeffkey", "key\u00e9", "   "} {
		if _, err := alsoasked.VerifyWebhook(nil, nil, key); !isConfiguration(err) {
			t.Errorf("key %q: %v", key, err)
		}
	}
	// A space inside a key is fine, and the key is never trimmed.
	if _, err := alsoasked.VerifyWebhook(nil, nil, "a b"); isConfiguration(err) {
		t.Errorf("an inner space: %v", err)
	}
}
