package alsoasked

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// These tests cover branches of the webhook, retry and error files that the
// conformance scenarios and the unit tests don't reach, for the coverage floor
// of plan section 4.1 (100 % of those files).

// funcTransport is an [http.RoundTripper] made of a function.
type funcTransport func(req *http.Request) (*http.Response, error)

// RoundTrip calls the function.
func (f funcTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// statusResponse is an empty response with a status.
func statusResponse(req *http.Request, status int) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: http.NoBody, Request: req}
}

// funcClient is a client that sends through f, with seams.
func funcClient(t *testing.T, f funcTransport, s seams) *Client {
	t.Helper()
	client, err := NewClient(sandboxKey, WithHTTPClient(&http.Client{Transport: f}), withSeams(s))
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// brokenReader fails every read.
type brokenReader struct{ err error }

// Read fails.
func (r brokenReader) Read([]byte) (int, error) { return 0, r.err }

// TestWebhookRequestCapUsesTheDeclaredLength covers the body cap's use of a
// Content-Length header when the request's own length is unknown, and of a
// request with no body.
func TestWebhookRequestCapUsesTheDeclaredLength(t *testing.T) {
	t.Parallel()
	declared := http.Header{"Content-Length": {"5000"}}
	cases := map[string]*http.Request{
		"header and a body":  {Header: declared, ContentLength: -1, Body: io.NopCloser(strings.NewReader("x"))},
		"header and no body": {Header: declared, ContentLength: -1},
	}
	for name, req := range cases {
		_, err := VerifyWebhookRequest(req, fuzzKey, WithMaxBodyBytes(1024))
		if _, ok := errors.AsType[*WebhookBodyTooLargeError](err); !ok {
			t.Errorf("%s: err = %v, want a body too large error", name, err)
		}
	}
	_, err := VerifyWebhookRequest(&http.Request{Header: http.Header{}}, fuzzKey)
	var verification *WebhookVerificationError
	if !errors.As(err, &verification) || verification.Reason != WebhookVerificationReasonMissingHeader {
		t.Errorf("a request with no body: err = %v", err)
	}
}

// TestWebhookRequestReturnsABodyReadError covers a body that fails to read.
func TestWebhookRequestReturnsABodyReadError(t *testing.T) {
	t.Parallel()
	boom := errors.New("the connection broke")
	req := &http.Request{Header: http.Header{}, ContentLength: -1, Body: io.NopCloser(brokenReader{err: boom})}
	_, err := VerifyWebhookRequest(req, fuzzKey)
	if !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "alsoasked: read the webhook body: ") {
		t.Errorf("err = %v, want the wrapped read error", err)
	}
	if _, ok := errors.AsType[*WebhookVerificationError](err); ok {
		t.Error("a read error is not a verification error")
	}
}

// TestSignatureMatchesRefusesWhatIsNotHex covers the decoder's own guard.
func TestSignatureMatchesRefusesWhatIsNotHex(t *testing.T) {
	t.Parallel()
	if signatureMatches([]byte("body"), fuzzKey, "1796126400", "zz") {
		t.Error("a signature that isn't hex matched")
	}
}

// TestWebhookBodiesOfTheWrongShapeAreMalformed covers the v1 normalisation's
// refusals and its empty queries, and the envelope's.
func TestWebhookBodiesOfTheWrongShapeAreMalformed(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"results that aren't a list":         `{"id":"a","status":"success","queries":[{"results":"x"}]}`,
		"a result that isn't an object":      `{"id":"a","status":"success","queries":[{"results":["x"]}]}`,
		"a nested result list that is wrong": `{"id":"a","status":"success","queries":[{"results":[{"results":"x"}]}]}`,
		"a query that isn't an object":       `{"id":"a","queries":["x"]}`,
		"an event without a search ID":       `{"event_id":"e"}`,
	} {
		_, err := readWebhook([]byte(body))
		if !errors.Is(err, errWebhookBody) {
			t.Errorf("%s: err = %v, want errWebhookBody", name, err)
		}
	}
	event, err := readWebhook([]byte(`{"id":"a","status":"running","queries":[]}`))
	if err != nil || len(event.Search.Queries) != 0 || event.Search.IsComplete() {
		t.Errorf("an unfinished v1 body: %+v, %v", event, err)
	}
}

