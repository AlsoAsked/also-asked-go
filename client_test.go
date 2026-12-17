package alsoasked

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestGetAccountDecodesAndSendsTheContractHeaders checks that get account
// decodes and sends the contract headers.
func TestGetAccountDecodesAndSendsTheContractHeaders(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, accountBody,
			"X-Request-Id", "req_1", "CF-Ray", "8f01-LHR", "X-AlsoAsked-Credits", "110",
			"X-RateLimit-Limit", "200", "X-RateLimit-Remaining", "199", "X-RateLimit-Reset", "1796126700")}}
		client := newUnitClient(t, stack)
		account, err := client.GetAccount(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if account.ID != "6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb" || account.PlanCredits != 100 || account.PayAsYouGoCredits != 10 {
			t.Errorf("account = %+v", account)
		}
		if want := time.Date(2023, 2, 1, 0, 0, 0, 0, time.UTC); !account.CreditsResetAt.Equal(want) {
			t.Errorf("CreditsResetAt = %v", account.CreditsResetAt)
		}
		meta := account.Meta
		if meta.RequestID != "req_1" || meta.RayID != "8f01-LHR" || meta.Credits == nil || *meta.Credits != 110 ||
			meta.RateLimit == nil || meta.RateLimit.Remaining != 199 || meta.RateLimit.ResetAt.Unix() != 1796126700 ||
			meta.Replayed || meta.IdempotencyKey != "" {
			t.Errorf("meta = %+v", meta)
		}
		req := stack.seen()[0]
		if req.method != http.MethodGet || req.path != "/v1.1/account" || req.query != "" {
			t.Errorf("request = %+v", req)
		}
		if req.header.Get("Accept") != "application/json" || req.header.Get("X-Api-Key") != sandboxKey ||
			req.header.Get("Content-Type") != "" || req.header.Get("Idempotency-Key") != "" {
			t.Errorf("headers = %v", req.header)
		}
		mustContain(t, req.header.Get("User-Agent"), "also-asked-go/", "(go/")
	})
}

// TestServerErrorsAreRetriedWithBackoff checks that server errors are
// retried with backoff.
func TestServerErrorsAreRetriedWithBackoff(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			{status: http.StatusServiceUnavailable, header: http.Header{"Content-Type": {"text/html"}}, body: "<html>"},
			{status: http.StatusBadGateway},
			jsonReply(http.StatusOK, accountBody),
		}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		seen := stack.seen()
		// With no jitter a backoff is half its length: 0.5 s, then 1 s.
		if len(seen) != 3 || seen[1].at.Sub(start) != 500*time.Millisecond || seen[2].at.Sub(start) != 1500*time.Millisecond {
			t.Errorf("attempts at %v", seen)
		}
	})
}

// TestRateLimitSleepsRetryAfter checks that rate limit sleeps retry after.
func TestRateLimitSleepsRetryAfter(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, `{"status":"rate_limit_exceeded","message":"Slow down."}`, "Retry-After", "2"),
			jsonReply(http.StatusOK, accountBody),
		}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := stack.seen()[1].at.Sub(start); got != 2*time.Second {
			t.Errorf("second attempt at %v", got)
		}
	})
}

// TestRateLimitBeyondMaxRetryWaitIsReturnedAtOnce checks that rate limit
// beyond max retry wait is returned at once.
func TestRateLimitBeyondMaxRetryWaitIsReturnedAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, `{"status":"rate_limit_exceeded","message":"Slow down."}`,
				"Retry-After", "61", "X-Request-Id", "req_9"),
		}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || !errors.Is(err, ErrRateLimit) {
			t.Fatalf("err = %v", err)
		}
		if apiErr.RetryAfter == nil || *apiErr.RetryAfter != 61*time.Second || apiErr.Attempts != 1 || !apiErr.Retryable ||
			apiErr.RequestID != "req_9" || apiErr.StatusCode != http.StatusTooManyRequests {
			t.Errorf("err = %+v", apiErr)
		}
		mustContain(t, err.Error(), "Slow down.", "Retry after 61 seconds.", "Request IDs: req_9.")
		if len(stack.seen()) != 1 {
			t.Errorf("%d requests", len(stack.seen()))
		}
	})
}

