package alsoasked_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"testing"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// TestConformanceCentralCheckerVectors proves the conformance repository's
// central checker agrees with its own checker vectors.
func TestConformanceCentralCheckerVectors(t *testing.T) {
	t.Parallel()
	fixturesAvailable(t)
	script := `import sys
sys.path.insert(0, "conformance")
from tools import checker_vectors
problems = checker_vectors.check()
for problem in problems:
    print(problem)
raise SystemExit(1 if problems else 0)`
	command := exec.CommandContext(context.Background(), pythonBinary(), "-I", "-S", "-c", script) //nolint:gosec // The conformance repository's own checker vectors.
	output, err := command.CombinedOutput()
	if err != nil {
		t.Errorf("the central checker disagrees with the checker vectors: %v\n%s", err, output)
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

// TestRunnerSearchInputsDumpKeepsTheKey proves the error dump holds every
// search input, including a key the SDK must not keep there, so the central
// checker's searchInputsOmit reads the complete form.
func TestRunnerSearchInputsDumpKeepsTheKey(t *testing.T) {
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
}

// TestRunnerHasCauseUsesTheOutcomeUnknownCauseField proves the observation's
// cause reads an outcome-unknown error's explicit Cause, not the context error
// Unwrap gives.
func TestRunnerHasCauseUsesTheOutcomeUnknownCauseField(t *testing.T) {
	t.Parallel()
	wrapped := fmt.Errorf("wrapped: %w", &alsoasked.SearchOutcomeUnknownError{})
	if got := causeOf(wrapped); got != nil {
		t.Errorf("causeOf fell back to Unwrap for an outcome-unknown error: %v", got)
	}
	if got := observeError(wrapped, jsonObject{})["cause"]; got != nil {
		t.Errorf("observed cause = %v, want nil", got)
	}
	cause := errors.New("last response")
	withCause := &alsoasked.SearchOutcomeUnknownError{Cause: cause}
	if got := causeOf(withCause); !errors.Is(got, cause) {
		t.Errorf("causeOf = %v, want the explicit Cause", got)
	}
	if got := observeError(withCause, jsonObject{})["cause"]; got != true {
		t.Errorf("observed cause = %v, want true", got)
	}
	plain := fmt.Errorf("wrapped: %w", context.Canceled)
	if got := causeOf(plain); !errors.Is(got, context.Canceled) {
		t.Errorf("causeOf = %v, want Unwrap for a non-outcome error", got)
	}
}

// TestRunnerObservationSerialisesForms proves the optional observation forms
// the central checker asks for: string forms, display strings and the
// serialised concept fields.
func TestRunnerObservationSerialisesForms(t *testing.T) {
	t.Parallel()
	err := &alsoasked.SearchOutcomeUnknownError{
		IdempotencyKey: "key",
		SearchInputs:   alsoasked.SearchInputs{Terms: []string{"a"}},
		Attempts:       2,
		RequestIDs:     []string{"req_1"},
		RetryBefore:    time.Unix(defaultClockStart, 0).UTC(),
		Cause:          errors.New("cause"),
	}
	expected := jsonObject{"error": jsonObject{
		"secretsAbsent":   true,
		"serialisedKeeps": []any{"idempotencyKey", "searchInputs", "requestIds", "attempts", "retryBefore"},
		"serialisedDrops": []any{"cause"},
	}}
	observation := observeError(err, expected)
	if observation["kind"] != "error" || observation["type"] != "SearchOutcomeUnknownError" {
		t.Errorf("observation = %v", observation)
	}
	if _, ok := observation["strings"].([]string); !ok {
		t.Errorf("strings = %T, want []string", observation["strings"])
	}
	serialised, ok := observation["serialised"].([]string)
	if !ok {
		t.Fatalf("serialised = %T, want []string", observation["serialised"])
	}
	for _, field := range []string{"idempotencyKey", "searchInputs", "requestIds", "attempts", "retryBefore"} {
		if !strings.Contains(strings.Join(serialised, ","), field) {
			t.Errorf("serialised fields %v lack %s", serialised, field)
		}
	}
	if strings.Contains(strings.Join(serialised, ","), "cause") {
		t.Errorf("serialised fields %v hold cause", serialised)
	}
	account := &alsoasked.Account{ID: "a", Name: "n", Meta: &alsoasked.ResponseMeta{RequestID: "req_1"}}
	value := observeValue(account, jsonObject{"stringFormsOmit": []any{"id"}})
	if value["kind"] != "value" || value["hasMeta"] != true {
		t.Errorf("value observation = %v", value)
	}
	if got := asString(asObject(value["meta"])["requestId"]); got != "req_1" {
		t.Errorf("meta.requestId = %q", got)
	}
	display, ok := value["displayStrings"].([]string)
	if !ok || len(display) == 0 {
		t.Errorf("displayStrings = %v", value["displayStrings"])
	}
}
