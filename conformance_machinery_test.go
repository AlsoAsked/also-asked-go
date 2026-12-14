package alsoasked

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
)

// cfSelfScenario builds a scenario from JSON text for the tests of the
// runner itself.
func cfSelfScenario(t *testing.T, text string) cfJSONObject {
	t.Helper()
	value, err := cfDecodeJSON([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return cfAsObject(value)
}

// cfAccountExchange is a GET /account exchange whose request expectations the
// SDK's default request meets.
const cfAccountExchange = `{
  "id": "x1", "step": "s1",
  "request": {"method": "GET", "path": "/account", "query": {}, "body": null,
    "headers": {"required": {"Accept": "application/json", "X-Api-Key": "$apiKey",
      "User-Agent": {"pattern": "^also-asked-go/[^ ]+ \\([^ /()]+/[^ ()]+\\)$"}},
      "forbidden": ["Content-Encoding", "X-Request-Id", "Idempotency-Key", "Content-Type"]}},
  "reply": {"status": 200, "headers": [["Content-Type", "application/json"]], "body": {"json": {"id": "a"}}}
}`

// cfSelfRequest builds the request an SDK sends for GET /account.
func cfSelfRequest(ctx context.Context, t *testing.T) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1/s/self/v1.1/account", http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "also-asked-go/0.0.0 (go/1.27)")
	req.Header.Set("X-Api-Key", cfSandboxKey)
	return req
}

// cfSelfTransport builds a transport over exchanges.
func cfSelfTransport(t *testing.T, exchanges string) *cfScriptedTransport {
	t.Helper()
	scenario := cfSelfScenario(t, `{"clock": {"start": "2026-12-01T12:00:00Z", "serverOffset": 0}, "exchanges": [`+exchanges+`]}`)
	transport, err := cfNewScriptedTransport(scenario, "/s/self/v1.1", cfSandboxKey, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return transport
}

// cfSelfSend sends a request through the transport and drops the response.
func cfSelfSend(t *testing.T, transport *cfScriptedTransport, req *http.Request) {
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
		if err := cfWaitFor(t.Context(), time.Until(time.Unix(cfDefaultClockStart, 0))); err != nil {
			t.Fatal(err)
		}
		transport := cfSelfTransport(t, cfAccountExchange)
		response, err := transport.RoundTrip(cfSelfRequest(t.Context(), t))
		if err != nil {
			t.Fatal(err)
		}
		body, err := cfBodyOf(response)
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
				transport := cfSelfTransport(t, cfAccountExchange)
				req := cfSelfRequest(t.Context(), t)
				test.change(req)
				cfSelfSend(t, transport, req)
				problems := transport.problems()
				if len(problems) == 0 || !strings.HasPrefix(problems[0], test.want) {
					t.Errorf("problems = %v, want one that opens with %q", problems, test.want)
				}
			})
		})
	}
}

// TestRunnerTransportReportsUnexpectedAndUnconsumed covers the two ends of a
// script.
func TestRunnerTransportReportsUnexpectedAndUnconsumed(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := cfSelfTransport(t, cfAccountExchange)
		if got := transport.remaining(); got != 1 {
			t.Fatalf("remaining = %d", got)
		}
		problems := strings.Join(transport.problems(), "|")
		if !strings.Contains(problems, "unconsumed exchanges: x1") {
			t.Errorf("problems = %q", problems)
		}
		for range 2 {
			cfSelfSend(t, transport, cfSelfRequest(t.Context(), t))
		}
		if problems := strings.Join(transport.problems(), "|"); !strings.Contains(problems, "unexpected request GET /s/self/v1.1/account") {
			t.Errorf("problems = %q", problems)
		}
	})
}

// cfFaultReply is the account exchange with extra reply fields.
func cfFaultReply(extra string) string {
	return strings.Replace(cfAccountExchange, `"reply": {"status": 200,`, `"reply": {`+extra+`"status": 200,`, 1)
}

