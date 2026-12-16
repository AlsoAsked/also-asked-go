package alsoasked

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestDeadlineCut429WrapsDeadlineExceeded checks that a 429 ended by the
// caller's context deadline is still a rate-limit error and wraps
// DeadlineExceeded.
func TestDeadlineCut429WrapsDeadlineExceeded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, `{"status":"rate_limit_exceeded","message":"Slow down."}`,
				"Retry-After", "10"),
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err := newUnitClient(t, stack).GetAccount(ctx)
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || !errors.Is(err, ErrRateLimit) || !errors.Is(err, context.DeadlineExceeded) ||
			!errors.Is(apiErr.Unwrap(), context.DeadlineExceeded) {
			t.Fatalf("err = %#v, unwrap = %v", err, errors.Unwrap(err))
		}
		if apiErr.Attempts != 1 || apiErr.RetryAfter == nil || *apiErr.RetryAfter != 10*time.Second {
			t.Errorf("apiErr = %+v", apiErr)
		}
	})
}

// TestReplayedComesOnlyFromTheSearchPost checks that Idempotent-Replayed on a
// non-POST call or on a poll doesn't set ResponseMeta.Replayed.
func TestReplayedComesOnlyFromTheSearchPost(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, accountBody, "Idempotent-Replayed", "true"),
			jsonReply(http.StatusOK, doneSearchBody, "Idempotent-Replayed", "true"),
		}}
		client := newUnitClient(t, stack)
		account, err := client.GetAccount(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if account.Meta.Replayed {
			t.Error("GetAccount reported Replayed from its response header")
		}
		search, err := client.WaitForSearch(t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
		if err != nil {
			t.Fatal(err)
		}
		if search.Meta.Replayed {
			t.Error("WaitForSearch reported Replayed from its response header")
		}

		stack = &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, runningSearchBody),
			jsonReply(http.StatusOK, doneSearchBody, "Idempotent-Replayed", "true"),
		}}
		search, err = newUnitClient(t, stack).PerformSearch(t.Context(), []string{"coffee"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if search.Meta.Replayed {
			t.Error("a poll's Idempotent-Replayed header set Replayed on a non-replayed POST")
		}

		stack = &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, runningSearchBody, "Idempotent-Replayed", "true"),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		search, err = newUnitClient(t, stack).PerformSearch(t.Context(), []string{"coffee"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !search.Meta.Replayed || search.Meta.IdempotencyKey == "" {
			t.Errorf("a replayed POST's meta = %+v", search.Meta)
		}
	})
}

// TestWaitTimeoutAndDeletedErrorsKeepRetryAfter checks that a last 200
// response's Retry-After is carried on the wait-timeout and deleted errors.
func TestWaitTimeoutAndDeletedErrorsKeepRetryAfter(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, runningSearchBody, "Retry-After", "2"),
		}}
		_, err := newUnitClient(t, stack).WaitForSearch(
			t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba", WithWaitTimeout(0),
		)
		timeout, ok := errors.AsType[*SearchWaitTimeoutError](err)
		if !ok || timeout.RetryAfter == nil || *timeout.RetryAfter != 2*time.Second {
			t.Fatalf("err = %#v", err)
		}

		stack = &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, deletedSearchBody, "Retry-After", "3"),
		}}
		_, err = newUnitClient(t, stack).WaitForSearch(t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
		deleted, ok := errors.AsType[*SearchDeletedError](err)
		if !ok || deleted.RetryAfter == nil || *deleted.RetryAfter != 3*time.Second {
			t.Fatalf("deleted err = %#v", err)
		}
	})
}

// TestDateRetryAfterIsMeasuredFromArrival checks that an IMF-fixdate
// Retry-After without a Date header is measured from when the response arrived.
func TestDateRetryAfterIsMeasuredFromArrival(t *testing.T) {
	t.Parallel()
	arrived := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := &reply{
		status:    http.StatusTooManyRequests,
		header:    http.Header{"Retry-After": {"Tue, 01 Dec 2026 12:00:10 GMT"}},
		arrivedAt: arrived,
	}
	errs := &requestErrors{now: func() time.Time { return arrived.Add(time.Hour) }}
	d := errs.retryAfter(r)
	if d == nil || *d != 10*time.Second {
		t.Fatalf("RetryAfter = %v, want 10s", d)
	}
}