// TestPerformSearchPollsOnTheSchedule checks that perform search polls on
// the schedule.
func TestPerformSearchPollsOnTheSchedule(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, runningSearchBody, "X-Request-Id", "req_1"),
			jsonReply(http.StatusOK, runningSearchBody, "X-Request-Id", "req_2"),
			jsonReply(http.StatusOK, doneSearchBody, "X-Request-Id", "req_3"),
		}}
		start := time.Now()
		search, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"coffee", "tea"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		seen := stack.seen()
		if len(seen) != 3 || seen[1].at.Sub(start) != 5*time.Second || seen[2].at.Sub(start) != 15*time.Second {
			t.Fatalf("requests = %+v", seen)
		}
		if !sameJSON(seen[0].body, `{"terms":["coffee","tea"],"async":true}`) {
			t.Errorf("body = %s", seen[0].body)
		}
		key := seen[0].header.Get("Idempotency-Key")
		if !uuidV4.MatchString(key) || search.Meta.IdempotencyKey != key || search.Meta.RequestID != "req_3" {
			t.Errorf("key = %q, meta = %+v", key, search.Meta)
		}
		if seen[1].method != http.MethodGet || seen[1].path != "/v1.1/search/9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba" ||
			seen[1].header.Get("Idempotency-Key") != "" {
			t.Errorf("poll = %+v", seen[1])
		}
		var questions []string
		for result := range search.ResultsDepthFirst() {
			questions = append(questions, result.Question)
		}
		if len(questions) != 2 || questions[0] != "Why?" || questions[1] != "How?" || !search.IsComplete() {
			t.Errorf("questions = %v", questions)
		}
	})
}

// TestPerformSearchSendsOneTermSynchronouslyWithItsOptions checks that
// perform search sends one term synchronously with its options.
func TestPerformSearchSendsOneTermSynchronouslyWithItsOptions(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, doneSearchBody, "Idempotent-Replayed", " True ")}}
		var limits []time.Duration
		s := zeroJitter()
		s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
		options := &SearchOptions{
			Language: LanguageEn, Region: RegionGB, Depth: new(3), Fresh: new(false), NotifyWebhooks: new(true),
			Coordinates: &Coordinates{Latitude: 51.5, Longitude: -0.12}, IdempotencyKey: "my-key-1",
		}
		client := newUnitClient(t, stack, withSeams(s))
		search, err := client.PerformSearch(t.Context(), []string{"coffee"}, options)
		if err != nil {
			t.Fatal(err)
		}
		want := `{"terms":["coffee"],"language":"en","region":"gb","depth":3,"fresh":false,"notify_webhooks":true,` +
			`"latitude":51.5,"longitude":-0.12,"async":false}`
		req := stack.seen()[0]
		if !sameJSON(req.body, want) || req.header.Get("Idempotency-Key") != "my-key-1" || req.header.Get("Content-Type") != "application/json" {
			t.Errorf("body = %s, headers = %v", req.body, req.header)
		}
		if len(limits) != 1 || limits[0] != 130*time.Second {
			t.Errorf("limits = %v", limits)
		}
		if !search.Meta.Replayed || search.Meta.IdempotencyKey != "my-key-1" {
			t.Errorf("meta = %+v", search.Meta)
		}
	})
}

// TestARequestTimeoutBelowTheServerWaitSendsAsync checks that A request
// timeout below the server wait sends async.
func TestARequestTimeoutBelowTheServerWaitSendsAsync(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, doneSearchBody)}}
		client := newUnitClient(t, stack, WithRequestTimeout(60*time.Second))
		if _, err := client.PerformSearch(t.Context(), []string{"coffee"}, nil); err != nil {
			t.Fatal(err)
		}
		if got := stack.seen()[0].body; !sameJSON(got, `{"terms":["coffee"],"async":true}`) {
			t.Errorf("body = %s", got)
		}
	})
}

// TestAContextDeadlineBelowTheServerWaitSendsAsyncAndLimitsTheAttempt checks
// that A context deadline below the server wait sends async and limits the
// attempt.
func TestAContextDeadlineBelowTheServerWaitSendsAsyncAndLimitsTheAttempt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, doneSearchBody)}}
		var limits []time.Duration
		s := zeroJitter()
		s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
		defer cancel()
		if _, err := newUnitClient(t, stack, withSeams(s)).PerformSearch(ctx, []string{"coffee"}, nil); err != nil {
			t.Fatal(err)
		}
		if got := stack.seen()[0].body; !sameJSON(got, `{"terms":["coffee"],"async":true}`) || limits[0] != 50*time.Second {
			t.Errorf("body = %s, limits = %v", got, limits)
		}
	})
}

