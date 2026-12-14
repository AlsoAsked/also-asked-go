package alsoasked

import (
	"net/http"
	"slices"
	"testing"
	"testing/synctest"
	"time"
)

const (
	rateLimitBody = `{"status":"rate_limit_exceeded","message":"Slow down."}`
	pollSearchID  = "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"
)

// requestTimes returns when each request was sent, from start.
func requestTimes(stack *fakeStack, start time.Time) []time.Duration {
	var times []time.Duration
	for _, req := range stack.seen() {
		times = append(times, req.at.Sub(start))
	}
	return times
}

// TestPollRateLimitsBackOffLongerEachTime checks that the 429s of one poll,
// none with a Retry-After, wait 0.5, 1 and 2 seconds (no jitter halves the
// backoff), though a poll's 429 spends no retry: maxRetries 0 still waits.
func TestPollRateLimitsBackOffLongerEachTime(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		start := time.Now()
		search, err := newUnitClient(t, stack, WithMaxRetries(0)).WaitForSearch(t.Context(), pollSearchID)
		if err != nil || !search.IsComplete() {
			t.Fatalf("search = %+v, err = %v", search, err)
		}
		want := []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond, 3500 * time.Millisecond}
		if got := requestTimes(stack, start); !slices.Equal(got, want) {
			t.Errorf("requests at %v, want %v", got, want)
		}
	})
}

// TestPollRateLimitWithRetryAfterWaitsItAndCountsInTheRun checks that a 429
// with a usable Retry-After still waits it, plus jitter, and counts in the
// poll's run of 429s, so the next one without it waits the second backoff.
func TestPollRateLimitWithRetryAfterWaitsItAndCountsInTheRun(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, rateLimitBody, "Retry-After", "1"),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).WaitForSearch(t.Context(), pollSearchID); err != nil {
			t.Fatal(err)
		}
		want := []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second}
		if got := requestTimes(stack, start); !slices.Equal(got, want) {
			t.Errorf("requests at %v, want %v", got, want)
		}
	})
}

// TestA5xxAfterPollRateLimitsUsesTheRetryCount checks that a 5xx on a poll
// that had 429s is backed off by the retries it has spent, not by the run of
// 429s, which it ends.
func TestA5xxAfterPollRateLimitsUsesTheRetryCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			{status: http.StatusServiceUnavailable},
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			{status: http.StatusServiceUnavailable},
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).WaitForSearch(t.Context(), pollSearchID); err != nil {
			t.Fatal(err)
		}
		// The first 5xx is retry 1 (0.5 s); the 429s are runs 1 and 2 (0.5 s, 1 s); the second
		// 5xx is retry 2 (1 s), where the run of 429s would have given 0.5 s.
		want := []time.Duration{
			0, 500 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second,
		}
		if got := requestTimes(stack, start); !slices.Equal(got, want) {
			t.Errorf("requests at %v, want %v", got, want)
		}
	})
}

// TestPollRateLimitRunStartsAgainAfterA200 checks that the run of 429s is the
// poll's own: the next poll, after a 200 that isn't complete, backs off from
// the first step again.
func TestPollRateLimitRunStartsAgainAfterA200(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusOK, runningSearchBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).WaitForSearch(t.Context(), pollSearchID); err != nil {
			t.Fatal(err)
		}
		want := []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond}
		got := requestTimes(stack, start)
		if len(got) != 5 || !slices.Equal(got[:3], want) || got[4]-got[3] != 500*time.Millisecond {
			t.Errorf("requests at %v, want the first three at %v and the last two 500ms apart", got, want)
		}
	})
}

// TestRateLimitOfAnotherCallStillUsesTheRetryCount checks that a call that
// isn't a poll keeps counting its 429s as retries: the third 429 of a
// GetAccount with the default two retries is raised.
func TestRateLimitOfAnotherCallStillUsesTheRetryCount(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
			jsonReply(http.StatusTooManyRequests, rateLimitBody),
		}}
		start := time.Now()
		if _, err := newUnitClient(t, stack).GetAccount(t.Context()); err == nil {
			t.Fatal("no error")
		}
		want := []time.Duration{0, 500 * time.Millisecond, 1500 * time.Millisecond}
		if got := requestTimes(stack, start); !slices.Equal(got, want) {
			t.Errorf("requests at %v, want %v", got, want)
		}
	})
}