// TestCanonicalJSONKeepsANumberItCannotParse covers a number that is no float.
func TestCanonicalJSONKeepsANumberItCannotParse(t *testing.T) {
	t.Parallel()
	if got := canonical(json.Number("1e999")); got != "1e999" {
		t.Errorf("canonical = %q", got)
	}
	if got := canonical(json.Number("1.50")); got != "1.5" {
		t.Errorf("canonical = %q", got)
	}
}

// TestErrorBuildersHandleTheirEdges covers small branches of the error
// builders.
func TestErrorBuildersHandleTheirEdges(t *testing.T) {
	t.Parallel()
	if got := fieldsOf(nil, nil, []string{"req_1", "req_2"}).requestID; got != "req_2" {
		t.Errorf("fieldsOf takes the request ID %q", got)
	}
	if statesWait(&reply{status: http.StatusOK}, jsonObject{}, nil) {
		t.Error("a 200 states no wait")
	}
	errs := &requestErrors{now: time.Now}
	if err := errs.lastAttemptError(&exchange{}); err != nil {
		t.Errorf("no attempt gives %v", err)
	}
	ok := &exchange{lastSent: &sent{kind: sentWhole, reply: &reply{status: http.StatusOK}}}
	if err := errs.lastAttemptError(ok); err != nil {
		t.Errorf("a 2xx gives %v", err)
	}
	mustContain(t, redirectMessage("", false, " S"), "without a Location header")
	mustContain(t, webhookVerificationMessage("other", false), "failed verification (other)")
	if !firstSet().IsZero() {
		t.Error("firstSet of nothing isn't the zero time")
	}
	for code, want := range map[any]string{"1015": "error 1015 ", json.Number("1.5"): "error 1.5 "} {
		mustContain(t, cloudflareMessage(&reply{status: http.StatusBadGateway}, jsonObject{"error_code": code}, nil), want)
	}
}

// TestATypedRateLimitOnAnotherStatusIsRetryable covers the rate_limit_exceeded
// type under a status that isn't 429.
func TestATypedRateLimitOnAnotherStatusIsRetryable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusServiceUnavailable, `{"status":"rate_limit_exceeded","message":"slow down"}`)}}
		_, err := newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
		var apiErr *APIError
		if !errors.As(err, &apiErr) || !apiErr.Retryable || !errors.Is(err, ErrRateLimit) {
			t.Errorf("err = %v", err)
		}
	})
}

// TestARedirectWithoutALocationIsNamedAsSuch covers its message.
func TestARedirectWithoutALocationIsNamedAsSuch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stack := &fakeStack{script: []reply0{{status: http.StatusFound}}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		var unexpected *UnexpectedResponseError
		if !errors.As(err, &unexpected) {
			t.Fatalf("err = %v", err)
		}
		mustContain(t, unexpected.Error(), "without a Location header")
	})
}

// TestContextEndsAreToldApart covers the retry loop's reading of a context: a
// deadline that passed on the context's own clock while the SDK's is behind.
func TestContextEndsAreToldApart(t *testing.T) {
	t.Parallel()
	behind := realSeams()
	behind.now = func() time.Time { return time.Unix(946684800, 0) }
	loop := &retryLoop{seams: &behind}
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if got := loop.ctxEnd(expired); got != endDeadline {
		t.Errorf("an expired context ended as %v", got)
	}
	if got := loop.ctxEnd(t.Context()); got != endNone {
		t.Errorf("an active context ended as %v", got)
	}
	cancelled, cancelIt := context.WithCancel(t.Context())
	cancelIt()
	if got := loop.ctxEnd(cancelled); got != endCancel {
		t.Errorf("a cancelled context ended as %v", got)
	}
}

// serverError answers every request with a 500.
func serverError(req *http.Request) (*http.Response, error) {
	return statusResponse(req, http.StatusInternalServerError), nil
}