// TestARetryAfterAnAmbiguousAttemptSendsAsyncWithTheSameKey checks that A
// retry after an ambiguous attempt sends async with the same key.
func TestARetryAfterAnAmbiguousAttemptSendsAsyncWithTheSameKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{err: errors.New("connection reset")}, jsonReply(http.StatusOK, doneSearchBody)}}
		search, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"coffee"}, nil)
		if err != nil || !search.IsComplete() {
			t.Fatalf("search = %v, err = %v", search, err)
		}
		seen := stack.seen()
		if len(seen) != 2 || !sameJSON(seen[0].body, `{"terms":["coffee"],"async":false}`) ||
			!sameJSON(seen[1].body, `{"terms":["coffee"],"async":true}`) ||
			seen[0].header.Get("Idempotency-Key") != seen[1].header.Get("Idempotency-Key") {
			t.Errorf("requests = %+v", seen)
		}
	})
}

// TestAnAmbiguousPostThatNeverAnswersIsOutcomeUnknown checks that an
// ambiguous post that never answers is outcome unknown.
func TestAnAmbiguousPostThatNeverAnswersIsOutcomeUnknown(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		boom := errors.New("connection reset")
		stack := &fakeStack{script: []reply0{{err: boom}, {err: boom}, {err: boom}}}
		s := zeroJitter()
		s.newKey = func() string { return "test-key-1" }
		_, err := newUnitClient(t, stack, withSeams(s)).StartSearch(t.Context(), []string{"coffee"}, nil)
		unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
		if !ok {
			t.Fatalf("err = %v", err)
		}
		if unknown.IdempotencyKey != "test-key-1" || unknown.Attempts != 3 || unknown.Retryable ||
			unknown.SearchInputs.Terms[0] != "coffee" || unknown.SearchInputs.Options.IdempotencyKey != "" {
			t.Errorf("err = %+v", unknown)
		}
		if want := time.Date(2000, 1, 2, 0, 0, 0, 0, time.UTC); !unknown.RetryBefore.Equal(want) {
			t.Errorf("RetryBefore = %v", unknown.RetryBefore)
		}
		mustContain(t, err.Error(), "No usable response from POST /search after 3 attempts.",
			`PerformSearch(ctx, terms, &alsoasked.SearchOptions{IdempotencyKey: "test-key-1"})`,
			"before 2000-01-02T00:00:00Z", "No response; last attempt sent at")
		var connection *APIConnectionError
		if !errors.As(unknown.Cause, &connection) || !errors.Is(unknown.Cause, boom) {
			t.Errorf("Cause = %v", unknown.Cause)
		}
		if errors.Is(err, ErrServer) || errors.Is(err, boom) || errors.Is(err, context.Canceled) {
			t.Error("the error chains to its cause")
		}
		if _, matches := errors.AsType[*APIConnectionError](err); matches {
			t.Error("errors.As reaches the cause")
		}
	})
}

// TestStartSearchGivesUpOnAConflictAtItsBudget checks that start search
// gives up on A conflict at its budget.
func TestStartSearchGivesUpOnAConflictAtItsBudget(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		conflict := func(id string) reply0 {
			return jsonReply(http.StatusConflict, `{"status":"idempotency_key_in_progress","message":"In progress."}`,
				"Retry-After", "1", "X-Request-Id", id)
		}
		stack := &fakeStack{script: []reply0{conflict("req_c1"), conflict("req_c2"), conflict("req_c3"), conflict("req_c4")}}
		start := time.Now()
		_, err := newUnitClient(t, stack).StartSearch(t.Context(), []string{"coffee"}, nil)
		unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
		if !ok {
			t.Fatalf("err = %v", err)
		}
		// Sleeps of 1, 2, 4 and 8 seconds; the last ends at the 15-second budget.
		if got := time.Since(start); got != 15*time.Second || unknown.Attempts != 4 {
			t.Errorf("elapsed %v, attempts %d", got, unknown.Attempts)
		}
		mustContain(t, err.Error(), "another request is still using the idempotency key",
			"within 6 minutes", "Request IDs: req_c1, req_c2, req_c3, req_c4.")
	})
}

