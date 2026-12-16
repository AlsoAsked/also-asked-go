package alsoasked_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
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
	used := map[string]bool{}
	for _, item := range vectors {
		vector := asObject(item)
		if asBool(vector["mustFail"]) {
			if key := asString(vector["key"]); key != "unknown" {
				used[key] = true
			}
		}
		t.Run(asString(vector["id"]), func(t *testing.T) {
			t.Parallel()
			problem := vectorFailure(vector)
			if mustFail := asBool(vector["mustFail"]); (problem != "") != mustFail {
				t.Errorf("mustFail is %v, the matcher said %q", mustFail, problem)
			}
		})
	}
	for key := range used {
		if !knownCheckerKeys[key] {
			t.Errorf("the checker vectors use key %s, which the runner doesn't implement", key)
		}
	}
	for key := range knownCheckerKeys {
		if !used[key] {
			t.Errorf("the runner implements key %s, which no must-fail checker vector covers", key)
		}
	}
}

// TestRunnerCheckersRejectUnknownAndMalformedExpectations checks the real
// scenario checks, not only the checker-vector switch: unknown expectation
// keys, malformed metadata keys and misspelled stringFormOmit fields must fail.
func TestRunnerCheckersRejectUnknownAndMalformedExpectations(t *testing.T) {
	t.Parallel()
	r := &runner{apiKey: sandboxKey, steps: map[string]*stepOutcome{}, expected: jsonObject{}}
	account := &alsoasked.Account{ID: "a", Meta: &alsoasked.ResponseMeta{}}
	check := func(name string, failures []string, want string) {
		t.Helper()
		if strings.Join(failures, "; ") == "" || !strings.Contains(strings.Join(failures, "; "), want) {
			t.Errorf("%s: failures = %v, want one containing %q", name, failures, want)
		}
	}
	check("checkOutcome unknown key", r.checkOutcome("s1", &stepOutcome{value: account},
		jsonObject{"bogus": true}), "unknown expectation key bogus")
	check("checkError unknown key", r.checkError("s1", &alsoasked.APIError{Type: "not_found", StatusCode: http.StatusNotFound},
		jsonObject{"class": "NotFoundError", "bogus": true}, nil), "unknown error expectation key bogus")
	check("checkMeta unknown key", r.checkMeta("s1", account, jsonObject{"bogus": true}), "unknown meta expectation key bogus")
	check("checkMeta replayed absent", r.checkMeta("s1", account,
		jsonObject{"absent": []any{"replayed"}}), "not an absence field")
	check("checkMeta replayed present", r.checkMeta("s1", account,
		jsonObject{"present": []any{"replayed"}}), "not a presence field")
	check("checkMeta unknown present field", r.checkMeta("s1", account,
		jsonObject{"present": []any{"bogus"}}), "unknown meta field bogus")
	check("checkValue unknown stringFormsOmit", r.checkValue("s1", account,
		jsonObject{"stringFormsOmit": []any{"not_a_field"}}, nil), "doesn't have: not_a_field")
	check("checkPlayed unknown key", (&runner{
		expected: jsonObject{"bogus": true, "steps": jsonObject{}},
		steps:    map[string]*stepOutcome{},
	}).checkPlayed(0, 0), "unknown expectation key bogus")
	check("checkPlayed missing step expectation", (&runner{
		scenario: jsonObject{"steps": []any{jsonObject{"id": "s1", "call": "op.getAccount"}}},
		expected: jsonObject{"steps": jsonObject{}},
		steps:    map[string]*stepOutcome{"s1": {value: account}},
	}).checkPlayed(0, 0), "s1: the scenario step has no expectation")
	check("checkTiming malformed elapsed", (&runner{
		expected: jsonObject{"elapsed": "soon"},
	}).checkTiming(0, 0), "elapsed: expectation isn't an object")
	check("checkTiming malformed min", (&runner{
		expected: jsonObject{"elapsed": jsonObject{"min": "soon", "max": 2.0}},
	}).checkTiming(0, 0), "elapsed: min isn't a number")
	check("checkTiming malformed realTime", (&runner{
		expected: jsonObject{"realTime": jsonObject{"max": "soon"}},
	}).checkTiming(0, 0), "realTime: max isn't a number")
	if problem := checkerFailure("bogus", true, jsonObject{}, nil); problem == "" {
		t.Error("checkerFailure accepted an unknown expectation key")
	}
	if problem := checkHasCause(errors.New("cause"), false); problem == "" {
		t.Error("checkHasCause false accepted a cause")
	}
	if problem := checkHasCause(nil, false); problem != "" {
		t.Errorf("checkHasCause false rejected no cause: %s", problem)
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

// TestRunnerSearchInputsOmitSeesEveryByteAndTheKey proves a key stored in
// SearchInputs fails searchInputsOmit, even when it falls past show's
// truncation, and that the matcher reads the complete serialised inputs.
func TestRunnerSearchInputsOmitSeesEveryByteAndTheKey(t *testing.T) {
	t.Parallel()
	key := strings.Repeat("k", 250)
	withKey := &alsoasked.SearchOutcomeUnknownError{
		SearchInputs: alsoasked.SearchInputs{
			Terms:   []string{"a"},
			Options: alsoasked.SearchOptions{IdempotencyKey: key},
		},
	}
	dump := dumpError(withKey)
	if got, ok := asObject(dump["searchInputs"])["idempotencyKey"].(string); !ok || got != key {
		t.Errorf("dumpSearchInputs dropped the key: got %q", got)
	}
	if problems := checkErrorExtras("id", withKey, dump, jsonObject{"searchInputsOmit": []any{key}}); len(problems) == 0 {
		t.Error("checkErrorExtras passed a SearchInputs that holds the key")
	}
	withoutKey := &alsoasked.SearchOutcomeUnknownError{
		SearchInputs: alsoasked.SearchInputs{Terms: []string{"a"}},
	}
	if problems := checkErrorExtras("id", withoutKey, dumpError(withoutKey),
		jsonObject{"searchInputsOmit": []any{key}}); len(problems) != 0 {
		t.Errorf("checkErrorExtras failed inputs without the key: %v", problems)
	}
	actual := jsonObject{"searchInputs": jsonObject{
		"terms":          []any{strings.Repeat("x", 300)},
		"idempotencyKey": key,
	}}
	if problem := checkSearchInputsOmit([]any{key}, actual["searchInputs"]); problem == "" {
		t.Error("checkSearchInputsOmit missed a key past the 200-byte mark")
	}
}

// TestRunnerHasCauseUsesTheOutcomeUnknownCauseField proves hasCause reads an
// outcome-unknown error's explicit Cause, not the context error Unwrap gives.
func TestRunnerHasCauseUsesTheOutcomeUnknownCauseField(t *testing.T) {
	t.Parallel()
	wrapped := fmt.Errorf("wrapped: %w", &alsoasked.SearchOutcomeUnknownError{})
	if got := causeOf(wrapped); got != nil {
		t.Errorf("causeOf fell back to Unwrap for an outcome-unknown error: %v", got)
	}
	if problem := checkHasCause(causeOf(wrapped), true); problem == "" {
		t.Error("hasCause passed an outcome-unknown error with a nil Cause")
	}
	cause := errors.New("last response")
	withCause := &alsoasked.SearchOutcomeUnknownError{Cause: cause}
	if got := causeOf(withCause); !errors.Is(got, cause) {
		t.Errorf("causeOf = %v, want the explicit Cause", got)
	}
	if problem := checkHasCause(causeOf(withCause), true); problem != "" {
		t.Errorf("hasCause failed an outcome-unknown error with a Cause: %s", problem)
	}
	plain := fmt.Errorf("wrapped: %w", context.Canceled)
	if got := causeOf(plain); !errors.Is(got, context.Canceled) {
		t.Errorf("causeOf = %v, want Unwrap for a non-outcome error", got)
	}
}

// TestRunnerCancelledExpectsOutcomeUnknown proves which cancellation
// scenarios expect an outcome-unknown error from the scenario's exchanges and
// cancel time.
func TestRunnerCancelledExpectsOutcomeUnknown(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		scenario string
		want     bool
	}{
		{
			"typed 409 conflict",
			`{"steps":[{"id":"s1","call":"op.startSearch"},{"id":"c1","cancel":"s1","at":1}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":409,"body":{"json":{"status":"idempotency_key_in_progress"}}}}]}`,
			true,
		},
		{
			"complete 2xx before poll gap",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":3}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":200,"body":{"json":{"id":"x"}}}}]}`,
			false,
		},
		{
			"2xx cut before its headers",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":10}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":200,"delayHeaders":60,"body":{"json":{"id":"x"}}}}]}`,
			true,
		},
		{
			"2xx cut in its body gap",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":3}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":200,"bodyGap":10,"body":{"json":{"id":"x"}}}}]}`,
			true,
		},
		{
			"typed 422 proves no search",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":1}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":422,"body":{"json":{"status":"validation"}}}}]}`,
			false,
		},
		{
			"typed internal_server 500 is not ambiguous",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":1}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":500,"body":{"json":{"status":"internal_server"}}}}]}`,
			false,
		},
		{
			"untyped 502 is ambiguous",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":1}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":502,"body":{"json":{"message":"bad gateway"}}}}]}`,
			true,
		},
		{
			"525 is not ambiguous",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":1}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":525,"body":{"json":{"message":"ssl handshake"}}}}]}`,
			false,
		},
		{
			"429 is not ambiguous",
			`{"steps":[{"id":"s1","call":"op.performSearch"},{"id":"c1","cancel":"s1","at":1}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"POST","path":"/search","window":[0,0.01]},
			    "reply":{"status":429,"body":{"json":{"status":"rate_limit_exceeded"}}}}]}`,
			false,
		},
		{
			"get has no post",
			`{"steps":[{"id":"s1","call":"op.getAccount"},{"id":"c1","cancel":"s1","at":5}],
			  "exchanges":[{"id":"x1","step":"s1",
			    "request":{"method":"GET","path":"/account","window":[0,0.01]},
			    "reply":{"status":200}}]}`,
			false,
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := &runner{scenario: selfScenario(t, test.scenario)}
			if got := r.cancelledExpectsOutcomeUnknown("s1"); got != test.want {
				t.Errorf("cancelledExpectsOutcomeUnknown = %v, want %v", got, test.want)
			}
		})
	}
}

// TestRunnerCancelledDistinguishesOutcomeUnknown proves a cancellation
// expectation accepts only the contract's error class: plain [context.Canceled]
// without an ambiguous POST, and *SearchOutcomeUnknownError after one.
func TestRunnerCancelledDistinguishesOutcomeUnknown(t *testing.T) {
	t.Parallel()
	ambiguous := &runner{scenario: selfScenario(t, `{
	  "steps":[{"id":"s1","call":"op.startSearch"},{"id":"c1","cancel":"s1","at":1}],
	  "exchanges":[{"id":"x1","step":"s1",
	    "request":{"method":"POST","path":"/search","window":[0,0.01]},
	    "reply":{"status":409,"body":{"json":{"status":"idempotency_key_in_progress"}}}}]}`)}
	plain := &runner{scenario: selfScenario(t, `{
	  "steps":[{"id":"s1","call":"op.getAccount"},{"id":"c1","cancel":"s1","at":5}],
	  "exchanges":[{"id":"x1","step":"s1",
	    "request":{"method":"GET","path":"/account","window":[0,0.01]},
	    "reply":{"status":200}}]}`)}
	unknown := errors.Join(&alsoasked.SearchOutcomeUnknownError{}, context.Canceled)
	cases := []struct {
		name     string
		r        *runner
		err      error
		wantFail bool
	}{
		{"ambiguous post with plain cancel", ambiguous, context.Canceled, true},
		{"ambiguous post with outcome unknown", ambiguous, unknown, false},
		{"no ambiguous post with outcome unknown", plain, unknown, true},
		{"no ambiguous post with plain cancel", plain, context.Canceled, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			out := &stepOutcome{err: test.err, cancelled: true}
			failures := test.r.checkOutcome("s1", out, jsonObject{"cancelled": true})
			if (len(failures) > 0) != test.wantFail {
				t.Errorf("failures = %v, wantFail %v", failures, test.wantFail)
			}
		})
	}
}

// TestRunnerDistinctSteps checks that steps named by distinctSteps must each
// return a value, and that no two of those values are equal.
func TestRunnerDistinctSteps(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		steps    map[string]*stepOutcome
		wantFail bool
		wantText string
	}{
		{
			"distinct values pass",
			map[string]*stepOutcome{
				"s1": {value: "key-a"},
				"s2": {value: "key-b"},
			},
			false,
			"",
		},
		{
			"equal values fail",
			map[string]*stepOutcome{
				"s1": {value: "same"},
				"s2": {value: "same"},
			},
			true,
			"returned equal values",
		},
		{
			"missing value fails",
			map[string]*stepOutcome{
				"s1": {value: "key-a"},
				"s2": {},
			},
			true,
			"s2 returned no value",
		},
		{
			"missing step fails",
			map[string]*stepOutcome{
				"s1": {value: "key-a"},
			},
			true,
			"s2 returned no value",
		},
		{
			"step error fails",
			map[string]*stepOutcome{
				"s1": {value: "key-a"},
				"s2": {err: errors.New("failed")},
			},
			true,
			"s2 returned no value",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			r := &runner{
				expected: jsonObject{"distinctSteps": []any{"s1", "s2"}},
				steps:    test.steps,
			}
			failures := r.checkPlayed(0, 0)
			if (len(failures) > 0) != test.wantFail {
				t.Fatalf("failures = %v, wantFail %v", failures, test.wantFail)
			}
			if test.wantText != "" && !strings.Contains(strings.Join(failures, "; "), test.wantText) {
				t.Errorf("failures = %v, want text %q", failures, test.wantText)
			}
		})
	}
}
