package alsoasked

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestADeadlineThatPassedBeforeTheFirstAttemptSendsNothing checks that a call
// whose context deadline has passed sends nothing and raises a retryable
// timeout with no attempts, whose message says no request was sent.
func TestADeadlineThatPassedBeforeTheFirstAttemptSendsNothing(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		call func(*Client, context.Context) error
		path string
	}{
		"GetAccount": {
			func(c *Client, ctx context.Context) error { _, err := c.GetAccount(ctx); return err },
			"GET /account",
		},
		"PerformSearch": {
			func(c *Client, ctx context.Context) error {
				_, err := c.PerformSearch(ctx, []string{"a"}, nil)
				return err
			},
			"POST /search",
		},
		"StartSearch": {
			func(c *Client, ctx context.Context) error {
				_, err := c.StartSearch(ctx, []string{"a"}, nil)
				return err
			},
			"POST /search",
		},
		"ListSearches": {
			func(c *Client, ctx context.Context) error { _, err := c.ListSearches(ctx, 0, 0); return err },
			"GET /search",
		},
		"GetSearch": {
			func(c *Client, ctx context.Context) error { _, err := c.GetSearch(ctx, "abc"); return err },
			"GET /search/abc",
		},
		"DeleteSearch": {
			func(c *Client, ctx context.Context) error { _, err := c.DeleteSearch(ctx, "abc"); return err },
			"DELETE /search/abc",
		},
		"IterateSearches": {
			func(c *Client, ctx context.Context) error {
				for _, err := range c.IterateSearches(ctx, 0, 0) {
					return err
				}
				return nil
			},
			"GET /search",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				stack := &fakeStack{}
				ctx, cancel := context.WithDeadline(t.Context(), time.Now())
				defer cancel()
				err := tc.call(newUnitClient(t, stack), ctx)
				timeout, ok := errors.AsType[*APITimeoutError](err)
				if !ok || timeout.Attempts != 0 || !timeout.Retryable || !errors.Is(err, context.DeadlineExceeded) ||
					len(timeout.RequestIDs) != 0 || timeout.RequestID != "" || len(stack.seen()) != 0 {
					t.Fatalf("err = %#v", err)
				}
				mustContain(t, err.Error(), "The call's time limit passed before a response arrived. No request was sent, "+tc.path+".")
				if strings.Contains(err.Error(), "last attempt sent") || strings.Contains(err.Error(), "No response") {
					t.Errorf("message = %q", err)
				}
			})
		})
	}
}

// TestACancelledContextBeforeTheFirstAttemptSendsNothing checks that a context
// cancelled before every call returns its own error, with no request.
func TestACancelledContextBeforeTheFirstAttemptSendsNothing(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*Client, context.Context) error{
		"GetAccount":   func(c *Client, ctx context.Context) error { _, err := c.GetAccount(ctx); return err },
		"ListSearches": func(c *Client, ctx context.Context) error { _, err := c.ListSearches(ctx, 0, 0); return err },
		"GetSearch":    func(c *Client, ctx context.Context) error { _, err := c.GetSearch(ctx, "abc"); return err },
		"DeleteSearch": func(c *Client, ctx context.Context) error { _, err := c.DeleteSearch(ctx, "abc"); return err },
		"PerformSearch": func(c *Client, ctx context.Context) error {
			_, err := c.PerformSearch(ctx, []string{"a"}, nil)
			return err
		},
		"StartSearch": func(c *Client, ctx context.Context) error {
			_, err := c.StartSearch(ctx, []string{"a"}, nil)
			return err
		},
		"WaitForSearch": func(c *Client, ctx context.Context) error {
			_, err := c.WaitForSearch(ctx, "abc")
			return err
		},
		"IterateSearches": func(c *Client, ctx context.Context) error {
			for _, err := range c.IterateSearches(ctx, 0, 0) {
				return err
			}
			return nil
		},
	}
	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				stack := &fakeStack{}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				err := call(newUnitClient(t, stack), ctx)
				if !errors.Is(err, context.Canceled) || len(stack.seen()) != 0 || strings.Contains(err.Error(), "last attempt") {
					t.Errorf("err = %v, %d requests", err, len(stack.seen()))
				}
			})
		})
	}
}