// TestCancelDuringARateLimitSleepEndsTheCall checks that cancel during A
// rate limit sleep ends the call.
func TestCancelDuringARateLimitSleepEndsTheCall(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusTooManyRequests, `{}`, "Retry-After", "30")}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(5*time.Second, cancel)
		start := time.Now()
		_, err := newUnitClient(t, stack).GetAccount(ctx)
		if !errors.Is(err, context.Canceled) || time.Since(start) != 5*time.Second || len(stack.seen()) != 1 {
			t.Errorf("err = %v, elapsed %v, %d requests", err, time.Since(start), len(stack.seen()))
		}
	})
}

// TestCancelledSearchPostCarriesTheKey checks that cancelled search post
// carries the key.
func TestCancelledSearchPostCarriesTheKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{delay: time.Minute, status: http.StatusOK}}}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(10*time.Second, cancel)
		_, err := newUnitClient(t, stack).PerformSearch(ctx, []string{"coffee"}, &SearchOptions{IdempotencyKey: "k-1"})
		unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
		if !ok || !errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || unknown.IdempotencyKey != "k-1" {
			t.Errorf("err = %v", err)
		}
		if _, isTimeout := errors.AsType[*APITimeoutError](unknown.Cause); isTimeout {
			t.Error("a cancel is not a time limit")
		}
		if len(stack.seen()) != 1 {
			t.Errorf("%d requests", len(stack.seen()))
		}
	})
}

// TestADeadlineCutsTheWaitWithTheSearchID checks that A deadline cuts the
// wait with the search I D.
func TestADeadlineCutsTheWaitWithTheSearchID(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, runningSearchBody), jsonReply(http.StatusOK, runningSearchBody),
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		start := time.Now()
		_, err := newUnitClient(t, stack).PerformSearch(ctx, []string{"coffee", "tea"}, nil)
		timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
		if !ok || timedOut.SearchID != "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba" || timedOut.LastSearch == nil ||
			time.Since(start) != 10*time.Second || len(stack.seen()) != 2 {
			t.Errorf("err = %v, elapsed %v, %d requests", err, time.Since(start), len(stack.seen()))
		}
		mustContain(t, err.Error(), `WaitForSearch(ctx, "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")`)
	})
}

// TestADeadlineAfterAnAmbiguousPostWrapsDeadlineExceeded checks that A
// deadline after an ambiguous post wraps deadline exceeded.
func TestADeadlineAfterAnAmbiguousPostWrapsDeadlineExceeded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{delay: time.Hour, status: http.StatusOK}}}
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		_, err := newUnitClient(t, stack).StartSearch(ctx, []string{"coffee"}, nil)
		unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
		if !ok || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v", err)
		}
		// The deadline is a time limit, so the last attempt's error is a timeout.
		timeout, isTimeout := errors.AsType[*APITimeoutError](unknown.Cause)
		if !isTimeout || !errors.Is(timeout, context.DeadlineExceeded) {
			t.Errorf("Cause = %#v", unknown.Cause)
		}
	})
}

// TestADeadlineWithoutASearchIsATimeoutError checks that a deadline without
// a search is a timeout error.
func TestADeadlineWithoutASearchIsATimeoutError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{delay: time.Hour, status: http.StatusOK}}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		_, err := newUnitClient(t, stack).GetAccount(ctx)
		timeout, ok := errors.AsType[*APITimeoutError](err)
		if !ok || !errors.Is(err, context.DeadlineExceeded) || timeout.Attempts != 1 {
			t.Errorf("err = %#v", err)
		}
		if _, isConnection := errors.AsType[*APIConnectionError](err); !isConnection {
			t.Error("an APITimeoutError doesn't unwrap to the connection error")
		}
	})
}

// TestARequestTimeoutEndsAnAttemptAndIsRetried checks that A request timeout
// ends an attempt and is retried.
func TestARequestTimeoutEndsAnAttemptAndIsRetried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{delay: time.Hour, status: http.StatusOK}, jsonReply(http.StatusOK, accountBody)}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if got := stack.seen()[1].at.Sub(start); got != 130*time.Second+500*time.Millisecond {
			t.Errorf("second attempt at %v", got)
		}
	})
}

