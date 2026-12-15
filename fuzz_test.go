package alsoasked

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"reflect"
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
		"\ufeff{}", `{"id":"a"} {}`, `{"ID":"a","Queries":[{"Results":[{}]}]}`, `{"Id":"acc","Credits":1}`,
		`{"Results":[{"id":"a"}],"id":"a","queries":[{"results":[{"position":[1],"results":[{"position":[1,1]}]}]}]}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		compareDecoders(t, "search", body,
			func(wire any) (*Search, error) { return decodeSearch(wire, nil) },
			func(body []byte) (*Search, error) { return readSearch(body, nil) })
		compareDecoders(t, "page", body,
			func(wire any) (*SearchPage, error) { return decodePage(wire, nil) },
			func(body []byte) (*SearchPage, error) { return readPage(body, nil) })
		compareDecoders(t, "account", body,
			func(wire any) (*Account, error) { return decodeAccount(wire, nil) },
			func(body []byte) (*Account, error) { return readAccount(body, nil) })
		if search, err := readSearch(body, nil); err == nil {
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
		if page, err := readPage(body, nil); err == nil {
			for index := range page.Results {
				_ = page.Results[index].IsDeleted()
			}
		}
		_, _ = readAccount(body, nil)
	})
}

// FuzzDecodeWebhookBody feeds arbitrary authentic bodies to the webhook
// decoder, v1 normalisation included: the result is an event or a malformed
// body error, never a panic.
func FuzzDecodeWebhookBody(f *testing.F) {
	f.Add(alsoaskedtest.SampleWebhookBody())
	for _, seed := range []string{
		``, `{}`, `{"event_id":"e","id":"a"}`, `{"id":"a","status":"success","queries":[{"results":[{"results":[{}]},{}]}]}`,
		`{"id":"a","queries":{}}`, `{"id":1}`, `{"event_id":1,"id":"a"}`, `[1]`, `{"Event_ID":"e","ID":"a"}`,
		`{"id":"a","status":"success","queries":[{"results":[{"position":[1],"results":[{"position":[1,1]}]},` +
			`{"position":[1,1]},{"position":[2]}]}]}`,
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		want, wantErr := decodeWebhook(body)
		event, err := readWebhook(body)
		if (wantErr != nil) != (err != nil) || (err == nil && !reflect.DeepEqual(want, event)) {
			t.Errorf("tree %v %+v, typed %v %+v, for %.200q", wantErr, want, err, event, body)
		}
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

// FuzzVerifyWebhookInputs gives the verifier arbitrary headers, keys and
// bodies: it returns an event or one of its typed errors, never a panic.
func FuzzVerifyWebhookInputs(f *testing.F) {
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
	})
}

// FuzzVerifyWebhookSigned fixes a valid signing key and fuzzes the body and
// the timestamp: a body signed within 300 seconds of the clock, either way, is
// never refused for its signature or its time, and one outside is refused for
// its time alone.
func FuzzVerifyWebhookSigned(f *testing.F) {
	f.Add(alsoaskedtest.SampleWebhookBody(), int16(0))
	f.Add([]byte(`{}`), int16(300))
	f.Add([]byte(`{}`), int16(-301))
	f.Add([]byte(``), int16(1000))
	f.Fuzz(func(t *testing.T, raw []byte, offsetSeconds int16) {
		signed := alsoaskedtest.SignWebhookForTesting(raw, fuzzKey, fuzzNow.Add(time.Duration(offsetSeconds)*time.Second))
		_, err := VerifyWebhook(raw, signed, fuzzKey, withWebhookNow(func() time.Time { return fuzzNow }))
		assertWebhookError(t, err)
		verification, refused := errors.AsType[*WebhookVerificationError](err)
		switch {
		case offsetSeconds >= -300 && offsetSeconds <= 300 && refused:
			t.Errorf("a body signed %d s from the clock was refused: %v", offsetSeconds, verification.Reason)
		case (offsetSeconds < -300 || offsetSeconds > 300) && (!refused || verification.Reason != WebhookVerificationReasonTimestampOutsideTolerance):
			t.Errorf("a body signed %d s from the clock gave %v", offsetSeconds, err)
		}
	})
}

// FuzzVerifyWebhookRequest gives the request form arbitrary bodies, headers,
// keys and caps: it returns an event or one of its typed errors, never a
// panic, and never reads past the cap.
func FuzzVerifyWebhookRequest(f *testing.F) {
	body := alsoaskedtest.SampleWebhookBody()
	signed := alsoaskedtest.SignWebhookForTesting(body, fuzzKey, fuzzNow)
	f.Add(body, signed.Get("X-Alsoasked-Timestamp"), signed.Get("X-Alsoasked-Signature"), fuzzKey, int64(1<<20))
	f.Add([]byte(`{}`), "123", "00", "short", int64(10))
	f.Add([]byte(``), "", "", "", int64(0))
	f.Fuzz(func(t *testing.T, raw []byte, timestamp, signature, key string, capBytes int64) {
		limit := capBytes & 0xffff
		headers := http.Header{}
		headers.Set("X-Alsoasked-Timestamp", timestamp)
		headers.Set("X-Alsoasked-Signature", signature)
		request := &http.Request{
			Method:        http.MethodPost,
			Header:        headers,
			Body:          io.NopCloser(bytes.NewReader(raw)),
			ContentLength: int64(len(raw)),
		}
		_, err := VerifyWebhookRequest(request, key,
			WithWebhookNowForTesting(func() time.Time { return fuzzNow }),
			WithMaxBodyBytes(limit))
		if err != nil {
			var verification *WebhookVerificationError
			var malformed *WebhookMalformedBodyError
			var configuration *ConfigurationError
			var tooLarge *WebhookBodyTooLargeError
			if !errors.As(err, &verification) && !errors.As(err, &malformed) &&
				!errors.As(err, &configuration) && !errors.As(err, &tooLarge) {
				t.Errorf("an untyped webhook request error: %T %v", err, err)
			}
		}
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
