package alsoasked

import (
	"errors"
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

const deletedSearchBody = `{"id":"9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba","deleted":true,` +
	`"created_at":"2026-12-01T12:00:00Z","updated_at":"2026-12-01T12:01:00Z"}`

// TestBodyRayIDsAreRecordedForEveryAttempt checks that a Cloudflare body's
// ray_id is kept for each attempt, including redirects, in order.
func TestBodyRayIDsAreRecordedForEveryAttempt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusBadGateway, `{"status":502,"error_code":502,"ray_id":"body-a"}`),
			jsonReply(http.StatusBadGateway, `{"status":502,"error_code":502,"ray_id":"body-b"}`),
		}}
		_, err := newUnitClient(t, stack, WithMaxRetries(1)).GetAccount(t.Context())
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || apiErr.RayID != "body-b" || len(apiErr.RayIDs) != 2 ||
			apiErr.RayIDs[0] != "body-a" || apiErr.RayIDs[1] != "body-b" || apiErr.Attempts != 2 {
			t.Fatalf("err = %+v", err)
		}
		mustContain(t, err.Error(), "No request ID; Ray ID body-b")

		stack = &fakeStack{script: []reply0{
			jsonReply(http.StatusServiceUnavailable, `{"status":503,"error_code":503}`, "CF-Ray", "header-a"),
			jsonReply(http.StatusServiceUnavailable, `{"status":503,"error_code":503,"ray_id":"body-b"}`),
		}}
		_, err = newUnitClient(t, stack, WithMaxRetries(1)).GetAccount(t.Context())
		apiErr, ok = errors.AsType[*APIError](err)
		if !ok || apiErr.RayID != "body-b" || len(apiErr.RayIDs) != 2 ||
			apiErr.RayIDs[0] != "header-a" || apiErr.RayIDs[1] != "body-b" {
			t.Fatalf("mixed err = %+v", err)
		}

		stack = &fakeStack{script: []reply0{{
			status: http.StatusFound,
			header: http.Header{
				"Location":     {"https://elsewhere.example/v1.1/account"},
				"Content-Type": {"application/json"},
			},
			body: `{"status":302,"ray_id":"redirect-ray"}`,
		}}}
		_, err = newUnitClient(t, stack).GetAccount(t.Context())
		unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
		if !ok || unexpected.RayID != "redirect-ray" || len(unexpected.RayIDs) != 1 ||
			unexpected.RayIDs[0] != "redirect-ray" {
			t.Fatalf("redirect err = %+v", err)
		}
		mustContain(t, err.Error(), "No request ID; Ray ID redirect-ray")

		for _, ray := range []string{
			`""`, `"a,b"`, `false`, `1.5`, `1`, `1.0`, `1e3`, `12345`, `12345678901234567890`,
		} {
			stack = &fakeStack{script: []reply0{
				jsonReply(http.StatusBadGateway, `{"status":502,"error_code":502,"ray_id":`+ray+`}`),
			}}
			_, err = newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
			apiErr, ok = errors.AsType[*APIError](err)
			if !ok || apiErr.RayID != "" || len(apiErr.RayIDs) != 0 {
				t.Fatalf("ray_id %s: err = %+v", ray, err)
			}
		}
	})
}

// TestCloudflareBodiesGiveTheirOwnMessages checks that the RFC 9457 bodies
// Cloudflare sends give a message of their own, with the wait of a 1015.
func TestCloudflareBodiesGiveTheirOwnMessages(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		limited := jsonReply(http.StatusTooManyRequests, `{"status":429,"error_code":1015,"title":"Rate limited"}`,
			"Retry-After", "90", "CF-Ray", "8f01-LHR")
		stack := &fakeStack{script: []reply0{limited}}
		_, err := newUnitClient(t, stack, WithMaxRetryWait(time.Second)).GetAccount(t.Context())
		mustContain(t, err.Error(), "Cloudflare returned error 1015 (429). Ray ID 8f01-LHR. Retry after 90 seconds.",
			"No request ID; Ray ID 8f01-LHR, last response at 2000-01-01T00:00:00Z, GET /account.")
		if _, ok := errors.AsType[*APIError](err); !ok || !errors.Is(err, ErrRateLimit) {
			t.Errorf("err = %v", err)
		}

		stack = &fakeStack{script: []reply0{jsonReply(http.StatusBadGateway, `{"status":502,"ray_id":"abc123"}`)}}
		_, err = newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || apiErr.RayID != "abc123" || apiErr.Type != "" || apiErr.ContentType != "application/json" {
			t.Errorf("err = %+v", err)
		}
		mustContain(t, err.Error(), "Cloudflare returned error unknown (502). Ray ID abc123.")
	})
}

