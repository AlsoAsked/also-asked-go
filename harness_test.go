package alsoasked

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// reply0 is a scripted reply of the fake HTTP stack.
type reply0 struct {
	status int
	header http.Header
	body   string
	// delay is how long the headers take.
	delay time.Duration
	// err is a transport failure instead of a response.
	err error
	// bodyErr makes the body fail after its first bytes.
	bodyErr error
	// bodyGap is how long the body pauses before it ends.
	bodyGap time.Duration
}

// seenRequest is a request the fake HTTP stack got.
type seenRequest struct {
	method string
	path   string
	query  string
	header http.Header
	body   string
	at     time.Time
}

// fakeStack is an [http.RoundTripper] that plays a script and records requests.
type fakeStack struct {
	mu       sync.Mutex
	script   []reply0
	requests []seenRequest
}

func (f *fakeStack) seen() []seenRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]seenRequest(nil), f.requests...)
}

func (f *fakeStack) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
	}
	f.mu.Lock()
	f.requests = append(f.requests, seenRequest{
		method: req.Method, path: req.URL.Path, query: req.URL.RawQuery,
		header: req.Header.Clone(), body: string(body), at: time.Now(),
	})
	if len(f.script) == 0 {
		f.mu.Unlock()
		return nil, errors.New("fakeStack: the script has run out")
	}
	next := f.script[0]
	f.script = f.script[1:]
	f.mu.Unlock()
	if next.delay > 0 {
		select {
		case <-time.After(next.delay):
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
	}
	if next.err != nil {
		return nil, next.err
	}
	header := next.header
	if header == nil {
		header = http.Header{}
	}
	return &http.Response{
		StatusCode: next.status,
		Header:     header,
		Body:       &fakeBody{ctx: req.Context(), data: []byte(next.body), gap: next.bodyGap, err: next.bodyErr},
		Request:    req,
	}, nil
}

// fakeBody is a response body that can pause and fail after its first chunk.
type fakeBody struct {
	ctx    context.Context
	data   []byte
	gap    time.Duration
	err    error
	chunks int
}

func (b *fakeBody) Read(p []byte) (int, error) {
	if b.chunks > 0 {
		if b.err != nil {
			return 0, b.err
		}
		if b.gap > 0 {
			select {
			case <-time.After(b.gap):
				b.gap = 0
			case <-b.ctx.Done():
				return 0, b.ctx.Err()
			}
		}
	}
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.data[:min(len(b.data), 8)])
	b.data = b.data[n:]
	b.chunks++
	return n, nil
}

func (*fakeBody) Close() error { return nil }

const (
	sandboxKey = "aa-sandbox-unit0000000000000000000000000000000000"
	baseForURL = "https://sandbox.alsoaskedapi.com/v1.1"
)

// jsonReply is a scripted JSON reply.
func jsonReply(status int, body string, headers ...string) reply0 {
	header := http.Header{"Content-Type": {"application/json"}}
	for i := 0; i+1 < len(headers); i += 2 {
		header.Add(headers[i], headers[i+1])
	}
	return reply0{status: status, header: header, body: body}
}

const (
	accountBody = `{"id":"6G8QgoK9ar0E1pB7Rl0LN5mxljdAvBWb","name":"Mantis Toboggan","email":"mantis@example.com",` +
		`"plan_type":"pro","credits":110,"web_credits":100,"api_credits":10,` +
		`"credits_reset_at":"2023-02-01T00:00:00+00:00","registered_at":"2023-01-01T00:00:00+00:00"}`
	runningSearchBody = `{"id":"9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba","language":"en","region":"gb","status":"running",` +
		`"deleted":false,"depth":2,"cached":false,"created_at":"2026-12-01T12:00:00Z","updated_at":"2026-12-01T12:00:00Z",` +
		`"queries":[]}`
	doneSearchBody = `{"id":"9J1VrsN0ku2E6xW8M5Xh3zylpfZgIcba","language":"en","region":"gb","status":"success",` +
		`"deleted":false,"depth":2,"cached":false,"created_at":"2026-12-01T12:00:00Z","updated_at":"2026-12-01T12:00:10Z",` +
		`"queries":[{"term":"coffee","status":"success","results":[{"question":"Why?","position":[1],` +
		`"ai_overview":false,"results":[{"question":"How?","position":[1,1],"results":[]}]}]}]}`
)

// zeroJitter returns seams that draw no jitter: a backoff is half its length.
func zeroJitter() seams {
	s := realSeams()
	s.random = func() float64 { return 0 }
	return s
}

// newUnitClient returns a client that sends through stack, with no jitter.
func newUnitClient(t *testing.T, stack *fakeStack, opts ...ClientOption) *Client {
	t.Helper()
	all := append([]ClientOption{
		WithHTTPClient(&http.Client{Transport: stack}), withSeams(zeroJitter()),
	}, opts...)
	client, err := NewClient(sandboxKey, all...)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// mustContain fails unless s holds every part.
func mustContain(t *testing.T, s string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(s, part) {
			t.Errorf("%q doesn't contain %q", s, part)
		}
	}
}

// sameJSON compares two request bodies as parsed JSON, as the contract
// compares golden request bodies: key order and whitespace don't matter.
func sameJSON(actual, expected string) bool {
	var got, want any
	if json.Unmarshal([]byte(actual), &got) != nil || json.Unmarshal([]byte(expected), &want) != nil {
		return false
	}
	return reflect.DeepEqual(got, want)
}

// sameQuery compares a request's query as a parsed map, as the contract
// compares expected queries: parameter order doesn't matter.
func sameQuery(actual string, want map[string]string) bool {
	got, err := url.ParseQuery(actual)
	if err != nil || len(got) != len(want) {
		return false
	}
	for name, value := range want {
		if len(got[name]) != 1 || got[name][0] != value {
			return false
		}
	}
	return true
}
