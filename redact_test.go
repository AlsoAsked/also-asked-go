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
// form, still holds the API key.
func assertNoKey(t *testing.T, err error) {
	t.Helper()
	const key = sandboxKey
	for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		if text := fmt.Sprintf(form, err); strings.Contains(text, key) {
			t.Errorf("the error form %s leaks the key: %s", form, text)
		}
	}
	if encoded, marshalErr := json.Marshal(err); marshalErr == nil && strings.Contains(string(encoded), key) {
		t.Errorf("the error's JSON leaks the key: %s", encoded)
	}
}

// TestServerEchoedAPIKeyIsRedactedInErrors checks that server-controlled error
// text, headers and bodies echoing the API key are scrubbed to [redacted].
//
//nolint:gocognit // one branch per echoed field
func TestServerEchoedAPIKeyIsRedactedInErrors(t *testing.T) {
	t.Parallel()
	const key = sandboxKey
	t.Run("validation field errors", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"status":"validation","message":"bad key ` + key + `","errors":[` +
				`{"field":"terms.` + key + `","message":"echo ` + key + `"}]}`
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusUnprocessableEntity, body,
				"X-Request-Id", "req_"+key, "CF-Ray", "ray_"+key)}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			assertNoKey(t, err)
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || len(apiErr.FieldErrors) != 1 || apiErr.FieldErrors[0].Field == nil {
				t.Fatalf("err = %+v", err)
			}
			if strings.Contains(*apiErr.FieldErrors[0].Field, key) || strings.Contains(apiErr.FieldErrors[0].Message, key) ||
				!strings.Contains(apiErr.FieldErrors[0].Message, redactedSecret) ||
				strings.Contains(apiErr.RequestID, key) || strings.Contains(apiErr.RayID, key) ||
				strings.Contains(strings.Join(apiErr.RequestIDs, ","), key) ||
				strings.Contains(strings.Join(apiErr.RayIDs, ","), key) ||
				!strings.Contains(strings.Join(apiErr.RequestIDs, ","), redactedSecret) {
				t.Errorf("apiErr = %+v", apiErr)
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
			assertNoKey(t, err)
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || strings.Contains(apiErr.Allow, key) || !strings.Contains(apiErr.Allow, redactedSecret) {
				t.Errorf("err = %+v", err)
			}
		})
	})
	t.Run("error type and untyped body excerpt", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusBadRequest,
				`{"status":"odd-`+key+`","message":"echo `+key+`"}`)}}
			_, err := newUnitClient(t, stack).GetAccount(t.Context())
			assertNoKey(t, err)
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || strings.Contains(apiErr.Type, key) || !strings.Contains(apiErr.Type, redactedSecret) {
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
			assertNoKey(t, err)
			apiErr, ok := errors.AsType[*APIError](err)
			if !ok || strings.Contains(apiErr.BodyExcerpt, key) || strings.Contains(apiErr.ContentType, key) ||
				!strings.Contains(apiErr.BodyExcerpt, redactedSecret) ||
				!strings.Contains(apiErr.ContentType, redactedSecret) {
				t.Errorf("apiErr = %+v", apiErr)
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
			assertNoKey(t, err)
			unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
			if !ok || strings.Contains(unexpected.Location, key) || strings.Contains(unexpected.BodyExcerpt, key) ||
				strings.Contains(unexpected.ContentType, key) ||
				!strings.Contains(unexpected.Location, redactedSecret) ||
				!strings.Contains(unexpected.BodyExcerpt, redactedSecret) {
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
			assertNoKey(t, err)
			unknown, ok := errors.AsType[*SearchOutcomeUnknownError](err)
			if !ok || unknown.Cause == nil {
				t.Fatalf("err = %+v", err)
			}
			assertNoKey(t, unknown.Cause)
			if !strings.Contains(unknown.Cause.Error(), redactedSecret) {
				t.Errorf("cause = %v", unknown.Cause)
			}
		})
	})
	t.Run("wait timeout last search", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			body := `{"id":"abc","status":"running","queries":[{"term":"` + key + `","results":[` +
				`{"question":"` + key + `","answer_href":"https://example.test/` + key + `"}]}]}`
			stack := &fakeStack{script: []reply0{jsonReply(http.StatusOK, body)}}
			_, err := newUnitClient(t, stack).WaitForSearch(t.Context(), "abc", WithWaitTimeout(0))
			assertNoKey(t, err)
			timedOut, ok := errors.AsType[*SearchWaitTimeoutError](err)
			if !ok || timedOut.LastSearch == nil || len(timedOut.LastSearch.Queries) != 1 {
				t.Fatalf("err = %+v", err)
			}
			question := timedOut.LastSearch.Queries[0]
			if strings.Contains(question.Term, key) || len(question.Results) != 1 || strings.Contains(question.Results[0].Question, key) ||
				question.Results[0].AnswerHref == nil || strings.Contains(*question.Results[0].AnswerHref, key) ||
				!strings.Contains(question.Term, redactedSecret) {
				t.Errorf("lastSearch = %+v", timedOut.LastSearch)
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
			assertNoKey(t, err)
			unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
			if !ok || strings.Contains(unexpected.BodyExcerpt, key) ||
				!strings.Contains(unexpected.BodyExcerpt, redactedSecret) {
				t.Errorf("err = %+v", err)
			}
		})
	})
}

// TestRedactionHelpers checks the helpers that redact error-facing values.
func TestRedactionHelpers(t *testing.T) {
	t.Parallel()
	const key = "aa-live-secret-key"
	if got := redactSecret("nothing", ""); got != "nothing" {
		t.Errorf("empty secret changed %q", got)
	}
	values := redactStrings([]string{"a " + key, ""}, key)
	if values[0] != "a "+redactedSecret || values[1] != "" {
		t.Errorf("redactStrings = %v", values)
	}
	if empty := redactStrings(nil, key); empty != nil {
		t.Errorf("nil list became %#v", empty)
	}
	field := "terms." + key
	fields := redactFieldErrors([]FieldError{{Field: &field, Message: "bad " + key}, {Message: "plain"}}, key)
	if fields[0].Field == nil || *fields[0].Field != "terms."+redactedSecret ||
		fields[0].Message != "bad "+redactedSecret || fields[1].Field != nil || fields[1].Message != "plain" {
		t.Errorf("redactFieldErrors = %+v", fields)
	}
	text := key
	language := Language("en")
	region := Region(key)
	status := SearchStatus(key)
	href := "https://example.test/" + key
	search := &Search{
		ID: key, Language: &language, Region: &region, Status: &status,
		Queries: []Query{{
			Term: key, Status: QueryStatus(key),
			Results: []Result{{
				Question: key, AnswerExcerpt: &text, AnswerHref: &href, AnswerPageTitle: &text,
				AiOverviewHrefs: []string{key}, AiOverviewPageTitles: []string{key},
				Results: []Result{{Question: key}},
			}},
		}},
		Meta: &ResponseMeta{RequestID: key, RayID: key},
	}
	redacted := redactSearch(search, key)
	if redacted == search || strings.Contains(redacted.ID, key) || redacted.Language == nil ||
		strings.Contains(string(*redacted.Language), key) || redacted.Region == nil ||
		strings.Contains(string(*redacted.Region), key) || redacted.Status == nil ||
		strings.Contains(string(*redacted.Status), key) || redacted.Meta == nil ||
		strings.Contains(redacted.Meta.RequestID, key) || strings.Contains(redacted.Meta.RayID, key) {
		t.Errorf("redacted search = %+v", redacted)
	}
	result := redacted.Queries[0].Results[0]
	if strings.Contains(redacted.Queries[0].Term, key) || result.AnswerExcerpt == nil ||
		result.AnswerHref == nil || result.AnswerPageTitle == nil ||
		strings.Contains(*result.AnswerExcerpt, key) || strings.Contains(*result.AnswerHref, key) ||
		strings.Contains(*result.AnswerPageTitle, key) || len(result.AiOverviewHrefs) != 1 ||
		strings.Contains(result.AiOverviewHrefs[0], key) || len(result.Results) != 1 {
		t.Errorf("redacted result = %+v", result)
	}
	if redactSearch(nil, key) != nil {
		t.Error("nil search wasn't nil")
	}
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