// TestUntypedResponsesGiveTheContractMessages checks the message of each
// untyped response shape.
func TestUntypedResponsesGiveTheContractMessages(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		cases := map[string]struct {
			reply reply0
			want  string
		}{
			"Laravel":       {jsonReply(http.StatusInternalServerError, `{"message":"Server Error"}`), "Server Error"},
			"unknown type":  {jsonReply(http.StatusBadRequest, `{"status":"brand_new","message":"New."}`), "New."},
			"404":           {reply0{status: http.StatusNotFound, header: http.Header{"Content-Type": {"text/html"}}}, "didn't send this 404 response"},
			"405":           {reply0{status: http.StatusMethodNotAllowed}, "didn't send this 405 response. Check the base URL and the HTTP method."},
			"403 typeless":  {reply0{status: http.StatusForbidden}, "blocked before it reached the AlsoAsked API (403, no content type)"},
			"403 with type": {reply0{status: http.StatusForbidden, header: http.Header{"Content-Type": {"text/html"}}}, "(403, text/html)"},
			"empty":         {reply0{status: http.StatusBadRequest}, "The AlsoAsked API returned 400 with an empty body."},
			"html":          {reply0{status: http.StatusConflict, header: http.Header{"Content-Type": {"text/html"}}, body: "<p>"}, "returned 409 with a text/html body."},
			"typed 429":     {jsonReply(http.StatusTooManyRequests, `{"status":"rate_limit_exceeded","message":"Slow."}`), "Slow. The response had no Retry-After; wait before retrying."},
		}
		for name, tc := range cases {
			stack := &fakeStack{script: []reply0{tc.reply}}
			_, err := newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
			if err == nil {
				t.Errorf("%s: no error", name)
				continue
			}
			mustContain(t, err.Error(), tc.want, "No ")
		}
		method := jsonReply(http.StatusMethodNotAllowed, `{"status":"method_not_allowed","message":"No."}`, "Allow", "GET, POST")
		_, err := newUnitClient(t, &fakeStack{script: []reply0{method}}).GetAccount(t.Context())
		if apiErr, ok := errors.AsType[*APIError](err); !ok || apiErr.Allow != "GET, POST" || !errors.Is(err, ErrMethodNotAllowed) {
			t.Errorf("err = %+v", err)
		}
	})
}

// TestTheTypedErrorsOfEveryStatusRetryAsTheContractSays checks which typed
// responses are marked retryable and that the retry loop actually retries the
// retryable one and stops at the others.
func TestTheTypedErrorsOfEveryStatusRetryAsTheContractSays(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		cases := []struct {
			status    int
			kind      string
			sentinel  error
			retryable bool
		}{
			{401, "missing_api_key", ErrAuthentication, false},
			{401, "api_access_disabled", ErrAuthentication, false},
			{403, "invalid_api_key", ErrAuthentication, false},
			{402, "insufficient_plan", ErrInsufficientPlan, false},
			{402, "insufficient_credits", ErrInsufficientCredits, false},
			{400, "invalid_body", ErrBadRequest, false},
			{404, "not_found", ErrNotFound, false},
			{404, "unknown_endpoint", ErrUnknownEndpoint, false},
			{422, "idempotency_key_mismatch", ErrIdempotencyKeyMismatch, false},
			{500, "internal_server", ErrServer, true},
		}
		for _, tc := range cases {
			reply := jsonReply(tc.status, `{"status":"`+tc.kind+`","message":"M."}`)
			script := []reply0{reply}
			attempts := 1
			if tc.retryable {
				script = []reply0{reply, reply}
				attempts = 2
			}
			stack := &fakeStack{script: script}
			_, err := newUnitClient(t, stack, WithMaxRetries(attempts-1)).GetAccount(t.Context())
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || !errors.Is(err, tc.sentinel) || apiErr.Retryable != tc.retryable || apiErr.Type != tc.kind ||
				apiErr.Attempts != attempts || len(stack.seen()) != attempts {
				t.Errorf("%s: err = %+v, %d requests, want %d attempts", tc.kind, err, len(stack.seen()), attempts)
			}
		}
	})
}

