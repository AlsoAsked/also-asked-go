package alsoasked_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// vectorQuery is a query a vector expects; a field it leaves out isn't checked.
//
//nolint:tagliatelle // The vectors' keys are camelCase.
type vectorQuery struct {
	Term              *string `json:"term"`
	Status            string  `json:"status"`
	IsSuccess         *bool   `json:"isSuccess"`
	ResultsDepthFirst [][]int `json:"resultsDepthFirst"`
}

// check compares the expected query with the decoded one.
func (want *vectorQuery) check(t *testing.T, i int, query *alsoasked.Query) {
	t.Helper()
	positions := positionsOf(query.ResultsDepthFirst())
	if (want.Term != nil && query.Term != *want.Term) ||
		(want.IsSuccess != nil && query.IsSuccess() != *want.IsSuccess) ||
		(want.Status != "" && string(query.Status) != want.Status) ||
		(len(want.ResultsDepthFirst) > 0 && !slices.EqualFunc(positions, want.ResultsDepthFirst, slices.Equal[[]int])) {
		t.Errorf("query %d = %q %v %v, want %+v", i, query.Term, query.IsSuccess(), positions, want)
	}
}

// vector is the part of a conformance webhook vector these tests read.
//
//nolint:tagliatelle // The vectors' keys are camelCase.
type vector struct {
	ID   string `json:"id"`
	Body struct {
		Base64 string `json:"base64"`
	} `json:"body"`
	SigningKey   string      `json:"signingKey"`
	Headers      [][2]string `json:"headers"`
	Now          float64     `json:"now"`
	Forms        []string    `json:"forms"`
	MaxBodyBytes *int64      `json:"maxBodyBytes"`
	OnlyFor      []string    `json:"onlyFor"`
	Expect       struct {
		Event *struct {
			EventID     *string `json:"eventId"`
			Format      string  `json:"format"`
			Type        *string `json:"type"`
			Environment *string `json:"environment"`
			Search      struct {
				ID                string        `json:"id"`
				Status            string        `json:"status"`
				IsComplete        *bool         `json:"isComplete"`
				IsDeleted         *bool         `json:"isDeleted"`
				ResultsDepthFirst [][]int       `json:"resultsDepthFirst"`
				Queries           []vectorQuery `json:"queries"`
			} `json:"search"`
		} `json:"event"`
		Error *struct {
			Class           string   `json:"class"`
			Reason          string   `json:"reason"`
			Retryable       *bool    `json:"retryable"`
			MessageContains []string `json:"messageContains"`
			SecretsAbsent   bool     `json:"secretsAbsent"`
		} `json:"error"`
	} `json:"expect"`
}

func (v *vector) runsInGo() bool {
	return len(v.OnlyFor) == 0 || slices.Contains(v.OnlyFor, "go")
}

// loadVectors reads the conformance vectors, and skips the test when the
// submodule isn't checked out.
func loadVectors(t *testing.T) []vector {
	t.Helper()
	names, err := filepath.Glob(filepath.Join("conformance", "webhooks", "vectors", "*.json"))
	if err != nil || len(names) == 0 {
		t.Skip("the conformance submodule is empty: run git submodule update --init")
	}
	vectors := make([]vector, 0, len(names))
	for _, name := range names {
		data, readErr := os.ReadFile(name) //nolint:gosec // The names come from a glob of the vectors.
		if readErr != nil {
			t.Fatal(readErr)
		}
		var v vector
		if err := json.Unmarshal(data, &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		vectors = append(vectors, v)
	}
	return vectors
}

func (v *vector) header() http.Header {
	header := http.Header{}
	for _, pair := range v.Headers {
		header[pair[0]] = append(header[pair[0]], pair[1])
	}
	return header
}

func (v *vector) options() []alsoasked.WebhookOption {
	if v.MaxBodyBytes == nil {
		return nil
	}
	return []alsoasked.WebhookOption{alsoasked.WithMaxBodyBytes(*v.MaxBodyBytes)}
}

// vectorNow returns the clock a vector sets, which keeps its fraction.
func vectorNow(v *vector) time.Time {
	return time.Unix(0, int64(math.Round(v.Now*1e6))*1000)
}

// TestWebhookVectors checks that the conformance webhook vectors verify or
// fail as they say, through the raw and the request forms.
func TestWebhookVectors(t *testing.T) {
	t.Parallel()
	for _, v := range loadVectors(t) {
		if !v.runsInGo() {
			continue
		}
		if len(v.Forms) == 0 {
			t.Errorf("%s lists no forms", v.ID)
			continue
		}
		supported := false
		for _, form := range v.Forms {
			switch form {
			case "raw", "request":
				supported = true
			case "stream":
				continue
			default:
				t.Errorf("%s has unknown form %q", v.ID, form)
				continue
			}
			t.Run(v.ID+"/"+form, func(t *testing.T) {
				t.Parallel()
				runVector(t, &v, form)
			})
		}
		if !supported {
			t.Errorf("%s has no form Go supports", v.ID)
		}
	}
}

// runVector verifies a vector's body through a form and checks the outcome.
func runVector(t *testing.T, v *vector, form string) {
	t.Helper()
	body, err := base64.StdEncoding.DecodeString(v.Body.Base64)
	if err != nil {
		t.Fatal(err)
	}
	var event *alsoasked.WebhookEvent
	now := vectorNow(v)
	options := append(v.options(), alsoasked.WithWebhookNowForTesting(func() time.Time { return now }))
	if form == "raw" {
		event, err = alsoasked.VerifyWebhook(body, v.header(), v.SigningKey, options...)
	} else {
		request := &http.Request{
			Header: v.header(), Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body)),
		}
		event, err = alsoasked.VerifyWebhookRequest(request, v.SigningKey, options...)
	}
	if v.Expect.Error != nil {
		checkVectorError(t, err, v.Expect.Error.Class, v.Expect.Error.Reason)
		if err == nil {
			t.Fatalf("err = nil, want %s", v.Expect.Error.Class)
		}
		checkVectorErrorExpectations(t, v, err)
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	checkVectorEvent(t, v, event)
}