// TestDateRetryAfterUsesNowWhenArrivalIsMissing checks the fallback clock for a
// synthetic reply with no arrival time.
func TestDateRetryAfterUsesNowWhenArrivalIsMissing(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	r := &reply{
		status: http.StatusTooManyRequests,
		header: http.Header{"Retry-After": {"Tue, 01 Dec 2026 12:00:10 GMT"}},
	}
	errs := &requestErrors{now: func() time.Time { return now }}
	d := errs.retryAfter(r)
	if d == nil || *d != 10*time.Second {
		t.Fatalf("RetryAfter = %v, want 10s", d)
	}
}

// TestLateConflictSleepStopsAndKeeps409Message checks that a conflict sleep
// that returns past the budget sends no other POST and uses the 409 message.
func TestLateConflictSleepStopsAndKeeps409Message(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		call func(context.Context, *Client) error
	}{
		{"startSearch", func(ctx context.Context, c *Client) error {
			_, err := c.StartSearch(ctx, []string{"coffee"}, nil)
			return err
		}},
		{"performSearch", func(ctx context.Context, c *Client) error {
			_, err := c.PerformSearch(ctx, []string{"coffee"}, nil, WithWaitTimeout(5*time.Second))
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				stack := &fakeStack{script: []reply0{
					jsonReply(http.StatusConflict, `{"status":"idempotency_key_in_progress","message":"Wait."}`,
						"Retry-After", "1"),
				}}
				s := zeroJitter()
				s.sleep = func(ctx context.Context, d time.Duration) error {
					return sleepCtx(ctx, d+20*time.Second)
				}
				err := tc.call(t.Context(), newUnitClient(t, stack, withSeams(s)))
				unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
				if !ok || unknown.Attempts != 1 || len(stack.seen()) != 1 {
					t.Fatalf("err = %#v, %d requests", err, len(stack.seen()))
				}
				mustContain(t, err.Error(), "another request is still using the idempotency key", "6 minutes")
			})
		})
	}
}

// TestStatus600IsNotRetriedOrRetryable checks that only 500 through 599 are
// treated as server errors.
func TestStatus600IsNotRetriedOrRetryable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{
			status: 600,
			header: http.Header{"Content-Type": {"text/plain"}},
			body:   "blocked",
		}}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || apiErr.StatusCode != 600 || apiErr.Retryable || apiErr.Attempts != 1 ||
			len(stack.seen()) != 1 {
			t.Fatalf("err = %#v, %d requests", err, len(stack.seen()))
		}
	})
}

// TestBaseURLWhitespaceBeforeTrailingSlashIsRefused checks the whitespace check
// runs after the one trailing slash is removed.
func TestBaseURLWhitespaceBeforeTrailingSlashIsRefused(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"https://example.com/v1.1 /", "https://example.com/v1.1\t/"} {
		if _, err := NewClient(sandboxKey, WithBaseURL(base)); err == nil {
			t.Errorf("%q was accepted", base)
		} else if _, ok := errors.AsType[*ConfigurationError](err); !ok {
			t.Errorf("%q: err = %v", base, err)
		}
	}
}

// TestUntypedMessagePrefersAStringMessage checks the contract's shape order
// when a body has both a string message and a numeric status.
func TestUntypedMessagePrefersAStringMessage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusInternalServerError, `{"status":500,"error_code":500,"message":"gateway oops"}`),
		}}
		_, err := newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
		mustContain(t, err.Error(), "gateway oops")
		if got := err.Error(); strings.Contains(got, "Cloudflare returned") {
			t.Errorf("message = %q", got)
		}
	})
}

// TestRepeatedSingleValueHeadersCountAsAbsent checks Allow, Location and
// Content-Type headers sent twice count as absent.
func TestRepeatedSingleValueHeadersCountAsAbsent(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{
			status: http.StatusMethodNotAllowed,
			header: http.Header{
				"Content-Type": {"application/json"},
				"Allow":        {"GET", "POST"},
			},
			body: `{"status":"method_not_allowed","message":"No."}`,
		}}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || apiErr.Allow != "" {
			t.Fatalf("err = %#v", err)
		}

		stack = &fakeStack{script: []reply0{{
			status: http.StatusForbidden,
			header: http.Header{"Content-Type": {"text/html", "text/plain"}},
			body:   "blocked",
		}}}
		_, err = newUnitClient(t, stack).GetAccount(t.Context())
		apiErr, ok = errors.AsType[*APIError](err)
		if !ok || apiErr.ContentType != "" {
			t.Fatalf("err = %#v", err)
		}
		mustContain(t, err.Error(), "(403, no content type)")

		stack = &fakeStack{script: []reply0{{
			status: http.StatusFound,
			header: http.Header{
				"Content-Type": {"application/json"},
				"Location":     {"https://a.example", "https://b.example"},
			},
			body: `{}`,
		}}}
		_, err = newUnitClient(t, stack).GetAccount(t.Context())
		unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
		if !ok || unexpected.Location != "" {
			t.Fatalf("err = %#v", err)
		}
		mustContain(t, err.Error(), "redirected without a Location header")
	})
}

