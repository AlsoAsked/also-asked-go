package main

import (
	"net/http"
	"strings"
	"testing"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

func TestCheckReturnsAFailureWithTheMessage(t *testing.T) {
	t.Parallel()
	if err := check(true, "must not fail"); err != nil {
		t.Errorf("true check = %v", err)
	}
	err := check(false, "got %d", 7)
	if err == nil || !strings.Contains(err.Error(), "smoke assertion failed: got 7") {
		t.Errorf("false check = %v", err)
	}
	gotFailure, ok := err.(*failure)
	if !ok || gotFailure.message != "got 7" {
		t.Errorf("failure = %#v", err)
	}
}

func TestLowBudget(t *testing.T) {
	t.Parallel()
	if !lowBudget(&alsoasked.Account{Credits: minCredits - 1, Meta: &alsoasked.ResponseMeta{}}) {
		t.Error("too few credits wasn't low")
	}
	withLimit := func(remaining int64) *alsoasked.Account {
		return &alsoasked.Account{Credits: minCredits, Meta: &alsoasked.ResponseMeta{
			RateLimit: &alsoasked.RateLimit{Remaining: remaining},
		}}
	}
	if !lowBudget(withLimit(minRateRemaining - 1)) {
		t.Error("a low rate limit wasn't low")
	}
	if lowBudget(withLimit(minRateRemaining)) || lowBudget(&alsoasked.Account{Credits: minCredits, Meta: &alsoasked.ResponseMeta{}}) {
		t.Error("an adequate budget was low")
	}
}

func TestTrafficRecordsKeysAndVersions(t *testing.T) {
	t.Parallel()
	traffic := &traffic{versions: map[string]bool{}}
	wrapped := traffic.wrap(roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{Proto: "HTTP/2.0"}, nil
	}))
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test/account", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", "key-1")
	if _, err := wrapped.RoundTrip(request); err != nil {
		t.Fatal(err)
	}
	if got := traffic.snapshot(); len(got) != 1 || got[0] != "key-1" {
		t.Errorf("keys = %v", got)
	}
	if got := traffic.seenVersions(); len(got) != 1 || got[0] != "HTTP/2.0" {
		t.Errorf("versions = %v", got)
	}
	traffic.reset()
	if got := traffic.snapshot(); len(got) != 0 {
		t.Errorf("after reset: %v", got)
	}
}
