package alsoasked

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

// TestSearchWaitTimeoutErrorWrapsTheContextDeadline checks that a wait that
// ctx's deadline ends matches [context.DeadlineExceeded], at a poll gap and in
// WaitForSearch alike, and that one the wait timeout ends matches nothing.
func TestSearchWaitTimeoutErrorWrapsTheContextDeadline(t *testing.T) {
	t.Parallel()
	const searchID = "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"
	cases := map[string]struct {
		wait         func(*Client, context.Context) error
		ctxDeadline  time.Duration
		wantDeadline bool
	}{
		"deadline in WaitForSearch": {
			func(c *Client, ctx context.Context) error { _, err := c.WaitForSearch(ctx, searchID); return err },
			20 * time.Second, true,
		},
		"deadline in PerformSearch": {
			func(c *Client, ctx context.Context) error {
				_, err := c.PerformSearch(ctx, []string{"a", "b"}, nil)
				return err
			},
			20 * time.Second, true,
		},
		"wait timeout": {
			func(c *Client, ctx context.Context) error {
				_, err := c.WaitForSearch(ctx, searchID, WithWaitTimeout(8*time.Second))
				return err
			},
			time.Hour, false,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				script := []reply0{
					jsonReply(http.StatusOK, runningSearchBody), jsonReply(http.StatusOK, runningSearchBody),
					jsonReply(http.StatusOK, runningSearchBody),
				}
				if name == "deadline in PerformSearch" {
					script = append([]reply0{jsonReply(http.StatusAccepted, runningSearchBody)}, script...)
				}
				ctx, cancel := context.WithTimeout(t.Context(), tc.ctxDeadline)
				defer cancel()
				err := tc.wait(newUnitClient(t, &fakeStack{script: script}), ctx)
				timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
				if !ok {
					t.Fatalf("err = %v", err)
				}
				if got := errors.Is(err, context.DeadlineExceeded); got != tc.wantDeadline {
					t.Errorf("errors.Is(DeadlineExceeded) = %v, want %v", got, tc.wantDeadline)
				}
				if errors.Is(err, context.Canceled) || (timedOut.Unwrap() == nil) == tc.wantDeadline {
					t.Errorf("Unwrap = %v", timedOut.Unwrap())
				}
			})
		})
	}
}

// TestWaitTimeoutBoundsTheFinalBodyRead checks that waitTimeout caps the
// final body read of PerformSearch and WaitForSearch, while WaitForSearch's
// first GET body isn't capped by it.
func TestWaitTimeoutBoundsTheFinalBodyRead(t *testing.T) {
	t.Parallel()
	const searchID = "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"
	t.Run("WaitForSearch poll body", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			poll := jsonReply(http.StatusOK, runningSearchBody)
			poll.bodyGap = 10 * time.Second
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, runningSearchBody), poll}}
			start := time.Now()
			_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), searchID, WithWaitTimeout(8*time.Second))
			timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
			if !ok || timedOut.SearchID != searchID ||
				time.Since(start) != 8*time.Second || len(stack.seen()) != 2 {
				t.Errorf("err = %v after %v, %d requests", err, time.Since(start), len(stack.seen()))
			}
		})
	})
	t.Run("PerformSearch POST body", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			post := jsonReply(http.StatusOK, doneSearchBody)
			post.bodyGap = 5 * time.Second
			stack := &fakeStack{script: []reply0{post}}
			start := time.Now()
			_, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"coffee"}, nil,
				WithWaitTimeout(time.Second))
			unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
			if !ok || unknown.IdempotencyKey == "" || unknown.Attempts != 1 ||
				time.Since(start) != time.Second || len(stack.seen()) != 1 {
				t.Errorf("err = %v after %v, %d requests", err, time.Since(start), len(stack.seen()))
			}
		})
	})
	t.Run("WaitForSearch first GET body is not capped", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			first := jsonReply(http.StatusOK, doneSearchBody)
			first.bodyGap = 2 * time.Second
			stack := &fakeStack{script: []reply0{first}}
			start := time.Now()
			search, err := newUnitClient(t, stack).WaitForSearch(t.Context(), searchID, WithWaitTimeout(0))
			if err != nil || search == nil || !search.IsComplete() ||
				time.Since(start) != 2*time.Second || len(stack.seen()) != 1 {
				t.Errorf("search = %+v, err = %v after %v", search, err, time.Since(start))
			}
		})
	})
}
