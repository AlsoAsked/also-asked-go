package alsoasked_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// selfScenario builds a scenario from JSON text for the tests of the
// runner itself.
func selfScenario(t *testing.T, text string) jsonObject {
	t.Helper()
	value, err := decodeJSON([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return asObject(value)
}

// accountExchange is a GET /account exchange.
const accountExchange = `{
  "id": "x1", "step": "s1",
  "request": {"method": "GET", "path": "/account", "query": {}, "body": null,
    "headers": {"required": {"Accept": "application/json", "X-Api-Key": "$apiKey",
      "User-Agent": {"pattern": "^also-asked-go/[^ ]+ \\([^ /()]+/[^ ()]+\\)$"}},
      "forbidden": ["Content-Encoding", "X-Request-Id", "Idempotency-Key", "Content-Type"]}},
  "reply": {"status": 200, "headers": [["Content-Type", "application/json"]], "body": {"json": {"id": "a"}}}
}`

// selfRequest builds the request an SDK sends for GET /account.
func selfRequest(ctx context.Context, t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/s/self/v1.1/account", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "also-asked-go/0.0.0 (go/1.27)")
	req.Header.Set("X-Api-Key", sandboxKey)
	return req
}

// selfTransport builds a transport over exchanges.
func selfTransport(t *testing.T, exchanges string) *scriptedTransport {
	t.Helper()
	scenario := selfScenario(t, `{"clock": {"start": "2026-12-01T12:00:00Z", "serverOffset": 0}, "exchanges": [`+exchanges+`]}`)
	transport, err := newScriptedTransport(scenario, "/s/self/v1.1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return transport
}

// selfSend sends a request through the transport and drops the response.
func selfSend(t *testing.T, transport *scriptedTransport, req *http.Request) {
	t.Helper()
	response, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
}

// TestRunnerTransportAnswersAndRecords proves the in-process transport on a
// request that meets its expectations and its raw request record.
func TestRunnerTransportAnswersAndRecords(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		if err := waitFor(t.Context(), time.Until(time.Unix(defaultClockStart, 0))); err != nil {
			t.Fatal(err)
		}
		transport := selfTransport(t, accountExchange)
		response, err := transport.RoundTrip(selfRequest(t.Context(), t))
		if err != nil {
			t.Fatal(err)
		}
		body, err := bodyOf(response)
		if err != nil || string(body) != `{"id":"a"}` {
			t.Fatalf("body %q, %v", body, err)
		}
		if got := response.Header.Get("Date"); got != "Tue, 01 Dec 2026 12:00:00 GMT" {
			t.Errorf("Date = %q", got)
		}
		requests := transport.requests()
		if len(requests) != 1 {
			t.Fatalf("requests = %v", requests)
		}
		record := asObject(requests[0])
		if asString(record["exchange"]) != "x1" || asString(record["method"]) != "GET" ||
			asString(record["path"]) != "/account" || asString(record["urlPath"]) != "/s/self/v1.1/account" ||
			asBool(record["bodyPresent"]) || record["body"] != nil || record["timeToHeaders"] != nil {
			t.Errorf("request record = %s", show(record))
		}
		if len(asList(record["query"])) != 0 || len(asList(record["headers"])) == 0 {
			t.Errorf("query/headers = %s", show(record))
		}
	})
}

// TestRunnerTransportRecordsBodyAndQuery proves the raw request record keeps
// the parsed JSON body and the ordered query pairs.
func TestRunnerTransportRecordsBodyAndQuery(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		exchange := `{"id":"x1","request":{"method":"POST","path":"/search","query":{"page":"2"},` +
			`"body":{"json":{"terms":["a"]}},"headers":{"required":{},"forbidden":[],"exactlyOnce":[]}},` +
			`"reply":{"status":200}}`
		transport := selfTransport(t, exchange)
		req := selfRequest(t.Context(), t)
		req.Method, req.URL.Path, req.URL.RawQuery = http.MethodPost, "/s/self/v1.1/search", "page=2&term=a"
		req.Body = io.NopCloser(strings.NewReader(`{"terms":["a"]}`))
		req.ContentLength = int64(len(`{"terms":["a"]}`))
		selfSend(t, transport, req)
		record := asObject(transport.requests()[0])
		terms, ok := asObject(record["body"])["terms"].([]any)
		if !ok || len(terms) == 0 || asString(terms[0]) != "a" || !asBool(record["bodyPresent"]) {
			t.Errorf("body = %s", show(record["body"]))
		}
		query := asList(record["query"])
		if len(query) != 2 || asString(asList(query[0])[0]) != "page" || asString(asList(query[1])[0]) != "term" {
			t.Errorf("query = %s", show(query))
		}
	})
}

// TestRunnerDecodeJSONRefusesTrailingData proves a body with trailing tokens
// doesn't decode.
func TestRunnerDecodeJSONRefusesTrailingData(t *testing.T) {
	t.Parallel()
	for _, text := range []string{`{} {}`, `{}x`, `{}[]`} {
		if _, err := decodeJSON([]byte(text)); err == nil {
			t.Errorf("decodeJSON accepted trailing data in %q", text)
		}
	}
}

