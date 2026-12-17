package alsoasked

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

// assertNoKey fails when err, in its message, fields or any string/debug/JSON
// form, or in its cause chain, still holds the API key.
func assertNoKey(t *testing.T, err error) {
	t.Helper()
	const key = sandboxKey
	for current := err; current != nil; current = errors.Unwrap(current) {
		for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			if text := fmt.Sprintf(form, current); strings.Contains(text, key) {
				t.Errorf("the error form %s leaks the key: %s", form, text)
			}
		}
		if encoded, marshalErr := json.Marshal(current); marshalErr == nil && strings.Contains(string(encoded), key) {
			t.Errorf("the error's JSON leaks the key: %s", encoded)
		}
	}
}

// TestServerTextIsReturnedAsReceived checks that server-supplied response text
// and headers aren't rewritten or redacted.
//
//nolint:gocognit // one branch per server-text field
func TestServerTextIsReturnedAsReceived(t *testing.T) {
	t.Parallel()
	const key = sandboxKey
	t.Run("validation field errors and headers", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"status":"validation","message":"bad key ` + key + `","errors":[` +
				`{"field":"terms.` + key + `","message":"echo ` + key + `"}]}`
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusUnprocessableEntity, body,
				"X-Request-Id", "req_"+key, "CF-Ray", "ray_"+key)}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || len(apiErr.FieldErrors) != 1 || apiErr.FieldErrors[0].Field == nil {
				t.Fatalf("err = %+v", err)
			}
			if apiErr.Type != "validation" || apiErr.RequestID != "req_"+key || apiErr.RayID != "ray_"+key ||
				len(apiErr.RequestIDs) != 1 || apiErr.RequestIDs[0] != "req_"+key ||
				len(apiErr.RayIDs) != 1 || apiErr.RayIDs[0] != "ray_"+key ||
				!strings.Contains(*apiErr.FieldErrors[0].Field, key) ||
				!strings.Contains(apiErr.FieldErrors[0].Message, key) ||
				!strings.Contains(err.Error(), key) ||
				strings.Contains(err.Error(), redactedSecret) {
				t.Errorf("apiErr = %+v, message = %q", apiErr, err.Error())
			}
		})
	})
	t.Run("method not allowed header", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"status":"method_not_allowed","message":"echo ` + key + `"}`
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusMethodNotAllowed, body,
				"Allow", "GET, "+key)}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || apiErr.Allow != "GET, "+key || !strings.Contains(err.Error(), key) {
				t.Errorf("err = %+v", err)
			}
		})
	})
	t.Run("untyped body and content type", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"message":"echo ` + key + `"}`
			stack := &fakeStack{script: []reply0{{
				status: http.StatusNotFound,
				header: http.Header{"Content-Type": {"application/json; note=" + key}},
				body:   body,
			}}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || apiErr.BodyExcerpt != body || apiErr.ContentType != "application/json; note="+key ||
				!strings.Contains(err.Error(), key) {
				t.Errorf("apiErr = %+v, message = %q", apiErr, err.Error())
			}
		})
	})
	t.Run("redirect location and body", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			location := "https://elsewhere.example/" + key
			stack := &fakeStack{script: []reply0{{
				status: http.StatusFound,
				header: http.Header{"Location": {location}, "Content-Type": {"text/html; note=" + key}},
				body:   "moved to " + location,
			}}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
			if !ok || unexpected.Location != location || unexpected.BodyExcerpt != "moved to "+location ||
				unexpected.ContentType != "text/html; note="+key || !strings.Contains(err.Error(), key) {
				t.Errorf("err = %+v", err)
			}
		})
	})
	t.Run("outcome unknown cause", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"status":"odd-` + key + `","message":"echo ` + key + `"}`
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusInternalServerError, body)}}
			_, err := newUnitClient(t, stack, WithMaxRetries(0)).StartSearch(t.Context(), []string{"coffee"}, nil)
			unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
			if !ok || unknown.Cause == nil || !strings.Contains(unknown.Cause.Error(), key) {
				t.Fatalf("err = %+v", err)
			}
			apiErr, ok := errors.AsType[*APIError](unknown.Cause)
			if !ok || apiErr.Type != "odd-"+key || !strings.Contains(apiErr.Error(), key) {
				t.Errorf("cause = %+v", unknown.Cause)
			}
		})
	})
	t.Run("wait timeout last search", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"id":"abc","status":"running","queries":[{"term":"` + key + `","results":[` +
				`{"question":"` + key + `","answer_href":"https://example.test/` + key + `"}]}]}`
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, body,
				"X-Request-Id", "req_"+key, "CF-Ray", "ray_"+key)}}
			_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "abc", WithWaitTimeout(0))
			timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
			if !ok || timedOut.LastSearch == nil || len(timedOut.LastSearch.Queries) != 1 {
				t.Fatalf("err = %+v", err)
			}
			question := timedOut.LastSearch.Queries[0]
			if question.Term != key || len(question.Results) != 1 || question.Results[0].Question != key ||
				question.Results[0].AnswerHref == nil || *question.Results[0].AnswerHref != "https://example.test/"+key ||
				timedOut.LastSearch.Meta == nil ||
				timedOut.LastSearch.Meta.RequestID != "req_"+key ||
				timedOut.LastSearch.Meta.RayID != "ray_"+key ||
				!strings.Contains(err.Error(), key) {
				t.Errorf("lastSearch = %+v, meta = %+v", timedOut.LastSearch, timedOut.LastSearch.Meta)
			}
		})
	})
	t.Run("undecodable body and encoding", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, "not json "+key,
				"Content-Encoding", "br-"+key)}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
			if !ok || unexpected.BodyExcerpt != "not json "+key ||
				!strings.Contains(unexpected.Error(), key) {
				t.Errorf("err = %+v", unexpected)
			}
		})
	})
}

// TestSDKGeneratedErrorsOmitTheKey checks that SDK-generated forms don't leak
// the API key when the server doesn't echo it.
func TestSDKGeneratedErrorsOmitTheKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{jsonReply(http.StatusForbidden,
			`{"status":"invalid_api_key","message":"Invalid API key."}`)}}
		_, err := newUnitClient(t, stack).GetAccount(t.Context())
		assertNoKey(t, err)
	})
}

// TestTransportCauseScrubsTheAPIKey checks that a transport error carrying the
// key is scrubbed while [errors.Is] still matches its cause.
func TestTransportCauseScrubsTheAPIKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		const key = sandboxKey
		sentinel := errors.New("connection reset")
		cause := fmt.Errorf("transport failed for key %s: %w", key, sentinel)
		stack := &fakeStack{script: []reply0{{err: cause}}}
		_, err := newUnitClient(t, stack, WithMaxRetries(0)).GetAccount(t.Context())
		assertNoKey(t, err)
		if !errors.Is(err, sentinel) {
			t.Errorf("err = %v doesn't match the transport cause", err)
		}
	})
}

// TestShortAPIKeyDoesNotRewriteSuccessfulResponses checks that a short custom
// key such as "1" or "a" never rewrites a successful body or its metadata.
//
//nolint:gocognit // one branch per short key
func TestShortAPIKeyDoesNotRewriteSuccessfulResponses(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"1", "a"} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				t.Helper()
				requestID := "req_" + key
				stack := &fakeStack{script: []reply0{
					jsonReply(http.StatusOK, accountBody, "X-Request-Id", requestID,
						"CF-Ray", "8f"+key+"-LHR", "X-AlsoAsked-Credits", "11",
						"X-RateLimit-Limit", "100", "X-RateLimit-Remaining", "99", "X-RateLimit-Reset", "1796126700"),
					jsonReply(http.StatusOK, doneSearchBody, "X-Request-Id", requestID),
				}}
				client, err := NewClient(key, WithBaseURL(baseForURL),
					WithHTTPClient(&http.Client{Transport: stack}), withSeams(zeroJitter()))
				if err != nil {
					t.Fatal(err)
				}
				account, err := client.GetAccount(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				if account.ID != "6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb" || account.Name != "Mantis Toboggan" ||
					account.Email != "mantis@example.com" || account.PlanCredits != 100 ||
					account.PayAsYouGoCredits != 10 ||
					account.Meta == nil || account.Meta.RequestID != requestID ||
					account.Meta.RayID != "8f"+key+"-LHR" || account.Meta.Credits == nil ||
					*account.Meta.Credits != 11 || account.Meta.RateLimit == nil ||
					account.Meta.RateLimit.Limit != 100 || account.Meta.RateLimit.Remaining != 99 {
					t.Errorf("account = %+v, meta = %+v", account, account.Meta)
				}
				search, err := client.GetSearch(t.Context(), "abc123")
				if err != nil {
					t.Fatal(err)
				}
				if search.ID != "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba" || search.Depth == nil || *search.Depth != 2 ||
					len(search.Queries) != 1 || search.Queries[0].Term != "coffee" ||
					len(search.Queries[0].Results) != 1 || search.Queries[0].Results[0].Question != "Why?" ||
					search.Queries[0].Results[0].Position[0] != 1 ||
					search.Meta == nil || search.Meta.RequestID != requestID {
					t.Errorf("search = %+v, meta = %+v", search, search.Meta)
				}
			})
		})
	}
}