// TestTheRequestTimeoutCoversHeadersAndBody checks that the 130-second-style
// request timeout is a total per-attempt limit: a response whose headers and
// body together outlast it fails at the limit, not after another body timeout.
func TestTheRequestTimeoutCoversHeadersAndBody(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		slow := jsonReply(http.StatusOK, accountBody)
		slow.delay = 6 * time.Second
		slow.bodyGap = 6 * time.Second
		stack := &fakeStack{script: []reply0{slow}}
		start := time.Now()
		_, err := newUnitClient(t, stack, WithRequestTimeout(10*time.Second), WithMaxRetries(0)).GetAccount(t.Context())
		if _, ok := errors.AsType[*APITimeoutError](err); !ok || time.Since(start) != 10*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}

// TestBodyInactivityAppliesOnlyAfterTheHeaders checks that a response whose
// headers arrive after the body inactivity limit succeeds while the attempt
// is within its request timeout.
func TestBodyInactivityAppliesOnlyAfterTheHeaders(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		slow := jsonReply(http.StatusOK, accountBody)
		slow.delay = 5 * time.Second
		stack := &fakeStack{script: []reply0{slow}}
		s := zeroJitter()
		s.bodyInactivityLimit = 2 * time.Second
		start := time.Now()
		account, err := newUnitClient(t, stack, withSeams(s)).GetAccount(t.Context())
		if err != nil || account.ID == "" || time.Since(start) != 5*time.Second {
			t.Errorf("account = %+v, err = %v after %v", account, err, time.Since(start))
		}
	})
}

// TestEveryAttemptDefaultsTo130Seconds checks that GET, synchronous POST,
// async POST and poll attempts all default to the 130-second request timeout.
func TestEveryAttemptDefaultsTo130Seconds(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, accountBody),
			jsonReply(http.StatusOK, doneSearchBody),
			jsonReply(http.StatusOK, runningSearchBody),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		var limits []time.Duration
		s := zeroJitter()
		s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
		client := newUnitClient(t, stack, withSeams(s))
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if _, err := client.PerformSearch(t.Context(), []string{"coffee"}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := client.PerformSearch(t.Context(), []string{"coffee", "tea"}, nil); err != nil {
			t.Fatal(err)
		}
		if len(limits) != 4 {
			t.Fatalf("limits = %v", limits)
		}
		for i, limit := range limits {
			if limit != 130*time.Second {
				t.Errorf("attempt %d limit = %v, want 130s", i+1, limit)
			}
		}
	})
}

// TestAStalledBodyIsCutAtTheInactivityLimit checks that A stalled body is
// cut at the inactivity limit.
func TestAStalledBodyIsCutAtTheInactivityLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		slow := jsonReply(http.StatusOK, accountBody)
		slow.bodyGap = time.Hour
		stack := &fakeStack{script: []reply0{slow}}
		start := time.Now()
		_, err := newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
		if _, ok := errors.AsType[*APITimeoutError](err); !ok || time.Since(start) != 30*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}

// TestACutBodyIsAConnectionError checks that A cut body is A connection
// error.
func TestACutBodyIsAConnectionError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		cut := jsonReply(http.StatusOK, accountBody)
		cut.bodyErr = errors.New("unexpected EOF")
		stack := &fakeStack{script: []reply0{cut}}
		_, err := newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
		connection, ok := errors.AsType[*APIConnectionError](err)
		if !ok || !connection.Retryable {
			t.Errorf("err = %v", err)
		}
		if _, isTimeout := errors.AsType[*APITimeoutError](err); isTimeout {
			t.Error("a cut body is not a timeout")
		}
	})
}

// TestARedirectIsNeverFollowedOrRetried checks that A redirect is never
// followed or retried.
func TestARedirectIsNeverFollowedOrRetried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{
			status: http.StatusFound, header: http.Header{"Location": {"https://elsewhere.example/account"}}, body: "moved",
		}}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
		if !ok || unexpected.Location != "https://elsewhere.example/account" || unexpected.StatusCode != http.StatusFound ||
			unexpected.Retryable || len(stack.seen()) != 1 {
			t.Errorf("err = %+v", err)
		}
		mustContain(t, err.Error(), "https://elsewhere.example/account", "redirects are never followed")
	})
}