// checkVectorErrorExpectations checks the error's optional expectation fields.
func checkVectorErrorExpectations(t *testing.T, v *vector, err error) {
	t.Helper()
	if v.Expect.Error.Retryable != nil {
		if retryable, ok := alsoaskedRetryable(err); !ok || retryable != *v.Expect.Error.Retryable {
			t.Errorf("retryable = %v, want %v", retryable, *v.Expect.Error.Retryable)
		}
	}
	for _, text := range v.Expect.Error.MessageContains {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("%q doesn't contain %q", err.Error(), text)
		}
	}
	if v.Expect.Error.SecretsAbsent && v.SigningKey != "" && strings.Contains(err.Error(), v.SigningKey) {
		t.Errorf("the signing key appears in %q", err.Error())
	}
}

// alsoaskedRetryable returns the Retryable field of a webhook error class.
func alsoaskedRetryable(err error) (retryable, ok bool) {
	if e, found := errors.AsType[*alsoasked.WebhookVerificationError](err); found {
		return e.Retryable, true
	}
	if e, found := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); found {
		return e.Retryable, true
	}
	if e, found := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err); found {
		return e.Retryable, true
	}
	if e, found := errors.AsType[*alsoasked.ConfigurationError](err); found {
		return e.Retryable, true
	}
	return false, false
}

func checkVectorError(t *testing.T, err error, class, reason string) {
	t.Helper()
	switch class {
	case "WebhookVerificationError":
		verification, ok := errors.AsType[*alsoasked.WebhookVerificationError](err)
		if !ok || string(verification.Reason) != reason {
			t.Errorf("err = %v, want reason %s", err, reason)
		}
	case "WebhookMalformedBodyError":
		if _, ok := errors.AsType[*alsoasked.WebhookMalformedBodyError](err); !ok {
			t.Errorf("err = %v", err)
		}
	case "WebhookBodyTooLargeError":
		if _, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err); !ok {
			t.Errorf("err = %v", err)
		}
	case "ConfigurationError":
		if _, ok := errors.AsType[*alsoasked.ConfigurationError](err); !ok {
			t.Errorf("err = %v", err)
		}
	default:
		t.Fatalf("unknown class %s", class)
	}
}

// sameOptional reports whether a wanted optional string and a decoded
// optional string agree.
func sameOptional[T ~string](want *string, got *T) bool {
	if want == nil || got == nil {
		return want == nil && got == nil
	}
	return *want == string(*got)
}

// positionsOf returns the positions of results, in order.
func positionsOf(results iter.Seq[*alsoasked.Result]) [][]int {
	var positions [][]int
	for result := range results {
		positions = append(positions, result.Position)
	}
	return positions
}

func checkVectorEvent(t *testing.T, v *vector, event *alsoasked.WebhookEvent) {
	t.Helper()
	want := v.Expect.Event
	if string(event.Format) != want.Format || !sameOptional(want.EventID, event.EventID) ||
		!sameOptional(want.Type, event.Type) || !sameOptional(want.Environment, event.Environment) {
		t.Errorf("event = %+v, want %+v", event, want)
	}
	search := &event.Search
	if (want.Search.ID != "" && search.ID != want.Search.ID) ||
		(want.Search.IsComplete != nil && search.IsComplete() != *want.Search.IsComplete) ||
		(want.Search.IsDeleted != nil && search.IsDeleted() != *want.Search.IsDeleted) ||
		(want.Search.Status != "" && !sameOptional(&want.Search.Status, search.Status)) {
		t.Errorf("search = %+v, want %+v", search, want.Search)
	}
	if positions := positionsOf(search.ResultsDepthFirst()); want.Search.ResultsDepthFirst != nil &&
		!slices.EqualFunc(positions, want.Search.ResultsDepthFirst, slices.Equal[[]int]) {
		t.Errorf("positions = %v, want %v", positions, want.Search.ResultsDepthFirst)
	}
	if len(search.Queries) != len(want.Search.Queries) {
		t.Fatalf("%d queries, want %d", len(search.Queries), len(want.Search.Queries))
	}
	for i := range want.Search.Queries {
		want.Search.Queries[i].check(t, i, &search.Queries[i])
	}
}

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
	// An authentic body that isn't an object is malformed, not a verification failure.
	if _, err := alsoasked.VerifyWebhook([]byte(`[]`), alsoaskedtest.SignWebhookForTesting([]byte(`[]`), key, time.Now()), key); !isMalformed(err) {
		t.Errorf("a non-object body: %v", err)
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
	_, err := alsoasked.VerifyWebhook([]byte(`{}`), http.Header{
		"X-Alsoasked-Timestamp": {"1"}, "X-Alsoasked-Signature": {string(bytes.Repeat([]byte("a"), 96))},
	}, key)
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
	// The cap is checked before the headers.
	unsigned := &http.Request{Body: io.NopCloser(bytes.NewReader(body)), ContentLength: -1}
	if _, err := alsoasked.VerifyWebhookRequest(unsigned, key, alsoasked.WithMaxBodyBytes(10)); !isTooLarge(err) {
		t.Errorf("an unsigned over-cap body: %v", err)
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

func isTooLarge(err error) bool {
	_, ok := errors.AsType[*alsoasked.WebhookBodyTooLargeError](err)
	return ok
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