// TestWebhookErrorsHaveMessages checks that every webhook error explains
// itself, and that the time-limit cause says it is one.
func TestWebhookErrorsHaveMessages(t *testing.T) {
	t.Parallel()
	for _, reason := range []WebhookVerificationReason{
		WebhookVerificationReasonMissingHeader, WebhookVerificationReasonInvalidTimestamp,
		WebhookVerificationReasonInvalidSignatureFormat, WebhookVerificationReasonSignatureMismatch,
		WebhookVerificationReasonTimestampOutsideTolerance,
	} {
		if message := (&WebhookVerificationError{Reason: reason}).Error(); len(message) < 20 {
			t.Errorf("%s: %q", reason, message)
		}
	}
	mustContain(t, (&WebhookBodyTooLargeError{MaxBodyBytes: 1024}).Error(), "1024 bytes", "WithMaxBodyBytes")
	mustContain(t, (&WebhookMalformedBodyError{}).Error(), "authentic")
	if !errHeadersTimeout.Timeout() || errHeadersTimeout.Error() == "" {
		t.Error("the time-limit cause is wrong")
	}
}

// TestAReplayedPostKeepsItsMetaThroughThePolls checks that a search the key
// replayed reports Replayed and the key on the complete search the polls read.
func TestAReplayedPostKeepsItsMetaThroughThePolls(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, runningSearchBody, "Idempotent-Replayed", "true"),
			jsonReply(http.StatusOK, doneSearchBody),
		}}
		search, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"a", "b"}, &SearchOptions{IdempotencyKey: "k-9"})
		if err != nil || !search.Meta.Replayed || search.Meta.IdempotencyKey != "k-9" {
			t.Errorf("meta = %+v, err = %v", search.Meta, err)
		}
	})
}

// TestADeletedReplayEndsPerformSearchAndIsReturnedByStartSearch checks the
// stop rules on the POST's own 200.
func TestADeletedReplayEndsPerformSearchAndIsReturnedByStartSearch(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, deletedSearchBody)}}
		_, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"a"}, nil)
		deleted, ok := errors.AsType[*SearchDeletedError](err)
		if !ok || deleted.SearchID != "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba" {
			t.Fatalf("err = %v", err)
		}
		mustContain(t, err.Error(), "Perform a new search with a new IdempotencyKey.")

		stack = &fakeStack{script: []reply0{jsonReply(http.StatusOK, deletedSearchBody)}}
		search, err := newUnitClient(t, stack).StartSearch(t.Context(), []string{"a"}, nil)
		if err != nil || !search.IsDeleted() {
			t.Errorf("search = %+v, err = %v", search, err)
		}
	})
}

// TestAPollRateLimitIsWaitedOutAndDoesNotCountAsARetry checks that a 429 in a
// poll waits for its whole Retry-After, whatever the retry wait and retries.
func TestAPollRateLimitIsWaitedOutAndDoesNotCountAsARetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		limited := jsonReply(http.StatusTooManyRequests, `{}`, "Retry-After", "120")
		stack := &fakeStack{script: []reply0{limited, limited, limited, jsonReply(http.StatusOK, doneSearchBody)}}
		start := time.Now()
		client := newUnitClient(t, stack, WithMaxRetries(0))
		if _, err := client.WaitForSearch(t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"); err != nil {
			t.Fatal(err)
		}
		if got := time.Since(start); got != 360*time.Second || len(stack.seen()) != 4 {
			t.Errorf("elapsed %v, %d requests", got, len(stack.seen()))
		}
	})
}

// TestADeadlineEndsAPollRateLimitSleepWithTheSearchID checks that the wait
// timeout cuts a poll's 429 sleep and reports the search.
func TestADeadlineEndsAPollRateLimitSleepWithTheSearchID(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		limited := jsonReply(http.StatusTooManyRequests, `{}`, "Retry-After", "600")
		stack := &fakeStack{script: []reply0{limited}}
		start := time.Now()
		_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "abc", WithWaitTimeout(30*time.Second))
		timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
		if !ok || timedOut.SearchID != "abc" || time.Since(start) != 30*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}
