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
