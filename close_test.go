package alsoasked

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// TestACallInProgressWhenTheClientClosesFinishes checks call-scoped
// continuation: a call already in progress when Close happens finishes,
// including its retries and polls.
func TestACallInProgressWhenTheClientClosesFinishes(t *testing.T) {
	t.Parallel()
	const searchID = "9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba"
	t.Run("WaitForSearch finishes its polls", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			stack := &fakeStack{script: []reply0{
				jsonReply(http.StatusOK, runningSearchBody),
				jsonReply(http.StatusOK, doneSearchBody),
			}}
			client := newUnitClient(t, stack)
			time.AfterFunc(time.Second, func() { _ = client.Close() })
			search, err := client.WaitForSearch(t.Context(), searchID)
			if err != nil || search == nil || !search.IsComplete() || len(stack.seen()) != 2 {
				t.Errorf("search = %+v, err = %v, %d requests", search, err, len(stack.seen()))
			}
		})
	})
	t.Run("PerformSearch finishes its retry and polls", func(t *testing.T) {
		t.Parallel()
		synctest.Test(t, func(t *testing.T) {
			t.Helper()
			stack := &fakeStack{script: []reply0{
				jsonReply(http.StatusServiceUnavailable, `{"status":"internal_server","message":"Oops."}`),
				jsonReply(http.StatusOK, runningSearchBody),
				jsonReply(http.StatusOK, doneSearchBody),
			}}
			client := newUnitClient(t, stack)
			time.AfterFunc(100*time.Millisecond, func() { _ = client.Close() })
			search, err := client.PerformSearch(t.Context(), []string{"coffee"}, nil)
			if err != nil || search == nil || !search.IsComplete() || len(stack.seen()) != 3 {
				t.Errorf("search = %+v, err = %v, %d requests", search, err, len(stack.seen()))
			}
		})
	})
}

// TestIterateSearchesNextPageAfterCloseIsAConfigurationError checks that the
// next lazily fetched IterateSearches page is a new call and fails as closed.
func TestIterateSearchesNextPageAfterCloseIsAConfigurationError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		stack := &fakeStack{script: []reply0{
			jsonReply(http.StatusOK, summaryPage(1, "a")),
			jsonReply(http.StatusOK, summaryPage(2, "b")),
		}}
		client := newUnitClient(t, stack)
		var items []string
		var failure error
		for item, err := range client.IterateSearches(t.Context(), 1, 1) {
			if err != nil {
				failure = err
				continue
			}
			items = append(items, item.ID)
			if err := client.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if len(items) != 1 || items[0] != "a" {
			t.Errorf("items = %v", items)
		}
		if _, ok := errors.AsType[*ConfigurationError](failure); !ok || len(stack.seen()) != 1 {
			t.Errorf("failure = %v, %d requests", failure, len(stack.seen()))
		}
	})
}

// blockingTransport is an owned client's transport that holds a request until
// release closes and counts CloseIdleConnections calls.
type blockingTransport struct {
	started    chan struct{}
	startOnce  sync.Once
	release    <-chan struct{}
	requests   atomic.Int32
	closeIdles atomic.Int32
}

func (t *blockingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.requests.Add(1)
	if t.started != nil {
		t.startOnce.Do(func() { close(t.started) })
	}
	if t.release != nil {
		select {
		case <-t.release:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK", Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"req_1"}},
		Body:   io.NopCloser(strings.NewReader(accountBody)), ContentLength: int64(len(accountBody)), Request: req,
	}, nil
}

func (t *blockingTransport) CloseIdleConnections() { t.closeIdles.Add(1) }

func waitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the call never reached the transport")
	}
}

// TestCloseClosesOwnedIdleConnectionsAfterInFlightCall checks that an owned
// client busy when Close is called closes its idle connections when the call
// finishes, and sends no later call.
func TestCloseClosesOwnedIdleConnectionsAfterInFlightCall(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var closeOnce sync.Once
	releaseCall := func() { closeOnce.Do(func() { close(release) }) }
	defer releaseCall()
	transport := &blockingTransport{started: make(chan struct{}), release: release}
	client, err := NewClient(sandboxKey, WithBaseURL(baseForURL))
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transport
	errs := make(chan error, 1)
	go func() {
		_, err := client.GetAccount(context.Background())
		errs <- err
	}()
	waitStarted(t, transport.started)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if got := transport.closeIdles.Load(); got != 0 {
		t.Errorf("Close closed idle connections while a call was in flight: %d", got)
	}
	releaseCall()
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if got := transport.closeIdles.Load(); got != 1 {
		t.Errorf("CloseIdleConnections calls after the call ended = %d, want 1", got)
	}
	before := transport.requests.Load()
	if _, err := client.GetAccount(t.Context()); !isConfigurationError(err) {
		t.Errorf("a call after Close: %v", err)
	}
	if transport.requests.Load() != before {
		t.Error("a call after Close reached the transport")
	}
}

// TestCloseIsImmediateWhenOwnedClientIsIdle checks that Close closes the owned
// client's idle connections at once when no call is in flight.
func TestCloseIsImmediateWhenOwnedClientIsIdle(t *testing.T) {
	t.Parallel()
	transport := &blockingTransport{}
	client, err := NewClient(sandboxKey, WithBaseURL(baseForURL))
	if err != nil {
		t.Fatal(err)
	}
	client.http.Transport = transport
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	if got := transport.closeIdles.Load(); got != 1 {
		t.Errorf("CloseIdleConnections calls = %d, want 1", got)
	}
}

// TestCloseNeverClosesAnInjectedClientsIdleConnections checks that an injected
// client is left alone before and after an in-flight call ends.
func TestCloseNeverClosesAnInjectedClientsIdleConnections(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var closeOnce sync.Once
	releaseCall := func() { closeOnce.Do(func() { close(release) }) }
	defer releaseCall()
	transport := &blockingTransport{started: make(chan struct{}), release: release}
	client, err := NewClient(sandboxKey, WithBaseURL(baseForURL),
		WithHTTPClient(&http.Client{Transport: transport}))
	if err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 1)
	go func() {
		_, err := client.GetAccount(context.Background())
		errs <- err
	}()
	waitStarted(t, transport.started)
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	releaseCall()
	if err := <-errs; err != nil {
		t.Fatal(err)
	}
	if got := transport.closeIdles.Load(); got != 0 {
		t.Errorf("an injected client's CloseIdleConnections was called %d times", got)
	}
	before := transport.requests.Load()
	if _, err := client.GetAccount(t.Context()); !isConfigurationError(err) {
		t.Errorf("a call after Close: %v", err)
	}
	if transport.requests.Load() != before {
		t.Error("a call after Close reached the injected transport")
	}
}
