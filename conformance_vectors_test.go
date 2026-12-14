package alsoasked

import (
	"net/http"
	"path/filepath"
	"testing"
)

// TestRunnerCheckerVectors feeds the contract's checker vectors to the
// runner's own matcher: each one that must fail has to fail and each that
// must pass has to pass (CONTRACT.md, "Runners").
func TestRunnerCheckerVectors(t *testing.T) {
	t.Parallel()
	cfFixturesAvailable(t)
	raw, err := cfReadJSONFile(filepath.Join(cfConformanceDir, "scenarios", "checker-vectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	vectors := cfAsList(cfAsObject(raw)["vectors"])
	if len(vectors) == 0 {
		t.Fatal("the checker vectors file lists no vector")
	}
	for _, item := range vectors {
		vector := cfAsObject(item)
		t.Run(cfAsString(vector["id"]), func(t *testing.T) {
			t.Parallel()
			problem := cfVectorFailure(vector)
			if mustFail := cfAsBool(vector["mustFail"]); (problem != "") != mustFail {
				t.Errorf("mustFail is %v, the matcher said %q", mustFail, problem)
			}
		})
	}
}

// TestRunnerMatcherTreatsAbsentAsMissingOrNull proves the placeholder rules
// of the partial match at every depth.
func TestRunnerMatcherTreatsAbsentAsMissingOrNull(t *testing.T) {
	t.Parallel()
	expected := cfJSONObject{"a": "$absent", "b": cfJSONObject{"c": "$absent", "d": 1}}
	cases := []struct {
		name   string
		actual any
		want   bool
	}{
		{"missing keys", cfJSONObject{"b": cfJSONObject{"d": 1}}, true},
		{"nulls", cfJSONObject{"a": nil, "b": cfJSONObject{"c": nil, "d": 1}}, true},
		{"a value at the top", cfJSONObject{"a": 0, "b": cfJSONObject{"d": 1}}, false},
		{"a value below", cfJSONObject{"b": cfJSONObject{"c": "x", "d": 1}}, false},
		{"a missing expected key", cfJSONObject{"b": cfJSONObject{"e": 2}}, false},
	}
	for _, test := range cases {
		if got := cfMatches(test.actual, expected); got != test.want {
			t.Errorf("%s: matches = %v", test.name, got)
		}
	}
	if problems := cfMismatches(cfJSONObject{}, cfJSONObject{"x": 1}, "value"); len(problems) != 1 {
		t.Errorf("a missing key gives %v", problems)
	}
	if !cfMatches([]any{1, "a"}, []any{1, "$any"}) || cfMatches([]any{1}, []any{1, 2}) {
		t.Error("lists must match element by element and by length")
	}
	if cfMatches(true, 1) || cfMatches(1, true) {
		t.Error("a boolean is never a number")
	}
}

// TestRunnerErrorClassNamesTheSentinel proves the class of an *APIError: the
// contract class of the one sentinel it matches, else ApiError.
func TestRunnerErrorClassNamesTheSentinel(t *testing.T) {
	t.Parallel()
	cases := map[string]*APIError{
		"RateLimitError":  {StatusCode: http.StatusTooManyRequests, Type: "rate_limit_exceeded"},
		"NotFoundError":   {StatusCode: http.StatusNotFound, Type: "not_found"},
		"ServerError":     {StatusCode: http.StatusInternalServerError, Type: "internal_server"},
		"ApiError":        {StatusCode: http.StatusBadGateway},
		"ValidationError": {StatusCode: http.StatusUnprocessableEntity, Type: "validation"},
	}
	for want, err := range cases {
		if got := cfErrorClass(err); got != want {
			t.Errorf("errorClass(%+v) = %s, want %s", err, got, want)
		}
	}
	if got := cfErrorClass(&APITimeoutError{}); got != "ApiTimeoutError" {
		t.Errorf("errorClass(timeout) = %s", got)
	}
	if got := cfErrorClass(&WebhookVerificationError{}); got != "WebhookVerificationError" {
		t.Errorf("errorClass(webhook) = %s", got)
	}
}

// TestRunnerRepeatedSentences proves the check for a sentence said twice.
func TestRunnerRepeatedSentences(t *testing.T) {
	t.Parallel()
	if got := cfRepeatedSentences("Rate limited. Retry after 3 seconds. Request IDs: a."); len(got) != 0 {
		t.Errorf("no repeat, got %v", got)
	}
	if got := cfRepeatedSentences("Request IDs: a. Request IDs: a."); len(got) != 1 {
		t.Errorf("one repeat, got %v", got)
	}
}