// TestAnUndecodable2xxIsNotRetried checks that an undecodable2xx is not
// retried.
func TestAnUndecodable2xxIsNotRetried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		for name, body := range map[string]string{"not JSON": "<html>", "no id": `{"name":"x"}`, "number id": `{"id":12}`, "bom": "\xEF\xBB\xBF" + accountBody} {
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, body)}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			if _, ok := errors.AsType[*UnexpectedResponseError](err); !ok || len(stack.seen()) != 1 {
				t.Errorf("%s: err = %v", name, err)
			}
		}
	})
}

// TestAnUndecodedContentEncodingIsUnexpected checks that an undecoded
// content encoding is unexpected.
func TestAnUndecodedContentEncodingIsUnexpected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		encoded := jsonReply(http.StatusOK, accountBody, "Content-Encoding", "br")
		stack := &fakeStack{script: []reply0{encoded}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		if _, ok := errors.AsType[*UnexpectedResponseError](err); !ok {
			t.Fatalf("err = %v", err)
		}
		mustContain(t, err.Error(), "Content-Encoding br")
	})
}

// TestStatuses525And526AreNotRetried checks that statuses525 and526 are not
// retried.
func TestStatuses525And526AreNotRetried(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		for _, status := range []int{525, 526} {
			stack := &fakeStack{script: []reply0{{status: status, header: http.Header{"Content-Type": {"text/html"}}}}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || apiErr.Retryable || len(stack.seen()) != 1 {
				t.Errorf("%d: err = %v", status, err)
			}
		}
	})
}

// TestTypedErrorsMatchTheirSentinels checks that typed errors match their
// sentinels.
func TestTypedErrorsMatchTheirSentinels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusUnprocessableEntity,
			`{"status":"validation","message":"Invalid.","errors":[{"field":"terms","message":"bad"},{"message":"worse"}]}`)}}
		_, err := newUnitClient(t, stack).StartSearch(t.Context(), []string{"a", "a"}, nil)
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || !errors.Is(err, ErrValidation) || apiErr.Retryable || len(apiErr.FieldErrors) != 2 ||
			*apiErr.FieldErrors[0].Field != "terms" || apiErr.FieldErrors[1].Field != nil {
			t.Errorf("err = %+v", err)
		}
		if _, isUnknown := errors.AsType[*SearchOutcomeUnknownError](err); isUnknown {
			t.Error("a 422 proves no search exists, and no attempt was ambiguous")
		}
	})
}

// TestADeleteNotFoundAfterAnUncertainAttemptSucceeds checks that a typed
// not_found counts as success after an earlier no-response or 5xx, without a
// confirming GET; a 429 alone does not make the not_found a success.
func TestADeleteNotFoundAfterAnUncertainAttemptSucceeds(t *testing.T) {
	t.Parallel()
	notFound := jsonReply(http.StatusNotFound, `{"status":"not_found","message":"No such search."}`, "X-Request-Id", "req_d")
	serverError := jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`)
	rateLimited := jsonReply(http.StatusTooManyRequests, `{"status":"rate_limit_exceeded","message":"Slow."}`, "Retry-After", "1")
	for name, script := range map[string][]reply0{
		"after lost response": {jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`), notFound},
		"5xx then 429":        {serverError, rateLimited, notFound},
		"429 then 5xx":        {rateLimited, serverError, notFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				stack := &fakeStack{script: script}
				meta, err := newUnitClient(t, stack).DeleteSearch(t.Context(), "abc")
				if err != nil || meta.RequestID != "req_d" {
					t.Fatalf("meta = %+v, err = %v", meta, err)
				}
				for _, req := range stack.seen() {
					if req.method != http.MethodDelete {
						t.Errorf("request method = %s, want DELETE only", req.method)
					}
				}
			})
		})
	}
	t.Run("429 then not found", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			stack := &fakeStack{script: []reply0{rateLimited, notFound}}
			_, err := newUnitClient(t, stack).DeleteSearch(t.Context(), "abc")
			if !errors.Is(err, ErrNotFound) || len(stack.seen()) != 2 {
				t.Errorf("err = %v, %d requests", err, len(stack.seen()))
			}
		})
	})
}

