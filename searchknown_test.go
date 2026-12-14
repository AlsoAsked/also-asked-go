package alsoasked

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

const (
	pollFailsAfterPost = `{"id":"9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba","status":"running","queries":[],"deleted":false}`
	searchKnownText    = "Search 9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba was created. To keep waiting for it, call " +
		`WaitForSearch(ctx, "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"); don't perform it again.`
)

// failingPoll returns a script of a running POST whose polls then fail with
// the given replies, enough of them to use up the retries.
func failingPoll(fail ...reply0) []reply0 {
	script := []reply0{jsonReply(http.StatusAccepted, pollFailsAfterPost, "X-Request-Id", "req_post")}
	return append(script, fail...)
}

// TestPerformSearchPollErrorsAreNotRetryableAndSayTheSearchExists checks every
// type of poll failure after the POST: the class is unchanged, Retryable is
// false, and the message holds the sentence before the request-ID sentence.
func TestPerformSearchPollErrorsAreNotRetryableAndSayTheSearchExists(t *testing.T) {
	t.Parallel()
	typed500 := jsonReply(http.StatusInternalServerError, `{"status":"internal_server","message":"Oops."}`,
		"X-Request-Id", "req_poll")
	cases := map[string][]reply0{
		"typed 500s": {typed500, typed500, typed500},
		"untyped 502s": {
			{status: http.StatusBadGateway, header: http.Header{"Content-Type": {"text/html"}}, body: "<html>"},
			{status: http.StatusBadGateway, header: http.Header{"Content-Type": {"text/html"}}, body: "<html>"},
			{status: http.StatusBadGateway, header: http.Header{"Content-Type": {"text/html"}}, body: "<html>"},
		},
		"resets":      {{err: errors.New("connection reset")}, {err: errors.New("connection reset")}, {err: errors.New("connection reset")}},
		"untyped 404": {{status: http.StatusNotFound, header: http.Header{"Content-Type": {"text/html"}}, body: "<html>"}},
		"typed 404":   {jsonReply(http.StatusNotFound, `{"status":"not_found","message":"No such search."}`)},
		"200 no JSON": {jsonReply(http.StatusOK, `not json`)},
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				stack := &fakeStack{script: failingPoll(fail...)}
				_, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"a", "b"}, nil)
				if err == nil {
					t.Fatal("no error")
				}
				// A typed not_found says the search is gone, so it isn't told to wait for it.
				assertSearchKnown(t, err, name != "typed 404")
			})
		})
	}
}

// TestWaitForSearchPollErrorsKeepTheirOwnRetryable checks that the same failing
// polls under WaitForSearch keep the class's Retryable and have no sentence.
func TestWaitForSearchPollErrorsKeepTheirOwnRetryable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		typed500 := jsonReply(http.StatusInternalServerError, `{"status":"internal_server","message":"Oops."}`)
		stack := &fakeStack{script: []reply0{typed500, typed500, typed500}}
		_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba")
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || !apiErr.Retryable || !errors.Is(err, ErrServer) || strings.Contains(err.Error(), "was created") {
			t.Errorf("err = %+v", err)
		}
	})
}

// TestAFailedPostOfPerformSearchKeepsItsRetryable checks that a failed POST of
// PerformSearch, which has no search ID yet, is still retryable.
func TestAFailedPostOfPerformSearchKeepsItsRetryable(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		typed500 := jsonReply(http.StatusInternalServerError, `{"status":"internal_server","message":"Oops."}`)
		stack := &fakeStack{script: []reply0{typed500, typed500, typed500}}
		_, err := newUnitClient(t, stack).PerformSearch(t.Context(), []string{"a", "b"}, nil)
		apiErr, ok := errors.AsType[*APIError](err)
		if !ok || !apiErr.Retryable || apiErr.SearchID != "" || strings.Contains(err.Error(), "was created") {
			t.Errorf("err = %+v", err)
		}
	})
}

// assertSearchKnown checks the Retryable and the message of an error that a
// PerformSearch poll raised.
func assertSearchKnown(t *testing.T, err error, wantSentence bool) {
	t.Helper()
	var retryable bool
	var searchID string
	switch typed := err.(type) { //nolint:errorlint // The error is the call's own, unwrapped.
	case *APIError:
		retryable, searchID = typed.Retryable, typed.SearchID
	case *APITimeoutError:
		retryable, searchID = typed.Retryable, typed.SearchID
	case *APIConnectionError:
		retryable, searchID = typed.Retryable, typed.SearchID
	case *UnexpectedResponseError:
		searchID = typed.SearchID
	default:
		t.Fatalf("err = %T %v", err, err)
	}
	if retryable || searchID != "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba" {
		t.Errorf("retryable = %v, search ID = %q, err = %v", retryable, searchID, err)
	}
	_, rest, found := strings.Cut(err.Error(), searchKnownText)
	if found != wantSentence {
		t.Fatalf("message = %q", err.Error())
	}
	// The request-ID sentence stays last.
	if found && !strings.HasPrefix(rest, " Request IDs: ") && !strings.HasPrefix(rest, " No ") {
		t.Errorf("after the sentence: %q", rest)
	}
}
