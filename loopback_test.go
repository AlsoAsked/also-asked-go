package alsoasked

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// newLoopbackClient returns a client on the SDK's own HTTP client, sending to
// server over loopback.
func newLoopbackClient(t *testing.T, server *httptest.Server, opts ...ClientOption) *Client {
	t.Helper()
	all := append([]ClientOption{WithBaseURL(server.URL + "/v1.1")}, opts...)
	client, err := NewClient(sandboxKey, all...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// TestTheDefaultClientDecodesGzipAndSendsTheHeaders checks that the default
// client decodes gzip and sends the headers.
func TestTheDefaultClientDecodesGzipAndSendsTheHeaders(t *testing.T) {
	t.Parallel()
	var seen http.Header
	var path string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen, path = r.Header.Clone(), r.URL.Path
		var compressed bytes.Buffer
		zw := gzip.NewWriter(&compressed)
		_, _ = zw.Write([]byte(accountBody))
		_ = zw.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(compressed.Bytes())
	}))
	t.Cleanup(server.Close)
	account, err := newLoopbackClient(t, server, WithUserAgentSuffix("tests/1")).GetAccount(t.Context())
	if err != nil || account.ID != "6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb" {
		t.Fatalf("account = %+v, err = %v", account, err)
	}
	if path != "/v1.1/account" || seen.Get("X-Api-Key") != sandboxKey || seen.Get("Accept") != "application/json" ||
		seen.Get("Accept-Encoding") != "gzip" {
		t.Errorf("path = %s, headers = %v", path, seen)
	}
	mustContain(t, seen.Get("User-Agent"), "also-asked-go/", " tests/1")
}

// TestARedirectIsNotFollowedOnTheWire checks that A redirect is not followed
// on the wire.
func TestARedirectIsNotFollowedOnTheWire(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path == "/elsewhere" {
			t.Error("the redirect was followed")
		}
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}))
	t.Cleanup(server.Close)
	_, err := newLoopbackClient(t, server).GetAccount(t.Context())
	unexpected, ok := errors.AsType[*UnexpectedResponseError](err)
	if !ok || unexpected.Location != "/elsewhere" || hits.Load() != 1 {
		t.Errorf("err = %v, %d hits", err, hits.Load())
	}
}

// TestACutBodyIsRetriedAndThenAConnectionError checks that A cut body is
// retried and then A connection error.
func TestACutBodyIsRetriedAndThenAConnectionError(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(accountBody)+100))
		_, _ = w.Write([]byte(accountBody[:50]))
	}))
	t.Cleanup(server.Close)
	_, err := newLoopbackClient(t, server, WithMaxRetries(1), withSeams(fastBackoff())).GetAccount(t.Context())
	connection, ok := errors.AsType[*APIConnectionError](err)
	if !ok || connection.Attempts != 2 || hits.Load() != 2 {
		t.Errorf("err = %v, %d hits", err, hits.Load())
	}
}

// TestATruncatedGzipBodyIsAConnectionError checks that A truncated gzip body
// is A connection error.
func TestATruncatedGzipBodyIsAConnectionError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		var compressed bytes.Buffer
		zw := gzip.NewWriter(&compressed)
		_, _ = zw.Write([]byte(accountBody))
		_ = zw.Close()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(compressed.Bytes()[:compressed.Len()-4])
	}))
	t.Cleanup(server.Close)
	_, err := newLoopbackClient(t, server, WithMaxRetries(0)).GetAccount(t.Context())
	if _, ok := errors.AsType[*APIConnectionError](err); !ok {
		t.Errorf("err = %v", err)
	}
}

// TestARealRequestTimeoutEndsTheAttempt checks that A real request timeout
// ends the attempt.
func TestARealRequestTimeoutEndsTheAttempt(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(server.Close)
	var limits []time.Duration
	s := fastBackoff()
	s.onAttempt = func(_ *http.Request, d time.Duration) { limits = append(limits, d) }
	_, err := newLoopbackClient(t, server, WithRequestTimeout(80*time.Millisecond), WithMaxRetries(0), withSeams(s)).
		GetAccount(t.Context())
	timeout, ok := errors.AsType[*APITimeoutError](err)
	if !ok || timeout.Attempts != 1 || len(limits) != 1 || limits[0] != 80*time.Millisecond {
		t.Errorf("err = %v, limits = %v", err, limits)
	}
}

// TestARealStalledBodyIsCutAtTheInactivityLimit checks that A real stalled
// body is cut at the inactivity limit.
func TestARealStalledBodyIsCutAtTheInactivityLimit(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", strconv.Itoa(len(accountBody)))
		_, _ = w.Write([]byte(accountBody[:20]))
		_ = http.NewResponseController(w).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(server.Close)
	s := fastBackoff()
	s.bodyInactivityLimit = 100 * time.Millisecond
	started := time.Now()
	_, err := newLoopbackClient(t, server, WithMaxRetries(0), withSeams(s)).GetAccount(t.Context())
	if _, ok := errors.AsType[*APITimeoutError](err); !ok || time.Since(started) > 3*time.Second {
		t.Errorf("err = %v after %v", err, time.Since(started))
	}
}

// TestAKeyedPostSendsItsBodyAndKeyOnTheWire checks that A keyed post sends
// its body and key on the wire.
func TestAKeyedPostSendsItsBodyAndKeyOnTheWire(t *testing.T) {
	t.Parallel()
	var body bytes.Buffer
	var seen http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		_, _ = body.ReadFrom(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(runningSearchBody))
	}))
	t.Cleanup(server.Close)
	search, err := newLoopbackClient(t, server).StartSearch(t.Context(), []string{"a <b> & c"}, &SearchOptions{Depth: new(0), IdempotencyKey: "key-1"})
	if err != nil || search.ID == "" {
		t.Fatalf("search = %+v, err = %v", search, err)
	}
	if !sameJSON(body.String(), `{"terms":["a <b> & c"],"depth":0,"async":true}`) || seen.Get("Idempotency-Key") != "key-1" ||
		seen.Get("Content-Type") != "application/json" || seen.Get("Content-Length") != strconv.Itoa(body.Len()) {
		t.Errorf("body = %s, headers = %v", body.String(), seen)
	}
}

// fastBackoff returns seams whose backoff sleeps cost no real time.
func fastBackoff() seams {
	s := zeroJitter()
	s.sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return s
}
