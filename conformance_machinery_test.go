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

// accountExchange is a GET /account exchange whose request expectations the
// SDK's default request meets.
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
	transport, err := newScriptedTransport(scenario, "/s/self/v1.1", sandboxKey, time.Now())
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

// TestRunnerTransportAnswersAndChecks proves the in-process transport on a
// request that meets its expectations.
func TestRunnerTransportAnswersAndChecks(t *testing.T) {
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
		if problems := transport.problems(); len(problems) != 0 {
			t.Errorf("a correct request had problems: %v", problems)
		}
	})
}

// TestRunnerTransportFindsEachProblem feeds the transport requests that each
// break one expectation, and checks the failure names it first.
func TestRunnerTransportFindsEachProblem(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		change func(*http.Request)
		want   string
	}{
		"method":         {func(r *http.Request) { r.Method = http.MethodDelete }, "method DELETE != GET"},
		"path":           {func(r *http.Request) { r.URL.Path = "/s/self/v1.1/other" }, "path /other != /account"},
		"query":          {func(r *http.Request) { r.URL.RawQuery = "x=1" }, "query"},
		"forbidden":      {func(r *http.Request) { r.Header.Set("Content-Type", "x") }, "forbidden header Content-Type"},
		"missing":        {func(r *http.Request) { r.Header.Del("Accept") }, "missing header Accept"},
		"repeated":       {func(r *http.Request) { r.Header.Add("Accept", "application/json") }, "header Accept was sent 2 times"},
		"another casing": {func(r *http.Request) { r.Header["accept"] = []string{"application/json"} }, "header Accept was sent 2 times"},
		"wrong key":      {func(r *http.Request) { r.Header.Set("X-Api-Key", "other") }, "header X-Api-Key isn't the scenario's API key"},
		"pattern":        {func(r *http.Request) { r.Header.Set("User-Agent", "curl/8") }, "header User-Agent"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				transport := selfTransport(t, accountExchange)
				req := selfRequest(t.Context(), t)
				test.change(req)
				selfSend(t, transport, req)
				problems := transport.problems()
				if len(problems) == 0 || !strings.HasPrefix(problems[0], test.want) {
					t.Errorf("problems = %v, want one that opens with %q", problems, test.want)
				}
			})
		})
	}
}

// TestRunnerTransportRefusesMalformedHeaderExpectationsAndTrailingBodyData
// proves malformed required-header shapes and a body with trailing data fail
// instead of constraining nothing.
func TestRunnerTransportRefusesMalformedHeaderExpectationsAndTrailingBodyData(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		badHeader := strings.Replace(accountExchange, `"Accept": "application/json"`,
			`"Accept": {"bogus": "x"}`, 1)
		transport := selfTransport(t, badHeader)
		selfSend(t, transport, selfRequest(t.Context(), t))
		if problems := strings.Join(transport.problems(), "|"); !strings.Contains(problems, "header Accept expectation has unknown key bogus") {
			t.Errorf("problems = %q", problems)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		exchange := `{"id":"x1","request":{"method":"POST","path":"/search","query":{},` +
			`"body":{"json":{"terms":["a"]}},"headers":{"required":{},"forbidden":[],"exactlyOnce":[]}},` +
			`"reply":{"status":200}}`
		transport := selfTransport(t, exchange)
		req := selfRequest(t.Context(), t)
		req.Method, req.Body = http.MethodPost, io.NopCloser(strings.NewReader(`{"terms":["a"]}garbage`))
		req.ContentLength = int64(len(`{"terms":["a"]}garbage`))
		selfSend(t, transport, req)
		if problems := strings.Join(transport.problems(), "|"); !strings.Contains(problems, "body isn't UTF-8 JSON") {
			t.Errorf("problems = %q", problems)
		}
	})
	for _, text := range []string{`{} {}`, `{}x`, `{}[]`} {
		if _, err := decodeJSON([]byte(text)); err == nil {
			t.Errorf("decodeJSON accepted trailing data in %q", text)
		}
	}
}

// TestRunnerTransportReportsUnexpectedAndUnconsumed covers the two ends of a
// script.
func TestRunnerTransportReportsUnexpectedAndUnconsumed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := selfTransport(t, accountExchange)
		if got := transport.remaining(); got != 1 {
			t.Fatalf("remaining = %d", got)
		}
		problems := strings.Join(transport.problems(), "|")
		if !strings.Contains(problems, "unconsumed exchanges: x1") {
			t.Errorf("problems = %q", problems)
		}
		for range 2 {
			selfSend(t, transport, selfRequest(t.Context(), t))
		}
		if problems := strings.Join(transport.problems(), "|"); !strings.Contains(problems, "unexpected request GET /s/self/v1.1/account") {
			t.Errorf("problems = %q", problems)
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
		if problems := transport.problems(); len(problems) != 0 {
			t.Errorf("problems = %v", problems)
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
		if problems := transport.problems(); len(problems) != 0 {
			t.Errorf("problems = %v", problems)
		}
		if transport.laneByKey["k1"] != 1 || transport.laneByKey["k2"] != 2 {
			t.Errorf("lanes = %v", transport.laneByKey)
		}
	})
}

// TestRunnerJSONEqualFollowsTheRequestTypes proves the body comparison:
// number fields compare by value, integer fields only as integer tokens.
func TestRunnerJSONEqualFollowsTheRequestTypes(t *testing.T) {
	t.Parallel()
	types := map[string]string{"/depth": "integer", "/latitude": "number"}
	parse := func(text string) any {
		value, err := decodeJSON([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	cases := []struct {
		actual, expected string
		want             bool
	}{
		{`{"latitude": 0}`, `{"latitude": 0.0}`, true},
		{`{"depth": 2}`, `{"depth": 2}`, true},
		{`{"depth": 2.0}`, `{"depth": 2}`, false},
		{`{"other": 2.0}`, `{"other": 2}`, false},
		{`{"a": true}`, `{"a": 1}`, false},
		{`{"a": [1, 2]}`, `{"a": [1, 2]}`, true},
		{`{"a": 1, "b": 2}`, `{"a": 1}`, false},
	}
	for _, test := range cases {
		if got := jsonEqual(parse(test.actual), parse(test.expected), "", types); got != test.want {
			t.Errorf("jsonEqual(%s, %s) = %v", test.actual, test.expected, got)
		}
	}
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