// TestARetryStopsForACancelledContext covers the check before a retry's
// sleep: the context was cancelled during the attempt.
func TestARetryStopsForACancelledContext(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		transport := func(req *http.Request) (*http.Response, error) {
			cancel()
			return serverError(req)
		}
		_, err := funcClient(t, transport, zeroJitter()).GetAccount(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

// TestARetryStopsForADeadlineOnTheSDKsClock covers a deadline that passed on
// the SDK's clock during the attempt.
func TestARetryStopsForADeadlineOnTheSDKsClock(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		ahead := zeroJitter()
		var late atomic.Bool
		ahead.now = func() time.Time {
			if late.Load() {
				return time.Now().Add(2 * time.Hour)
			}
			return time.Now()
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		transport := func(req *http.Request) (*http.Response, error) {
			late.Store(true)
			return serverError(req)
		}
		_, err := funcClient(t, transport, ahead).GetAccount(ctx)
		timeout, isTimeout := errors.AsType[*APITimeoutError](err)
		if !isTimeout || !errors.Is(err, context.DeadlineExceeded) || timeout.Attempts != 1 {
			t.Errorf("err = %#v", err)
		}
	})
}

// TestARetryStopsForAnExpiredWaitBound covers a wait bound that expired
// during the attempt.
func TestARetryStopsForAnExpiredWaitBound(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		slow := func(req *http.Request) (*http.Response, error) {
			<-time.After(time.Second) // A transport that ignores the context.
			return serverError(req)
		}
		_, err := funcClient(t, slow, zeroJitter()).PerformSearch(t.Context(), []string{"a", "b"}, nil, WithWaitTimeout(time.Millisecond))
		if unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err); !ok || unknown.Attempts != 1 {
			t.Errorf("err = %#v", err)
		}
	})
}

// TestARetryReturnsTheErrorOfAFailingSleep covers a replaced sleep seam that
// fails while the context is alive, after a response and after a reset.
func TestARetryReturnsTheErrorOfAFailingSleep(t *testing.T) {
	t.Parallel()
	errBoom := errors.New("the sleep failed")
	synctest.Test(t, func(t *testing.T) {
		broken := zeroJitter()
		broken.sleep = func(context.Context, time.Duration) error { return errBoom }
		if _, err := funcClient(t, serverError, broken).GetAccount(t.Context()); !errors.Is(err, errBoom) {
			t.Errorf("after a response: err = %v", err)
		}
		reset := func(*http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}
		}
		if _, err := funcClient(t, reset, broken).GetAccount(t.Context()); !errors.Is(err, errBoom) {
			t.Errorf("after a reset: err = %v", err)
		}
	})
}

// TestADeleteConfirmationThatIsCutByTheContextReturnsTheCut covers a
// confirming GET that the caller's context ends.
func TestADeleteConfirmationThatIsCutByTheContextReturnsTheCut(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stack := &fakeStack{script: []reply0{
			{err: errors.New("connection reset by peer")},
			jsonReply(http.StatusNotFound, `{"status":"not_found","message":"gone"}`),
			{status: http.StatusOK, delay: time.Hour},
		}}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(10*time.Second, cancel)
		_, err := newUnitClient(t, stack).DeleteSearch(ctx, "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
		if err == nil || !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v", err)
		}
	})
}

// TestAWaitBoundThatPassesBeforeTheFirstPollIsAWaitTimeout covers the wait
// bound's error before a poll's first attempt: the search is known, no poll
// was sent.
func TestAWaitBoundThatPassesBeforeTheFirstPollIsAWaitTimeout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, runningSearchBody)}}
		_, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"a", "b"}, nil, WithWaitTimeout(3*time.Second))
		var waitTimeout *SearchWaitTimeoutError
		if !errors.As(err, &waitTimeout) || waitTimeout.SearchID == "" {
			t.Errorf("err = %v", err)
		}
	})
}

// TestAWaitBoundThatPassesInsideAPollKeepsTheSearchID covers the wait error of
// a poll that was sent, and of one whose sleep returned after the bound.
func TestAWaitBoundThatPassesInsideAPollKeepsTheSearchID(t *testing.T) {
	t.Parallel()
	t.Run("after a failed poll", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, runningSearchBody), {status: http.StatusInternalServerError}}}
			_, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"a", "b"}, nil, WithWaitTimeout(5500*time.Millisecond))
			var waitTimeout *SearchWaitTimeoutError
			if !errors.As(err, &waitTimeout) || waitTimeout.SearchID == "" {
				t.Errorf("err = %v", err)
			}
		})
	})
	t.Run("after a sleep that returned late", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			late := zeroJitter()
			late.sleep = func(ctx context.Context, d time.Duration) error { return sleepCtx(ctx, d+10*time.Second) }
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, runningSearchBody)}}
			_, err := newUnitClient(t, stack, withSeams(late)).PerformSearch(t.Context(), []string{"a", "b"}, nil, WithWaitTimeout(6*time.Second))
			var waitTimeout *SearchWaitTimeoutError
			if !errors.As(err, &waitTimeout) || waitTimeout.SearchID == "" {
				t.Errorf("err = %v", err)
			}
		})
	})
}