// TestRunnerTransportReportsUnexpected proves a request with no exchange is
// recorded with a null exchange and answered with 418.
func TestRunnerTransportReportsUnexpected(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, accountExchange)
		selfSend(t, transport, selfRequest(t.Context(), t))
		response, err := transport.RoundTrip(selfRequest(t.Context(), t))
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusTeapot {
			t.Errorf("status = %d", response.StatusCode)
		}
		requests := transport.requests()
		if len(requests) != 2 {
			t.Fatalf("requests = %v", requests)
		}
		if asString(asObject(requests[0])["exchange"]) != "x1" || asObject(requests[1])["exchange"] != nil {
			t.Errorf("requests = %s", show(requests))
		}
	})
}

// faultReply is the account exchange with extra reply fields.
func faultReply(extra string) string {
	return strings.Replace(accountExchange, `"reply": {"status": 200,`, `"reply": {`+extra+`"status": 200,`, 1)
}

// TestRunnerTransportResetsTheConnection proves the reset faults.
func TestRunnerTransportResetsTheConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, faultReply(`"fault": "reset-after-write",`))
		response, err := transport.RoundTrip(selfRequest(t.Context(), t))
		if err == nil {
			_ = response.Body.Close()
		}
		if !errors.Is(err, syscall.ECONNRESET) {
			t.Errorf("err = %v", err)
		}
	})
}

// TestRunnerTransportTimeoutFaultFollowsTheCallersCancel proves the timeout
// fault waits until the caller's context cancels it.
func TestRunnerTransportTimeoutFaultFollowsTheCallersCancel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, faultReply(`"fault": "timeout",`))
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(30*time.Second, cancel)
		start := time.Now()
		response, err := transport.RoundTrip(selfRequest(ctx, t))
		if err == nil {
			_ = response.Body.Close()
		}
		if !errors.Is(err, context.Canceled) || time.Since(start) != 30*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}

// TestRunnerTransportTimeoutFaultIsCutByTheSDKTimer drives a real client
// through the timeout fault with its own request timeout, no manual cancel, so
// the SDK's timer ends the attempt and the call raises its typed timeout.
func TestRunnerTransportTimeoutFaultIsCutByTheSDKTimer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, faultReply(`"fault": "timeout",`))
		options := []alsoasked.ClientOption{
			alsoasked.WithBaseURL("http://127.0.0.1/s/self/v1.1"),
			alsoasked.WithHTTPClient(&http.Client{Transport: transport}),
			alsoasked.WithRequestTimeout(2 * time.Second),
			alsoasked.WithMaxRetries(0),
		}
		options = append(options, alsoasked.SeamOptions(alsoasked.RunnerSeams{OnAttempt: transport.setLimit})...)
		client, err := alsoasked.NewClient(sandboxKey, options...)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = client.GetAccount(t.Context())
		if _, ok := errors.AsType[*alsoasked.APITimeoutError](err); !ok || time.Since(start) != 2*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}

// TestRunnerTransportKeepsLimitsPerAttempt proves that two attempts with
// different limits keep their own: the limit is attached to the request's
// context, not one shared field the later attempt can overwrite.
func TestRunnerTransportKeepsLimitsPerAttempt(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		exchange := func(id string, limit float64) string {
			return `{"id": "` + id + `", "request": {"method": "GET", "path": "/account", "query": {}, "body": null,` +
				` "timeToHeaders": ` + strconv.FormatFloat(limit, 'f', -1, 64) + `}, "reply": {"status": 200}}`
		}
		transport := selfTransport(t, exchange("x1", 2)+","+exchange("x2", 5))
		ctx1, cancel1 := context.WithCancel(t.Context())
		defer cancel1()
		ctx2, cancel2 := context.WithCancel(t.Context())
		defer cancel2()
		req1, req2 := selfRequest(ctx1, t), selfRequest(ctx2, t)
		transport.setLimit(req1, 2*time.Second)
		transport.setLimit(req2, 5*time.Second)
		selfSend(t, transport, req1)
		selfSend(t, transport, req2)
		requests := transport.requests()
		if len(requests) != 2 {
			t.Fatalf("requests = %v", requests)
		}
		if got, _ := asFloat(asObject(requests[0])["timeToHeaders"]); got != 2 {
			t.Errorf("first timeToHeaders = %v", got)
		}
		if got, _ := asFloat(asObject(requests[1])["timeToHeaders"]); got != 5 {
			t.Errorf("second timeToHeaders = %v", got)
		}
	})
}

// TestRunnerTransportDelaysTheHeaders proves delayHeaders on the virtual clock.
func TestRunnerTransportDelaysTheHeaders(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, faultReply(`"delayHeaders": 2,`))
		start := time.Now()
		selfSend(t, transport, selfRequest(t.Context(), t))
		if time.Since(start) != 2*time.Second {
			t.Errorf("the headers took %v", time.Since(start))
		}
	})
}

