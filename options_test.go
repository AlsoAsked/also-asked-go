package alsoasked

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// debugLogger returns a [slog.Logger] that writes debug records to buffer.
func debugLogger(buffer *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewTextHandler(buffer, &slog.HandlerOptions{Level: slog.LevelDebug}))
}

// TestLoggerReportsAttemptsRetriesAndResponses checks that the logger receives
// debug-level diagnostics and never the API key, request body or response body.
func TestLoggerReportsAttemptsRetriesAndResponses(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`),
			jsonReply(http.StatusOK, accountBody),
		}}
		var buffer bytes.Buffer
		client := newUnitClient(t, stack, WithMaxRetries(1), WithLogger(debugLogger(&buffer)))
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		logged := buffer.String()
		if len(stack.seen()) != 2 || logged == "" {
			t.Fatalf("%d requests, log %q", len(stack.seen()), logged)
		}
		mustContain(t, logged, "GET /account", "attempt 1", "503", "retrying", "attempt 2", "200", "level=DEBUG")
		for _, secret := range []string{sandboxKey, "Mantis Toboggan", "mantis@example.com"} {
			if strings.Contains(logged, secret) {
				t.Errorf("log contains %q: %s", secret, logged)
			}
		}
	})
}

// TestLoggerLogsNothingAboveDebug checks that info level suppresses every
// diagnostic.
func TestLoggerLogsNothingAboveDebug(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		var buffer bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buffer, &slog.HandlerOptions{Level: slog.LevelInfo}))
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, accountBody)}}
		client := newUnitClient(t, stack, WithLogger(logger))
		if _, err := client.GetAccount(t.Context()); err != nil {
			t.Fatal(err)
		}
		if buffer.Len() != 0 {
			t.Errorf("logged above debug: %s", buffer.String())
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
		var buffer bytes.Buffer
		client := newUnitClient(t, stack, WithMaxRetries(0), WithLogger(debugLogger(&buffer)))
		if _, err := client.GetAccount(t.Context()); err == nil {
			t.Fatal("the call succeeded")
		}
		logged := buffer.String()
		if !strings.Contains(logged, "dial failed with ") || strings.Contains(logged, sandboxKey) {
			t.Errorf("log = %q", logged)
		}
	})
}

// panicHandler is a [slog.Handler] whose Handle panics, as a broken
// logger does.
type panicHandler struct{}

func (panicHandler) Enabled(context.Context, slog.Level) bool { return true }

func (panicHandler) Handle(context.Context, slog.Record) error { panic("logger handler panic") }

func (h panicHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h panicHandler) WithGroup(string) slog.Handler { return h }

// TestAThrowingLoggerDoesNotLoseTheSearch checks that a logger whose handler
// panics never fails a call or loses a created search or its key.
func TestAThrowingLoggerDoesNotLoseTheSearch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, doneSearchBody)}}
		client := newUnitClient(t, stack, WithMaxRetries(0), WithLogger(slog.New(panicHandler{})))
		search, err := client.PerformSearch(t.Context(), []string{"coffee"}, nil)
		if err != nil || search == nil || search.ID != "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba" {
			t.Fatalf("search = %+v, err = %v", search, err)
		}
		if search.Meta == nil || search.Meta.IdempotencyKey == "" || search.Meta.IdempotencyKey != stack.seen()[0].header.Get("Idempotency-Key") {
			t.Errorf("meta = %+v", search.Meta)
		}
		if len(stack.seen()) != 1 {
			t.Errorf("%d requests", len(stack.seen()))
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
		if len(limits) != 2 || limits[0] != 5*time.Second || limits[1] != 130*time.Second {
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
	waitOptionType := reflect.TypeFor[WaitOption]()
	requestOptionType := reflect.TypeFor[RequestOption]()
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
