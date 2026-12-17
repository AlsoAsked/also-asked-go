package alsoasked

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestLoggerReportsAttemptsRetriesAndResponses checks that the logger receives
// human-readable diagnostics and never the API key.
func TestLoggerReportsAttemptsRetriesAndResponses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`),
			jsonReply(http.StatusOK, accountBody),
		}}
		var lines []string
		client := newUnitClient(t, stack, WithMaxRetries(1), WithLogger(func(line string) {
			lines = append(lines, line)
		}))
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(stack.seen()) != 2 || len(lines) == 0 {
			t.Fatalf("%d requests, %d log lines", len(stack.seen()), len(lines))
		}
		mustContain(t, strings.Join(lines, "\n"), "GET /account", "attempt 1", "503", "retrying", "attempt 2", "200")
		for _, line := range lines {
			if strings.Contains(line, sandboxKey) {
				t.Errorf("a log line contains the API key: %q", line)
			}
		}
	})
}

// TestLoggerRedactsTheAPIKeyFromATransportError checks that an error the
// logger reports is redacted too.
func TestLoggerRedactsTheAPIKeyFromATransportError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{{err: errors.New("dial failed with " + sandboxKey)}}}
		var lines []string
		client := newUnitClient(t, stack, WithMaxRetries(0), WithLogger(func(line string) {
			lines = append(lines, line)
		}))
		if _, err := client.GetAccount(t.Context()); err == nil {
			t.Fatal("the call succeeded")
		}
		joined := strings.Join(lines, "\n")
		if !strings.Contains(joined, "dial failed with ") || strings.Contains(joined, sandboxKey) {
			t.Errorf("log lines = %v", lines)
		}
	})
}

// TestCallRequestTimeoutOverridesForOneCall checks that a call option applies
// to its call only and leaves the client's option alone.
func TestCallRequestTimeoutOverridesForOneCall(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, accountBody), jsonReply(http.StatusOK, accountBody),
		}}
		var limits []time.Duration
		s := zeroJitter()
		s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
		client := newUnitClient(t, stack, withSeams(s))
		if _, err := client.GetAccount(t.Context(), WithCallRequestTimeout(5*time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(limits) != 2 || limits[0] != 5*time.Second || limits[1] != 30*time.Second {
			t.Errorf("attempt limits = %v", limits)
		}
	})
}

// TestCallOverridesApplyToRetriesAndPolls checks that the overrides apply to
// every attempt of a search call, retries and polls included.
func TestCallOverridesApplyToRetriesAndPolls(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`),
			jsonReply(http.StatusOK, runningSearchBody),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		var limits []time.Duration
		s := zeroJitter()
		s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
		client := newUnitClient(t, stack, withSeams(s))
		search, err := client.PerformSearch(t.Context(), []string{"coffee"}, nil,
			WithCallRequestTimeout(60*time.Second), WithCallMaxRetries(1))
		if err != nil || !search.IsComplete() {
			t.Fatalf("search = %v, err = %v", search, err)
		}
		seen := stack.seen()
		if len(seen) != 3 || len(limits) != 3 {
			t.Fatalf("%d requests, %d limits", len(seen), len(limits))
		}
		if seen[0].method != http.MethodPost || seen[1].method != http.MethodPost ||
			seen[2].method != http.MethodGet {
			t.Errorf("methods = %s, %s, %s", seen[0].method, seen[1].method, seen[2].method)
		}
		for _, body := range []string{seen[0].body, seen[1].body} {
			if !sameJSON(body, `{"terms":["coffee"],"async":true}`) {
				t.Errorf("POST body = %s", body)
			}
		}
		for _, limit := range limits {
			if limit != 60*time.Second {
				t.Errorf("attempt limits = %v", limits)
				break
			}
		}
	})
}

