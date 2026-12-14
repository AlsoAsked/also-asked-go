package alsoasked_test

import (
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// requestCounter is an HTTP transport that counts requests and answers each
// with a 500, so a call that sends one ends at once.
type requestCounter struct {
	count atomic.Int32
}

// RoundTrip counts the request.
func (c *requestCounter) RoundTrip(req *http.Request) (*http.Response, error) {
	c.count.Add(1)
	return &http.Response{StatusCode: http.StatusInternalServerError, Header: http.Header{}, Body: http.NoBody, Request: req}, nil
}

// TestMalformedIdempotencyKeysAreRefusedLocally is the Go form of steps s1 to
// s8 of requests/malformed-idempotency-key: each key breaks one rule of the
// format, and both calls that take one raise an *InvalidArgumentError naming
// SearchOptions.IdempotencyKey and send nothing. The empty key is not here
// because in Go it means "generate one".
func TestMalformedIdempotencyKeysAreRefusedLocally(t *testing.T) {
	t.Parallel()
	keys := map[string]string{
		"256 characters":     strings.Repeat("k", 256),
		"a space":            "retry key 1",
		"a double quote":     `retry"key`,
		"a comma":            "retry,key",
		"a backslash":        `retry\key`,
		"a trailing newline": "retry-key\n",
		"a tab":              "retry\tkey",
		"non-ASCII letters":  "clé-de-réessai",
	}
	calls := map[string]func(*alsoasked.Client, *alsoasked.SearchOptions) error{
		"PerformSearch": func(c *alsoasked.Client, options *alsoasked.SearchOptions) error {
			_, err := c.PerformSearch(t.Context(), []string{"When to plant out broad beans?"}, options)
			return err
		},
		"StartSearch": func(c *alsoasked.Client, options *alsoasked.SearchOptions) error {
			_, err := c.StartSearch(t.Context(), []string{"When to plant out broad beans?"}, options)
			return err
		},
	}
	for callName, call := range calls {
		for keyName, key := range keys {
			t.Run(callName+" with "+keyName, func(t *testing.T) {
				t.Parallel()
				counter := &requestCounter{}
				client, err := alsoasked.NewClient("aa-sandbox-unit0000000000000000000000000000000000",
					alsoasked.WithHTTPClient(&http.Client{Transport: counter}), alsoasked.WithMaxRetries(0))
				if err != nil {
					t.Fatal(err)
				}
				err = call(client, &alsoasked.SearchOptions{IdempotencyKey: key})
				invalid, ok := errors.AsType[*alsoasked.InvalidArgumentError](err)
				if !ok {
					t.Fatalf("err = %v, want an *InvalidArgumentError", err)
				}
				if invalid.Argument != "IdempotencyKey" {
					t.Errorf("Argument = %q, want IdempotencyKey", invalid.Argument)
				}
				if got := counter.count.Load(); got != 0 {
					t.Errorf("%d requests were sent", got)
				}
			})
		}
	}
}

// TestAnEmptyIdempotencyKeyMeansGenerateOne documents why Go doesn't run
// requests/empty-idempotency-key, which is onlyFor the other five SDKs: the
// SearchOptions doc says "" makes the SDK generate a key, so the call is valid
// and sends its request.
func TestAnEmptyIdempotencyKeyMeansGenerateOne(t *testing.T) {
	t.Parallel()
	counter := &requestCounter{}
	client, err := alsoasked.NewClient("aa-sandbox-unit0000000000000000000000000000000000",
		alsoasked.WithHTTPClient(&http.Client{Transport: counter}), alsoasked.WithMaxRetries(0))
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.StartSearch(t.Context(), []string{"a"}, &alsoasked.SearchOptions{IdempotencyKey: ""})
	if _, refused := errors.AsType[*alsoasked.InvalidArgumentError](err); refused || counter.count.Load() != 1 {
		t.Errorf("err = %v after %d requests, want one request and no local refusal", err, counter.count.Load())
	}
}
