package alsoasked_test

import (
	"net/http"
	"path/filepath"
	"testing"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// TestRunnerCheckerVectors feeds the contract's checker vectors to the
// runner's own matcher: each one that must fail has to fail and each that
// must pass has to pass (CONTRACT.md, "Runners").
func TestRunnerCheckerVectors(t *testing.T) {
	t.Parallel()
	fixturesAvailable(t)
	raw, err := readJSONFile(filepath.Join(conformanceDir, "scenarios", "checker-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	vectors := asList(asObject(raw)["vectors"])
	if len(vectors) == 0 {
		t.Fatal("the checker vectors file lists no vector")
	}
	for _, item := range vectors {
		vector := asObject(item)
		t.Run(asString(vector["id"]), func(t *testing.T) {
			t.Parallel()
			problem := vectorFailure(vector)
			if mustFail := asBool(vector["mustFail"]); (problem != "") != mustFail {
				t.Errorf("mustFail is %v, the matcher said %q", mustFail, problem)
			}
		})
	}
}

// TestRunnerMatcherTreatsAbsentAsMissingOrNull proves the placeholder rules
// of the partial match at every depth.
func TestRunnerMatcherTreatsAbsentAsMissingOrNull(t *testing.T) {
	t.Parallel()
	expected := jsonObject{"a": "$absent", "b": jsonObject{"c": "$absent", "d": 1}}
	cases := []struct {
		name   string
		actual any
		want   bool
	}{
		{"missing keys", jsonObject{"b": jsonObject{"d": 1}}, true},
		{"nulls", jsonObject{"a": nil, "b": jsonObject{"c": nil, "d": 1}}, true},
		{"a value at the top", jsonObject{"a": 0, "b": jsonObject{"d": 1}}, false},
		{"a value below", jsonObject{"b": jsonObject{"c": "x", "d": 1}}, false},
		{"a missing expected key", jsonObject{"b": jsonObject{"e": 2}}, false},
	}
	for _, test := range cases {
		if got := matches(test.actual, expected); got != test.want {
			t.Errorf("%s: matches = %v", test.name, got)
		}
	}
	if problems := mismatches(jsonObject{}, jsonObject{"x": 1}, "value"); len(problems) != 1 {
		t.Errorf("a missing key gives %v", problems)
	}
	if !matches([]any{1, "a"}, []any{1, "$any"}) || matches([]any{1}, []any{1, 2}) {
		t.Error("lists must match element by element and by length")
	}
	if matches(true, 1) || matches(1, true) {
		t.Error("a boolean is never a number")
	}
}

// TestRunnerErrorClassNamesTheSentinel proves the class of an *APIError: the
// contract class of the one sentinel it matches, else ApiError.
func TestRunnerErrorClassNamesTheSentinel(t *testing.T) {
	t.Parallel()
	cases := map[string]*alsoasked.APIError{
		"RateLimitError":  {StatusCode: http.StatusTooManyRequests, Type: "rate_limit_exceeded"},
		"NotFoundError":   {StatusCode: http.StatusNotFound, Type: "not_found"},
		"ServerError":     {StatusCode: http.StatusInternalServerError, Type: "internal_server"},
		"ApiError":        {StatusCode: http.StatusBadGateway},
		"ValidationError": {StatusCode: http.StatusUnprocessableEntity, Type: "validation"},
	}
	for want, err := range cases {
		if got := errorClass(err); got != want {
			t.Errorf("errorClass(%+v) = %s, want %s", err, got, want)
		}
	}
	if got := errorClass(&alsoasked.APITimeoutError{}); got != "ApiTimeoutError" {
		t.Errorf("errorClass(timeout) = %s", got)
	}
	if got := errorClass(&alsoasked.WebhookVerificationError{}); got != "WebhookVerificationError" {
		t.Errorf("errorClass(webhook) = %s", got)
	}
}

// TestRunnerRepeatedSentences proves the check for a sentence said twice.
func TestRunnerRepeatedSentences(t *testing.T) {
	t.Parallel()
	if got := repeatedSentences("Rate limited. Retry after 3 seconds. Request IDs: a."); len(got) != 0 {
		t.Errorf("no repeat, got %v", got)
	}
	if got := repeatedSentences("Request IDs: a. Request IDs: a."); len(got) != 1 {
		t.Errorf("one repeat, got %v", got)
	}
}