// TestCallMaxRetriesZeroOverridesTheClient checks that maxRetries 0 turns
// retries off for one call only.
func TestCallMaxRetriesZeroOverridesTheClient(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		serverError := jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`)
		stack := &fakeStack{script: []reply0{serverError, serverError, jsonReply(http.StatusOK, accountBody)}}
		client := newUnitClient(t, stack)
		_, err := client.GetAccount(t.Context(), WithCallMaxRetries(0))
		if _, ok := errors.AsType[*APIError](err); !ok || len(stack.seen()) != 1 {
			t.Fatalf("err = %v, %d requests", err, len(stack.seen()))
		}
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(stack.seen()) != 3 {
			t.Errorf("%d requests", len(stack.seen()))
		}
	})
}

// TestCallMaxRetryWaitZeroOverridesTheClient checks that maxRetryWait 0
// returns the first 429 at once for one call only.
func TestCallMaxRetryWaitZeroOverridesTheClient(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		rateLimited := jsonReply(http.StatusTooManyRequests,
			`{"status":"rate_limit_exceeded","message":"Slow down."}`, "Retry-After", "1")
		stack := &fakeStack{script: []reply0{rateLimited, rateLimited, jsonReply(http.StatusOK, accountBody)}}
		client := newUnitClient(t, stack)
		_, err := client.GetAccount(t.Context(), WithCallMaxRetryWait(0))
		if !errors.Is(err, ErrRateLimit) || len(stack.seen()) != 1 {
			t.Fatalf("err = %v, %d requests", err, len(stack.seen()))
		}
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if len(stack.seen()) != 3 {
			t.Errorf("%d requests", len(stack.seen()))
		}
	})
}

// TestCallOptionsValidateAtCallBoundary checks that invalid call options are
// refused by every method that accepts them, naming the option, before
// anything is sent.
func TestCallOptionsValidateAtCallBoundary(t *testing.T) {
	t.Parallel()
	requestMethods := []struct {
		name string
		call func(context.Context, *Client, ...RequestOption) error
	}{
		{"GetAccount", func(ctx context.Context, c *Client, opts ...RequestOption) error {
			_, err := c.GetAccount(ctx, opts...)
			return err
		}},
		{"ListSearches", func(ctx context.Context, c *Client, opts ...RequestOption) error {
			_, err := c.ListSearches(ctx, 0, 0, opts...)
			return err
		}},
		{"IterateSearches", func(ctx context.Context, c *Client, opts ...RequestOption) error {
			for _, err := range c.IterateSearches(ctx, 0, 0, opts...) {
				return err
			}
			return nil
		}},
		{"GetSearch", func(ctx context.Context, c *Client, opts ...RequestOption) error {
			_, err := c.GetSearch(ctx, "abc", opts...)
			return err
		}},
		{"DeleteSearch", func(ctx context.Context, c *Client, opts ...RequestOption) error {
			_, err := c.DeleteSearch(ctx, "abc", opts...)
			return err
		}},
		{"StartSearch", func(ctx context.Context, c *Client, opts ...RequestOption) error {
			_, err := c.StartSearch(ctx, []string{"coffee"}, nil, opts...)
			return err
		}},
	}
	waitMethods := []struct {
		name string
		call func(context.Context, *Client, ...WaitOption) error
	}{
		{"PerformSearch", func(ctx context.Context, c *Client, opts ...WaitOption) error {
			_, err := c.PerformSearch(ctx, []string{"coffee"}, nil, opts...)
			return err
		}},
		{"WaitForSearch", func(ctx context.Context, c *Client, opts ...WaitOption) error {
			_, err := c.WaitForSearch(ctx, "abc", opts...)
			return err
		}},
	}
	invalidRequest := []struct {
		name string
		arg  string
		opt  RequestOption
	}{
		{"zero request timeout", "WithCallRequestTimeout", WithCallRequestTimeout(0)},
		{"negative request timeout", "WithCallRequestTimeout", WithCallRequestTimeout(-time.Second)},
		{"negative max retries", "WithCallMaxRetries", WithCallMaxRetries(-1)},
		{"negative max retry wait", "WithCallMaxRetryWait", WithCallMaxRetryWait(-time.Second)},
	}
	checkInvalid := func(t *testing.T, err error, stack *fakeStack, argument string) {
		t.Helper()
		invalidErr, ok := errors.AsType[*InvalidArgumentError](err)
		var got string
		if invalidErr != nil {
			got = invalidErr.Argument
		}
		if !ok || got != argument || len(stack.seen()) != 0 {
			t.Errorf("err = %v, argument = %q, %d requests", err, got, len(stack.seen()))
		}
		mustContain(t, err.Error(), argument)
	}
	for _, method := range requestMethods {
		for _, bad := range invalidRequest {
			t.Run(method.name+"/"+bad.name, func(t *testing.T) {
				t.Parallel()
				stack := &fakeStack{}
				checkInvalid(t, method.call(t.Context(), newUnitClient(t, stack), bad.opt), stack, bad.arg)
			})
		}
	}
	for _, method := range waitMethods {
		for _, bad := range invalidRequest {
			t.Run(method.name+"/"+bad.name, func(t *testing.T) {
				t.Parallel()
				stack := &fakeStack{}
				checkInvalid(t, method.call(t.Context(), newUnitClient(t, stack), bad.opt), stack, bad.arg)
			})
		}
		t.Run(method.name+"/negative wait timeout", func(t *testing.T) {
			t.Parallel()
			stack := &fakeStack{}
			checkInvalid(t, method.call(t.Context(), newUnitClient(t, stack), WithWaitTimeout(-time.Second)),
				stack, "WithWaitTimeout")
		})
	}
}

// TestWaitOptionIsDistinctFromRequestOption checks the assignability rules
// that decide which options compile: every RequestOption is accepted by the
// wait calls, and a WaitOption is rejected by every method that takes only
// RequestOption, such as GetAccount.
func TestWaitOptionIsDistinctFromRequestOption(t *testing.T) {
	t.Parallel()
	requestType := reflect.TypeOf(WithCallRequestTimeout(time.Second))
	waitType := reflect.TypeOf(WithWaitTimeout(time.Second))
	waitOptionType := reflect.TypeOf((*WaitOption)(nil)).Elem()
	requestOptionType := reflect.TypeOf(RequestOption{})
	if requestType == waitType || requestOptionType == waitOptionType {
		t.Error("WaitOption is the same type as RequestOption")
	}
	if !requestType.AssignableTo(waitOptionType) {
		t.Error("a RequestOption isn't accepted by the wait calls")
	}
	if waitOptionType.AssignableTo(requestOptionType) || waitType.AssignableTo(requestOptionType) {
		t.Error("a WaitOption would compile on GetAccount and other methods taking RequestOption")
	}
}