// TestBodyExcerptKeepsBOM checks that a leading UTF-8 byte order mark is part
// of the excerpt.
func TestBodyExcerptKeepsBOM(t *testing.T) {
	t.Parallel()
	if got, want := bodyExcerpt([]byte("\xEF\xBB\xBFblocked")), "\uFEFFblocked"; got != want {
		t.Errorf("bodyExcerpt = %q, want %q", got, want)
	}
}

// TestTimestampOffsetOutsideYearsIsMissing checks that an offset conversion
// outside years 0001 through 9999 decodes as a missing timestamp.
func TestTimestampOffsetOutsideYearsIsMissing(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		"0001-01-01T00:00:00+01:00",
		"9999-12-31T23:59:59-01:00",
	} {
		search, err := readSearch([]byte(
			`{"id":"id","created_at":"`+value+`","updated_at":"`+value+`","cached_at":"`+value+`"}`,
		), nil)
		if err != nil {
			t.Fatal(err)
		}
		if !search.CreatedAt.Equal(epoch()) || !search.UpdatedAt.Equal(epoch()) || search.CachedAt != nil {
			t.Errorf("%s decoded as %v, %v, %v", value, search.CreatedAt, search.UpdatedAt, search.CachedAt)
		}
	}
}

// TestNewClientFromEnvAppliesEachOptionOnce checks that an option runs once,
// not once to inspect it and again to build the client.
func TestNewClientFromEnvAppliesEachOptionOnce(t *testing.T) {
	t.Setenv(apiKeyVariable, sandboxKey)
	count := 0
	_, err := NewClientFromEnv(ClientOption{apply: func(*settings) { count++ }})
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Errorf("option applied %d times", count)
	}
}

// TestWaitForSearchExpiredContextNamesTheUnsentGET checks that an already
// expired context sends nothing and ends with suffix.notSent.
func TestWaitForSearchExpiredContextNamesTheUnsentGET(t *testing.T) {
	t.Parallel()
	stack := &fakeStack{}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := newUnitClient(t, stack).WaitForSearch(ctx, "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
	timeout, ok := errors.AsType[*SearchWaitTimeoutError](err)
	if !ok || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %#v", err)
	}
	if len(stack.seen()) != 0 {
		t.Fatalf("%d requests sent", len(stack.seen()))
	}
	mustContain(t, err.Error(),
		"No request was sent, GET /search/9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba.")
	if timeout.LastSearch != nil || timeout.RequestID != "" {
		t.Errorf("err = %+v", timeout)
	}
}

// TestIdempotencyKeyOf255IsAccepted checks the accepted boundary of the key.
func TestIdempotencyKeyOf255IsAccepted(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("a", 255)
	stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, doneSearchBody)}}
	_, err := newUnitClient(t, stack).StartSearch(
		t.Context(), []string{"coffee"}, &SearchOptions{IdempotencyKey: key},
	)
	if err != nil {
		t.Fatal(err)
	}
	if got := stack.seen()[0].header.Get("Idempotency-Key"); got != key {
		t.Errorf("Idempotency-Key length = %d", len(got))
	}
}

// TestALocalRequestBuildFailureIsNotAnAttempt checks that failing to build the
// request doesn't count as an attempt or mark a POST ambiguous.
func TestALocalRequestBuildFailureIsNotAnAttempt(t *testing.T) {
	t.Parallel()
	stack := &fakeStack{}
	client := newUnitClient(t, stack)
	state := startState("key", SearchInputs{Terms: []string{"coffee"}}, time.Now(), true)
	spec := client.newSpec(t.Context(), http.MethodPost, "/search")
	spec.idempotencyKey = "key"
	spec.search = &searchCall{state: state}
	spec.body = func(bool) ([]byte, error) { return nil, errors.New("body failed") }
	_, err := client.loop.request(t.Context(), spec)
	if err == nil || err.Error() != "body failed" {
		t.Fatalf("err = %v", err)
	}
	if len(stack.seen()) != 0 || state.ambiguous {
		t.Errorf("sent %d requests, ambiguous %v", len(stack.seen()), state.ambiguous)
	}
}