// TestRunnerTransportResetsTheConnection proves the reset faults.
func TestRunnerTransportResetsTheConnection(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := cfSelfTransport(t, cfFaultReply(`"fault": "reset-after-write",`))
		response, err := transport.RoundTrip(cfSelfRequest(t.Context(), t))
		if err == nil {
			_ = response.Body.Close()
		}
		if !errors.Is(err, syscall.ECONNRESET) {
			t.Errorf("err = %v", err)
		}
	})
}

// TestRunnerTransportTimesOutWhenTheSDKCancels proves the timeout fault: it
// waits for the SDK's own timer.
func TestRunnerTransportTimesOutWhenTheSDKCancels(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := cfSelfTransport(t, cfFaultReply(`"fault": "timeout",`))
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(30*time.Second, cancel)
		start := time.Now()
		response, err := transport.RoundTrip(cfSelfRequest(ctx, t))
		if err == nil {
			_ = response.Body.Close()
		}
		if !errors.Is(err, context.Canceled) || time.Since(start) != 30*time.Second {
			t.Errorf("err = %v after %v", err, time.Since(start))
		}
	})
}

// TestRunnerTransportDelaysTheHeaders proves delayHeaders on the virtual clock.
func TestRunnerTransportDelaysTheHeaders(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := cfSelfTransport(t, cfFaultReply(`"delayHeaders": 2,`))
		start := time.Now()
		cfSelfSend(t, transport, cfSelfRequest(t.Context(), t))
		if time.Since(start) != 2*time.Second {
			t.Errorf("the headers took %v", time.Since(start))
		}
	})
}

// TestRunnerTransportTruncatesTheBody proves the truncated-body fault.
func TestRunnerTransportTruncatesTheBody(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := cfSelfTransport(t, cfFaultReply(`"fault": "truncated-body",`))
		response, err := transport.RoundTrip(cfSelfRequest(t.Context(), t))
		if err != nil {
			t.Fatal(err)
		}
		body, err := cfBodyOf(response)
		if !errors.Is(err, io.ErrUnexpectedEOF) || len(body) != len(`{"id":"a"}`)/2 {
			t.Errorf("body %q, %v", body, err)
		}
	})
}

// TestRunnerTransportPausesTheBody proves bodyGap, and that a cancel cuts it.
func TestRunnerTransportPausesTheBody(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		transport := cfSelfTransport(t, cfFaultReply(`"bodyGap": 5,`))
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(2*time.Second, cancel)
		response, err := transport.RoundTrip(cfSelfRequest(ctx, t))
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		_, err = cfBodyOf(response)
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
		transport := cfSelfTransport(t, script)
		send := func(method, path, key string) {
			req, err := http.NewRequestWithContext(t.Context(), method, "http://127.0.0.1/s/self/v1.1"+path, http.NoBody)
			if err != nil {
				t.Fatal(err)
			}
			if key != "" {
				req.Header.Set("Idempotency-Key", key)
			}
			cfSelfSend(t, transport, req)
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
		value, err := cfDecodeJSON([]byte(text))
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
		if got := cfJSONEqual(parse(test.actual), parse(test.expected), "", types); got != test.want {
			t.Errorf("cfJSONEqual(%s, %s) = %v", test.actual, test.expected, got)
		}
	}
}

// TestRunnerManualClock proves the socket pass's clock: timers fire in
// order during a sleep, a sleep cut by its context returns at the cut, and
// the timer slack adds to a positive sleep.
func TestRunnerManualClock(t *testing.T) {
	t.Parallel()
	clock := cfNewManualClock(time.Unix(cfDefaultClockStart, 0), 500*time.Millisecond)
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
	duration, ok := cfDurationArg(cfSelfScenario(t, `{"seconds": 7.5}`))
	if !ok || duration != 7500*time.Millisecond {
		t.Errorf("7.5 s = %v, %v", duration, ok)
	}
	if got := cfRfc3339(time.Unix(cfDefaultClockStart, 125_999_999)); got != "2026-12-01T12:00:00.125Z" {
		t.Errorf("cfRfc3339 = %s", got)
	}
	if got := cfRfc3339(time.Unix(cfDefaultClockStart, 500_000_000)); got != "2026-12-01T12:00:00.5Z" {
		t.Errorf("cfRfc3339 = %s", got)
	}
}
