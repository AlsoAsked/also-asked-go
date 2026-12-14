package alsoasked

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// fuzzNow is the clock of the webhook fuzz targets.
var fuzzNow = time.Unix(1796126400, 0).UTC()

// countResults counts a result and its descendants.
func countResults(results []Result) int {
	count := 0
	for index := range results {
		count += 1 + countResults(results[index].Results)
	}
	return count
}

// FuzzDecodeResponseBodies feeds arbitrary bytes to the response decoders: a
// body either decodes or is refused with an error, and a model that decodes
// answers its helpers without a panic.
func FuzzDecodeResponseBodies(f *testing.F) {
	for _, seed := range []string{
		``, `{}`, `[]`, `null`, `{"id":"a"}`, `{"id":"a","queries":null}`,
		`{"id":"a","status":"success","queries":[{"term":"t","status":"success","results":[{"position":[1],"results":[{"position":[1,1]}]}]}]}`,
		`{"results":[{"id":"a","terms":["x"]}],"total":1,"page":1}`,
		`{"id":"a","plan_type":"pro","credits":1,"credits_reset_at":"2026-12-01T00:00:00Z"}`,
		"\ufeff{}", `{"id":"a"} {}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		wire, err := parseJSON(body)
		if err != nil {
			return
		}
		if search, err := decodeSearch(wire, nil); err == nil {
			_ = search.IsComplete()
			_ = search.IsDeleted()
			depthFirst := 0
			for range search.ResultsDepthFirst() {
				depthFirst++
			}
			total := 0
			for index := range search.Queries {
				_ = search.Queries[index].IsSuccess()
				total += countResults(search.Queries[index].Results)
			}
			if depthFirst != total {
				t.Errorf("ResultsDepthFirst yielded %d results of %d", depthFirst, total)
			}
		}
		if page, err := decodePage(wire, nil); err == nil {
			for index := range page.Results {
				_ = page.Results[index].IsDeleted()
			}
		}
		_, _ = decodeAccount(wire, nil)
	})
}

// FuzzDecodeWebhookBody feeds arbitrary authentic bodies to the webhook
// decoder, v1 normalisation included: the result is an event or a malformed
// body error, never a panic.
func FuzzDecodeWebhookBody(f *testing.F) {
	f.Add(alsoaskedtest.SampleWebhookBody())
	for _, seed := range []string{
		``, `{}`, `{"event_id":"e","id":"a"}`, `{"id":"a","status":"success","queries":[{"results":[{"results":[{}]},{}]}]}`,
		`{"id":"a","queries":{}}`, `{"id":1}`, `{"event_id":1,"id":"a"}`, `[1]`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		event, err := decodeWebhook(body)
		if err != nil {
			return
		}
		if event == nil {
			t.Fatal("no event and no error")
		}
		for range event.Search.ResultsDepthFirst() {
			continue
		}
	})
}

// FuzzVerifyWebhook gives the verifier arbitrary headers, keys and bodies: it
// returns an event or one of its typed errors, and a body that is signed
// correctly and fresh is never refused for its signature or its time.
func FuzzVerifyWebhook(f *testing.F) {
	body := alsoaskedtest.SampleWebhookBody()
	signed := alsoaskedtest.SignWebhookForTesting(body, fuzzKey, fuzzNow)
	f.Add(body, signed.Get("X-Alsoasked-Timestamp"), signed.Get("X-Alsoasked-Signature"), fuzzKey)
	f.Add([]byte(`{}`), "123", "00", "short")
	f.Add([]byte(``), "", "", "")
	f.Fuzz(func(t *testing.T, raw []byte, timestamp, signature, key string) {
		headers := http.Header{}
		headers.Set("X-Alsoasked-Timestamp", timestamp)
		headers.Set("X-Alsoasked-Signature", signature)
		_, err := VerifyWebhook(raw, headers, key, withWebhookNow(func() time.Time { return fuzzNow }))
		assertWebhookError(t, err)
		if validateSigningKey(key) != nil {
			return
		}
		fresh := alsoaskedtest.SignWebhookForTesting(raw, key, fuzzNow)
		_, err = VerifyWebhook(raw, fresh, key, withWebhookNow(func() time.Time { return fuzzNow }))
		if verification, ok := errors.AsType[*WebhookVerificationError](err); ok {
			t.Errorf("a correctly signed fresh body was refused: %v", verification.Reason)
		}
		assertWebhookError(t, err)
	})
}

// fuzzKey is a synthetic signing key: 96 hex characters.
const fuzzKey = "a4eada62142bd9a915beed71244e83bb7651c34e0d1d29f30c40ed07480134d41b3844904db156b903ec130d1cb0a5cf"

// assertWebhookError fails unless err is nil or one of the verifier's typed
// errors.
func assertWebhookError(t *testing.T, err error) {
	t.Helper()
	var verification *WebhookVerificationError
	var malformed *WebhookMalformedBodyError
	var configuration *ConfigurationError
	if err != nil && !errors.As(err, &verification) && !errors.As(err, &malformed) && !errors.As(err, &configuration) {
		t.Errorf("an untyped webhook error: %T %v", err, err)
	}
}