// TestALocalRequestBuildFailureAfterAnAmbiguousAttemptKeepsTheKey checks that
// an outcome-unknown error from an earlier attempt is not replaced by the bare
// local failure, and that the failed attempt is not counted or observed.
func TestALocalRequestBuildFailureAfterAnAmbiguousAttemptKeepsTheKey(t *testing.T) {
	t.Parallel()
	stack := &fakeStack{script: []reply0{{status: http.StatusBadGateway, body: "bad gateway"}}}
	s := zeroJitter()
	s.sleep = func(context.Context, time.Duration) error { return nil }
	observed := 0
	s.onAttempt = func(*http.Request, time.Duration) { observed++ }
	client := newUnitClient(t, stack, withSeams(s))
	state := startState("key", SearchInputs{Terms: []string{"coffee"}}, time.Now(), true)
	spec := client.newSpec(t.Context(), http.MethodPost, "/search")
	spec.idempotencyKey = "key"
	spec.search = &searchCall{state: state}
	calls := 0
	spec.body = func(bool) ([]byte, error) {
		calls++
		if calls == 1 {
			return []byte(`{"terms":["coffee"],"async":true}`), nil
		}
		return nil, errors.New("body failed")
	}
	_, err := client.loop.request(t.Context(), spec)
	unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
	if !ok || unknown.Attempts != 1 || unknown.IdempotencyKey != "key" ||
		unknown.Cause == nil || unknown.Cause.Error() != "body failed" {
		t.Fatalf("err = %#v", err)
	}
	if len(stack.seen()) != 1 || observed != 1 {
		t.Errorf("sent %d requests, observed %d attempts", len(stack.seen()), observed)
	}
}

// noProgressBody returns no bytes and no error, sleeping between reads and
// ignoring the request context.
type noProgressBody struct {
	delay time.Duration
}

func (b *noProgressBody) Read([]byte) (int, error) {
	<-time.After(b.delay)
	return 0, nil
}

func (*noProgressBody) Close() error { return nil }

// stallEOFBody sleeps, ignoring the request context, then returns a whole body
// with EOF.
type stallEOFBody struct {
	delay time.Duration
	data  []byte
}

func (b *stallEOFBody) Read(p []byte) (int, error) {
	<-time.After(b.delay)
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, io.EOF
}

func (*stallEOFBody) Close() error { return nil }

type bodyStack struct {
	body io.ReadCloser
}

func (s *bodyStack) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"application/json"}},
		Body:       s.body,
		Request:    req,
	}, nil
}

// TestZeroProgressReadsDoNotResetTheInactivityLimit checks that repeated
// (0, nil) reads can't keep a stalled body alive past its limit.
func TestZeroProgressReadsDoNotResetTheInactivityLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		s := realSeams()
		s.bodyInactivityLimit = time.Second
		s.random = func() float64 { return 0 }
		client, err := NewClient(sandboxKey,
			WithHTTPClient(&http.Client{Transport: &bodyStack{body: &noProgressBody{delay: 400 * time.Millisecond}}}),
			withSeams(s), WithMaxRetries(0))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = client.GetAccount(t.Context())
		if _, ok := errors.AsType[*APITimeoutError](err); !ok {
			t.Fatalf("err = %#v", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Errorf("the inactivity limit took %v", elapsed)
		}
	})
}

// TestEOFAfterTheInactivityLimitIsNotASuccess checks that data and EOF that
// arrive after the body limit are a timeout, not a complete response.
func TestEOFAfterTheInactivityLimitIsNotASuccess(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		s := realSeams()
		s.bodyInactivityLimit = time.Second
		s.random = func() float64 { return 0 }
		client, err := NewClient(sandboxKey,
			WithHTTPClient(&http.Client{Transport: &bodyStack{
				body: &stallEOFBody{delay: 2 * time.Second, data: []byte(accountBody)},
			}}),
			withSeams(s), WithMaxRetries(0))
		if err != nil {
			t.Fatal(err)
		}
		_, err = client.GetAccount(t.Context())
		if _, ok := errors.AsType[*APITimeoutError](err); !ok {
			t.Fatalf("err = %#v", err)
		}
	})
}