// TestADeleteNotFoundOnTheFirstAttemptIsReturned checks that A delete not
// found on the first attempt is returned.
func TestADeleteNotFoundOnTheFirstAttemptIsReturned(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusNotFound, `{"status":"not_found","message":"No such search."}`)}}
		_, err := newUnitClient(t, stack).DeleteSearch(t.Context(), "abc")
		if !errors.Is(err, ErrNotFound) || len(stack.seen()) != 1 {
			t.Errorf("err = %v", err)
		}
	})
}

// TestWaitForSearchWithAZeroTimeoutReadsOnce checks that wait for search
// with A zero timeout reads once.
func TestWaitForSearchWithAZeroTimeoutReadsOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, runningSearchBody)}}
		start := time.Now()
		_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba", WithWaitTimeout(0))
		timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
		if !ok || timedOut.LastSearch == nil || time.Since(start) != 0 || len(stack.seen()) != 1 {
			t.Errorf("err = %v", err)
		}
	})
}

// TestWaitForSearchReturnsTheCompleteSearchAtOnce checks that wait for
// search returns the complete search at once.
func TestWaitForSearchReturnsTheCompleteSearchAtOnce(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, doneSearchBody)}}
		search, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
		if err != nil || !search.IsComplete() || search.Meta.IdempotencyKey != "" {
			t.Errorf("search = %+v, err = %v", search, err)
		}
	})
}

// TestADeletedSearchEndsTheWait checks that A deleted search ends the wait.
func TestADeletedSearchEndsTheWait(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK,
			`{"id":"abc","deleted":true,"created_at":"2026-12-01T12:00:00Z","updated_at":"2026-12-01T12:01:00Z"}`)}}
		_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "abc")
		deleted, ok := errors.AsType[*SearchDeletedError](err)
		if !ok || deleted.SearchID != "abc" {
			t.Errorf("err = %v", err)
		}
	})
}

// TestListSearchesSendsOnlyWhatTheCallerSet checks that list searches sends
// only what the caller set.
func TestListSearchesSendsOnlyWhatTheCallerSet(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		page := `{"results":[],"total":0,"page":1}`
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, page), jsonReply(http.StatusOK, page), jsonReply(http.StatusOK, page), jsonReply(http.StatusOK, page),
		}}
		client := newUnitClient(t, stack)
		for _, args := range [][2]int{{0, 0}, {2, 0}, {0, 5}, {3, 7}} {
			if _, err := client.ListSearches(t.Context(), args[0], args[1]); err != nil {
				t.Fatal(err)
			}
		}
		wantQueries := []map[string]string{
			{}, {"page": "2"}, {"count": "5"}, {"page": "3", "count": "7"},
		}
		seen := stack.seen()
		if len(seen) != len(wantQueries) {
			t.Fatalf("%d requests, want %d", len(seen), len(wantQueries))
		}
		for i, req := range seen {
			if !sameQuery(req.query, wantQueries[i]) {
				t.Errorf("query %d = %q, want %v", i, req.query, wantQueries[i])
			}
		}
	})
}

func summaryPage(page int, ids ...string) string {
	var body strings.Builder
	body.WriteString(`{"results":[`)
	for i, id := range ids {
		if i > 0 {
			body.WriteString(",")
		}
		body.WriteString(`{"id":"` + id + `","status":"success","terms":["t"],"deleted":false}`)
	}
	body.WriteString(`],"total":9,"page":` + strconv.Itoa(page) + `}`)
	return body.String()
}

// TestIterateSearchesSkipsRepeatsAndStopsOnAShortPage checks that iterate
// searches skips repeats and stops on A short page.
func TestIterateSearchesSkipsRepeatsAndStopsOnAShortPage(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, summaryPage(1, "a", "b")),
			jsonReply(http.StatusOK, summaryPage(2, "b", "c")),
			jsonReply(http.StatusOK, summaryPage(3, "d")),
		}}
		var ids []string
		for item, err := range newUnitClient(t, stack).IterateSearches(t.Context(), 0, 2) {
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, item.ID)
		}
		seen := stack.seen()
		if len(ids) != 4 || ids[0] != "a" || ids[1] != "b" || ids[2] != "c" || ids[3] != "d" ||
			len(seen) != 3 || !sameQuery(seen[0].query, map[string]string{"page": "1", "count": "2"}) ||
			!sameQuery(seen[2].query, map[string]string{"page": "3", "count": "2"}) {
			t.Errorf("ids = %v, requests = %+v", ids, seen)
		}
	})
}