// TestRunnerTransportTruncatesTheBody proves the truncated-body fault.
func TestRunnerTransportTruncatesTheBody(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, faultReply(`"fault": "truncated-body",`))
		response, err := transport.RoundTrip(selfRequest(t.Context(), t))
		if err != nil {
			t.Fatal(err)
		}
		body, err := bodyOf(response)
		if !errors.Is(err, io.ErrUnexpectedEOF) || len(body) != len(`{"id":"a"}`)/2 {
			t.Errorf("body %q, %v", body, err)
		}
	})
}

// TestRunnerTransportPausesTheBody proves bodyGap, and that a cancel cuts it.
func TestRunnerTransportPausesTheBody(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, faultReply(`"bodyGap": 5,`))
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(2*time.Second, cancel)
		response, err := transport.RoundTrip(selfRequest(ctx, t))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = bodyOf(response)
		if !errors.Is(err, context.Canceled) || time.Since(start) != 2*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}

// TestRunnerTransportLanes proves lane matching: keyed requests take lanes
// in order and keep them, and a keyless poll takes the lane with its method
// and path.
func TestRunnerTransportLanes(t *testing.T) {
	t.Parallel()
	exchange := func(id string, lane int, method, path string) string {
		return `{"id": "` + id + `", "lane": ` + strconv.Itoa(lane) + `, "request": {"method": "` + method +
			`", "path": "` + path + `", "query": {}, "body": null}, "reply": {"status": 200}}`
	}
	script := strings.Join([]string{
		exchange("a1", 1, "POST", "/search"), exchange("a2", 1, "GET", "/search/aaa"),
		exchange("b1", 2, "POST", "/search"), exchange("b2", 2, "GET", "/search/bbb"),
	}, ",")
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, script)
		send := func(method, path, key string) {
			req, err := http.NewRequestWithContext(t.Context(), method, "http://127.0.0.1/s/self/v1.1"+path, http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			if key != "" {
				req.Header.Set("Idempotency-Key", key)
			}
			selfSend(t, transport, req)
		}
		send("POST", "/search", "k1")
		send("POST", "/search", "k2")
		send("GET", "/search/bbb", "")
		send("GET", "/search/aaa", "")
		var exchanges []string
		for _, raw := range transport.requests() {
			exchanges = append(exchanges, asString(asObject(raw)["exchange"]))
		}
		if got := strings.Join(exchanges, ","); got != "a1,b1,b2,a2" {
			t.Errorf("exchanges = %s", got)
		}
		if transport.laneByKey["k1"] != 1 || transport.laneByKey["k2"] != 2 {
			t.Errorf("lanes = %v", transport.laneByKey)
		}
		if requests := transport.requests(); asObject(requests[1])["laneStartedAt"] == nil {
			t.Errorf("a lane request has no laneStartedAt: %s", show(requests[1]))
		}
	})
}

// TestRunnerManualClock proves the socket pass's clock: timers fire in
// order during a sleep, a sleep cut by its context returns at the cut, and
// the timer slack adds to a positive sleep.
func TestRunnerManualClock(t *testing.T) {
	t.Parallel()
	clock := newManualClock(time.Unix(defaultClockStart, 0), 500*time.Millisecond)
	var fired []string
	clock.afterFunc(2*time.Second, func() { fired = append(fired, "two") })
	clock.afterFunc(time.Second, func() { fired = append(fired, "one") })
	stop := clock.afterFunc(time.Second, func() { fired = append(fired, "stopped") })
	stop()
	if err := clock.sleep(t.Context(), 3*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fired, ","); got != "one,two" {
		t.Errorf("fired %q", got)
	}
	if got := clock.elapsed(); got != 3500*time.Millisecond {
		t.Errorf("elapsed %v", got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	clock.afterFunc(time.Second, cancel)
	err := clock.sleep(ctx, 10*time.Second)
	if !errors.Is(err, context.Canceled) || clock.elapsed() != 4500*time.Millisecond {
		t.Errorf("cut sleep: %v at %v", err, clock.elapsed())
	}
}

// TestRunnerDurationsUseTheRunnersOwnArithmetic proves the seconds to
// Duration conversion.
func TestRunnerDurationsUseTheRunnersOwnArithmetic(t *testing.T) {
	t.Parallel()
	duration, ok := durationArg(selfScenario(t, `{"seconds": 7.5}`))
	if !ok || duration != 7500*time.Millisecond {
		t.Errorf("7.5 s = %v, %v", duration, ok)
	}
	if got := rfc3339(time.Unix(defaultClockStart, 125_999_999)); got != "2026-12-01T12:00:00.125Z" {
		t.Errorf("rfc3339 = %s", got)
	}
	if got := rfc3339(time.Unix(defaultClockStart, 500_000_000)); got != "2026-12-01T12:00:00.5Z" {
		t.Errorf("rfc3339 = %s", got)
	}
}