// TestIterateSearchesCarriesThePageOfARateLimit checks that iterate searches
// carries the page of A rate limit.
func TestIterateSearchesCarriesThePageOfARateLimit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, summaryPage(1, "a", "b")),
			jsonReply(http.StatusTooManyRequests, `{}`, "Retry-After", "120"),
		}}
		var failure error
		count := 0
		for _, err := range newUnitClient(t, stack).IterateSearches(t.Context(), 1, 2) {
			if err != nil {
				failure = err
				continue
			}
			count++
		}
		apiErr, ok := errors.AsType[*APIError](failure)
		if !ok || apiErr.Page != 2 || !errors.Is(failure, ErrRateLimit) || count != 2 {
			t.Errorf("err = %+v, count = %d", failure, count)
		}
	})
}

// TestIterateSearchesStopsWhenTheCallerBreaks checks that iterate searches
// stops when the caller breaks.
func TestIterateSearchesStopsWhenTheCallerBreaks(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, summaryPage(1, "a", "b"))}}
		for _, err := range newUnitClient(t, stack).IterateSearches(t.Context(), 0, 2) {
			if err != nil {
				t.Fatal(err)
			}
			break
		}
		if len(stack.seen()) != 1 {
			t.Errorf("%d requests", len(stack.seen()))
		}
	})
}

// TestLocalValidationSendsNothing checks that local validation sends
// nothing.
func TestLocalValidationSendsNothing(t *testing.T) {
	t.Parallel()
	nan := Coordinates{Latitude: math.NaN(), Longitude: 0}
	cases := map[string]struct {
		call     func(*Client) error
		argument string
	}{
		"empty terms":   {func(c *Client) error { _, err := c.StartSearch(t.Context(), nil, nil); return err }, "terms"},
		"invalid UTF-8": {func(c *Client) error { _, err := c.StartSearch(t.Context(), []string{"\xff"}, nil); return err }, "terms"},
		"bad key": {func(c *Client) error {
			_, err := c.StartSearch(t.Context(), []string{"a"}, &SearchOptions{IdempotencyKey: "a b"})
			return err
		}, "IdempotencyKey"},
		"NaN": {func(c *Client) error {
			_, err := c.StartSearch(t.Context(), []string{"a"}, &SearchOptions{Coordinates: &nan})
			return err
		}, "Coordinates"},
		"search ID": {func(c *Client) error { _, err := c.GetSearch(t.Context(), "a/b"); return err }, "searchID"},
		"empty ID":  {func(c *Client) error { _, err := c.DeleteSearch(t.Context(), ""); return err }, "searchID"},
		"wait timeout": {func(c *Client) error {
			_, err := c.PerformSearch(t.Context(), []string{"a"}, nil, WithWaitTimeout(-1))
			return err
		}, "WithWaitTimeout"},
		"wait for ID": {func(c *Client) error { _, err := c.WaitForSearch(t.Context(), "a-b"); return err }, "searchID"},
		"wait for time": {func(c *Client) error {
			_, err := c.WaitForSearch(t.Context(), "ab", WithWaitTimeout(-time.Second))
			return err
		}, "WithWaitTimeout"},
		"key too long": {func(c *Client) error {
			_, err := c.StartSearch(t.Context(), []string{"a"}, &SearchOptions{IdempotencyKey: strings.Repeat("a", 256)})
			return err
		}, "IdempotencyKey"},
		"key with comma": {func(c *Client) error {
			_, err := c.StartSearch(t.Context(), []string{"a"}, &SearchOptions{IdempotencyKey: "a,b"})
			return err
		}, "IdempotencyKey"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			stack := &fakeStack{}
			err := tc.call(newUnitClient(t, stack))
			invalid, ok := errors.AsType[*InvalidArgumentError](err)
			if !ok || invalid.Argument != tc.argument || len(stack.seen()) != 0 {
				t.Errorf("err = %v", err)
			}
			mustContain(t, err.Error(), tc.argument)
		})
	}
}
