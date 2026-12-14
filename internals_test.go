package alsoasked

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// TestRetryAfterGrammar checks that retry after grammar.
func TestRetryAfterGrammar(t *testing.T) {
	t.Parallel()
	local := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	const imf = "Tue, 01 Dec 2026 12:00:10 GMT"
	cases := []struct {
		name   string
		header http.Header
		want   time.Duration
		ok     bool
	}{
		{"seconds", http.Header{"Retry-After": {"5"}}, 5 * time.Second, true},
		{"zero", http.Header{"Retry-After": {"0"}}, 0, true},
		{"leading zeros", http.Header{"Retry-After": {"007"}}, 7 * time.Second, true},
		{"all zeros", http.Header{"Retry-After": {"0000"}}, 0, true},
		{"a very long number", http.Header{"Retry-After": {"99999999999999999999999999"}}, maxRetryAfter, true},
		{"one past a year", http.Header{"Retry-After": {"31536001"}}, maxRetryAfter, true},
		{"a year", http.Header{"Retry-After": {"31536000"}}, maxRetryAfter, true},
		{"a plus sign", http.Header{"Retry-After": {"+5"}}, 0, false},
		{"a hex prefix", http.Header{"Retry-After": {"0x5"}}, 0, false},
		{"an exponent", http.Header{"Retry-After": {"1e3"}}, 0, false},
		{"a fraction", http.Header{"Retry-After": {"5.5"}}, 0, false},
		{"a separator", http.Header{"Retry-After": {"1_000"}}, 0, false},
		{"a space", http.Header{"Retry-After": {" 5"}}, 0, false},
		{"empty", http.Header{"Retry-After": {""}}, 0, false},
		{"repeated", http.Header{"Retry-After": {"5", "5"}}, 0, false},
		{"missing", http.Header{}, 0, false},
		{"a date against Date", http.Header{"Retry-After": {imf}, "Date": {"Tue, 01 Dec 2026 12:00:00 GMT"}}, 10 * time.Second, true},
		{"a date against Date 5s ahead", http.Header{"Retry-After": {imf}, "Date": {"Tue, 01 Dec 2026 12:00:05 GMT"}}, 5 * time.Second, true},
		{"a date against the clock", http.Header{"Retry-After": {imf}}, 10 * time.Second, true},
		{"a date against a bad Date", http.Header{"Retry-After": {imf}, "Date": {"yesterday"}}, 10 * time.Second, true},
		{"a date against an obsolete Date", http.Header{"Retry-After": {imf}, "Date": {"Tuesday, 01-Dec-26 12:00:00 GMT"}}, 10 * time.Second, true},
		{"a date in the past", http.Header{"Retry-After": {"Tue, 01 Dec 2026 11:00:00 GMT"}}, 0, true},
		{"a date past a year", http.Header{"Retry-After": {"Tue, 01 Dec 2037 12:00:00 GMT"}}, maxRetryAfter, true},
		{"the wrong weekday", http.Header{"Retry-After": {"Wed, 01 Dec 2026 12:00:10 GMT"}}, 0, false},
		{"a date that doesn't exist", http.Header{"Retry-After": {"Sat, 31 Feb 2026 12:00:10 GMT"}}, 0, false},
		{"a 25th hour", http.Header{"Retry-After": {"Tue, 01 Dec 2026 25:00:10 GMT"}}, 0, false},
		{"an RFC 850 date", http.Header{"Retry-After": {"Tuesday, 01-Dec-26 12:00:10 GMT"}}, 0, false},
		{"an asctime date", http.Header{"Retry-After": {"Tue Dec  1 12:00:10 2026"}}, 0, false},
		{"a zone", http.Header{"Retry-After": {"Tue, 01 Dec 2026 12:00:10 UTC"}}, 0, false},
		{"the case of the header", http.Header{"retry-after": {"3"}}, 3 * time.Second, true},
	}
	for _, tc := range cases {
		got, ok := parseRetryAfter(&reply{header: tc.header}, local)
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: got %v, %v; want %v, %v", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// TestResponseMetaDropsUnusableHeaders checks that response meta drops
// unusable headers.
func TestResponseMetaDropsUnusableHeaders(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		header    http.Header
		credits   bool
		rateLimit bool
	}{
		{"all good", http.Header{"X-Alsoasked-Credits": {"9"}, "X-Ratelimit-Limit": {"1"}, "X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"1796126700"}}, true, true},
		{"credits beyond 2^53", http.Header{"X-Alsoasked-Credits": {"9007199254740992"}}, false, false},
		{"credits at 2^53-1", http.Header{"X-Alsoasked-Credits": {"9007199254740991"}}, true, false},
		{"credits negative", http.Header{"X-Alsoasked-Credits": {"-1"}}, false, false},
		{"credits with a fraction", http.Header{"X-Alsoasked-Credits": {"1.5"}}, false, false},
		{"credits repeated", http.Header{"X-Alsoasked-Credits": {"1", "1"}}, false, false},
		{"credits overflowing", http.Header{"X-Alsoasked-Credits": {"99999999999999999999999"}}, false, false},
		{"a reset past 9999", http.Header{"X-Ratelimit-Limit": {"1"}, "X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"253402300800"}}, false, false},
		{"a reset at 9999", http.Header{"X-Ratelimit-Limit": {"1"}, "X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"253402300799"}}, false, true},
		{"a missing limit", http.Header{"X-Ratelimit-Remaining": {"0"}, "X-Ratelimit-Reset": {"1"}}, false, false},
		{"a bad remaining", http.Header{"X-Ratelimit-Limit": {"1"}, "X-Ratelimit-Remaining": {"x"}, "X-Ratelimit-Reset": {"1"}}, false, false},
	}
	for _, tc := range cases {
		meta := (&reply{header: tc.header}).responseMeta("", false)
		if (meta.Credits != nil) != tc.credits || (meta.RateLimit != nil) != tc.rateLimit {
			t.Errorf("%s: meta = %+v", tc.name, meta)
		}
	}
	ids := (&reply{header: http.Header{"X-Request-Id": {"a", "b"}, "Cf-Ray": {"a,b"}}}).responseMeta("", false)
	if ids.RequestID != "" || ids.RayID != "" {
		t.Errorf("repeated or joined identifiers count as missing: %+v", ids)
	}
	for value, want := range map[string]bool{"true": true, "True": true, "1": false, "yes": false, "": false, "false": false} {
		if got := isReplayed(&reply{header: http.Header{"Idempotent-Replayed": {value}}}); got != want {
			t.Errorf("Idempotent-Replayed %q = %v", value, got)
		}
	}
	if !isReplayed(&reply{header: http.Header{"Idempotent-Replayed": {" \tTRUE\t "}}}) {
		t.Error("the value isn't trimmed of spaces and tabs")
	}
}

// TestTimestampsDecodeOnlyFromRFC3339 checks that timestamps decode only
// from R F C3339.
func TestTimestampsDecodeOnlyFromRFC3339(t *testing.T) {
	t.Parallel()
	utc := func(y, mo, d, h, mi, s, ns int) time.Time {
		return time.Date(y, time.Month(mo), d, h, mi, s, ns, time.UTC)
	}
	valid := map[string]time.Time{
		"2026-12-01T12:00:00Z":              utc(2026, 12, 1, 12, 0, 0, 0),
		"2026-12-01t12:00:00z":              utc(2026, 12, 1, 12, 0, 0, 0),
		"2026-12-01T17:30:00+05:30":         utc(2026, 12, 1, 12, 0, 0, 0),
		"2026-12-01T04:00:00-08:00":         utc(2026, 12, 1, 12, 0, 0, 0),
		"2026-12-01T12:00:00.5Z":            utc(2026, 12, 1, 12, 0, 0, 500_000_000),
		"2026-12-01T12:00:00.123456789999Z": utc(2026, 12, 1, 12, 0, 0, 123_456_789),
		"2024-02-29T23:59:59+00:00":         utc(2024, 2, 29, 23, 59, 59, 0),
		"2026-12-01T00:30:00+01:00":         utc(2026, 11, 30, 23, 30, 0, 0),
	}
	for text, want := range valid {
		got, ok := parseTimestamp(text)
		if !ok || !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("%q: got %v, %v", text, got, ok)
		}
	}
	for _, text := range []string{
		"", "2026-12-01", "2026-12-01 12:00:00Z", "2026-12-01T12:00:00", "Tue, 01 Dec 2026 12:00:00 GMT",
		"2026-02-30T00:00:00Z", "2025-02-29T00:00:00Z", "2026-13-01T00:00:00Z", "2026-00-01T00:00:00Z",
		"2026-12-01T24:00:00Z", "2026-12-01T12:60:00Z", "2026-12-01T12:00:60Z", "2026-12-01T12:00:00+24:00",
		"0000-12-01T12:00:00Z", "2026-12-01T12:00:00.Z", "2026-12-01T12:00:00+0530", "1796126400",
		"2026-12-01T12:00:00+01:60", "2026-12-01T12:00:00+01:99", "2026-12-01T12:00:00-00:60",
	} {
		if got, ok := parseTimestamp(text); ok {
			t.Errorf("%q decoded to %v", text, got)
		}
	}
	if _, ok := parseTimestamp(12.5); ok {
		t.Error("a number decoded as a timestamp")
	}
}

// TestDecodingIsLenient checks that decoding is lenient.
func TestDecodingIsLenient(t *testing.T) {
	t.Parallel()
	wire := mustParseJSON(t, `{"id":"s1","language":null,"region":7,"status":"weird","deleted":"yes","depth":2.0,"cached":null,
		"created_at":"nonsense","updated_at":5,"unknown":{"a":1},"latitude":51.5,"longitude":null,
		"queries":[{"term":"a","status":null,"results":null,"language_fallback":"x"},{"term":4,"results":[{"position":[1,"x",2.0],
		"results":null,"ai_overview_hrefs":null}]}]}`)
	search, err := decodeSearch(wire, nil)
	if err != nil {
		t.Fatal(err)
	}
	if search.Language != nil || search.Region != nil || search.Status == nil || *search.Status != "weird" || search.Deleted ||
		search.Depth == nil || *search.Depth != 2 || search.Cached != nil || search.Coordinates != nil ||
		!search.CreatedAt.Equal(epoch()) || !search.UpdatedAt.Equal(epoch()) || search.CachedAt != nil {
		t.Errorf("search = %+v", search)
	}
	if !search.IsComplete() {
		t.Error("an unknown status with queries should be complete")
	}
	first, second := search.Queries[0], search.Queries[1]
	if first.Status != "" || first.Results == nil || first.LanguageFallback != nil || second.Term != "" {
		t.Errorf("queries = %+v", search.Queries)
	}
	result := second.Results[0]
	if len(result.Position) != 3 || result.Position[1] != 0 || result.Position[2] != 2 ||
		result.AiOverviewHrefs == nil || result.Results == nil || result.AnswerExcerpt != nil {
		t.Errorf("result = %+v", result)
	}

	for _, bad := range []string{`{}`, `{"id":null}`, `{"id":1}`, `[]`, `"x"`} {
		if _, decodeErr := decodeSearch(mustParseJSON(t, bad), nil); !errors.Is(decodeErr, errDecode) {
			t.Errorf("%s: err = %v", bad, decodeErr)
		}
	}
	if _, pageErr := decodePage(mustParseJSON(t, `{"results":[{"id":"a"},{"name":"x"}]}`), nil); !errors.Is(pageErr, errDecode) {
		t.Errorf("an item without id: %v", pageErr)
	}
	page, err := decodePage(mustParseJSON(t, `{"results":null,"total":"9"}`), nil)
	if err != nil || len(page.Results) != 0 || page.Total != 0 || page.Page != 0 {
		t.Errorf("page = %+v, err = %v", page, err)
	}
	account, err := decodeAccount(mustParseJSON(t, `{"id":"a","credits":null,"web_credits":1.0,"api_credits":9007199254740993}`), nil)
	if err != nil || account.Credits != 0 || account.PlanCredits != 1 || account.PayAsYouGoCredits != 9007199254740993 {
		t.Errorf("account = %+v, err = %v", account, err)
	}
}

func mustParseJSON(t *testing.T, text string) any {
	t.Helper()
	value, err := parseJSON([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

// TestParseJSONRefusesWhatIsNotJSONText checks that parse J S O N refuses
// what is not J S O N text.
func TestParseJSONRefusesWhatIsNotJSONText(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"empty": "", "BOM": "\xEF\xBB\xBF{}", "trailing data": "{} {}", "trailing garbage": "{}x",
		"invalid UTF-8": "{\"a\":\"\xff\"}", "truncated": `{"a":`,
	} {
		if _, err := parseJSON([]byte(body)); !errors.Is(err, errDecode) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := parseJSON([]byte(" \n{\"a\":1}\n")); err != nil {
		t.Error(err)
	}
}

// TestIsCompleteFollowsTheStatus checks that is complete follows the status.
func TestIsCompleteFollowsTheStatus(t *testing.T) {
	t.Parallel()
	status := func(s SearchStatus) *SearchStatus { return &s }
	cases := []struct {
		search Search
		want   bool
	}{
		{Search{Status: status(SearchStatusSuccess)}, true},
		{Search{Status: status(SearchStatusNoResults)}, true},
		{Search{Status: status(SearchStatusError)}, true},
		{Search{Status: status(SearchStatusRunning), queriesSent: true}, false},
		{Search{Status: status(SearchStatusQueueing), queriesSent: true}, false},
		{Search{Status: status(SearchStatusPending), queriesSent: true}, false},
		{Search{Status: status(SearchStatusFetching), queriesSent: true}, false},
		{Search{Status: status("new-status"), queriesSent: true}, true},
		{Search{Status: status("new-status")}, false},
		{Search{queriesSent: true}, true},
		{Search{}, false},
	}
	for _, tc := range cases {
		if got := tc.search.IsComplete(); got != tc.want {
			t.Errorf("%+v: IsComplete = %v", tc.search, got)
		}
	}
}

// TestResultsDepthFirstIsPreOrderAndStopsEarly checks that results depth
// first is pre order and stops early.
func TestResultsDepthFirstIsPreOrderAndStopsEarly(t *testing.T) {
	t.Parallel()
	tree := func(name string, children ...Result) Result { return Result{Question: name, Results: children} }
	search := &Search{Queries: []Query{
		{Results: []Result{tree("a", tree("a1", tree("a1x")), tree("a2")), tree("b")}},
		{Results: []Result{tree("c")}},
	}}
	var names []string
	for result := range search.ResultsDepthFirst() {
		names = append(names, result.Question)
	}
	if got := strings.Join(names, " "); got != "a a1 a1x a2 b c" {
		t.Errorf("search order = %s", got)
	}
	names = nil
	for result := range search.Queries[0].Results[0].ResultsDepthFirst() {
		names = append(names, result.Question)
	}
	if got := strings.Join(names, " "); got != "a1 a1x a2" {
		t.Errorf("result order = %s", got)
	}
	count := 0
	for range search.ResultsDepthFirst() {
		count++
		if count == 2 {
			break
		}
	}
	for range search.Queries[0].ResultsDepthFirst() {
		break
	}
	if count != 2 {
		t.Errorf("count = %d", count)
	}
}

// TestBackoffAndConflictDelays checks that backoff and conflict delays.
func TestBackoffAndConflictDelays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		retry int
		draw  float64
		want  time.Duration
	}{
		{1, 0, 500 * time.Millisecond},
		{1, 0.5, 750 * time.Millisecond},
		{2, 0, time.Second},
		{3, 0, 2 * time.Second},
		{4, 0, 4 * time.Second},
		{5, 0, 4 * time.Second},
		{10, 0.5, 6 * time.Second},
		{1000, 0, 4 * time.Second},
	} {
		if got := backoff(tc.retry, tc.draw); got != tc.want {
			t.Errorf("backoff(%d, %v) = %v, want %v", tc.retry, tc.draw, got, tc.want)
		}
	}
	five := 5 * time.Second
	for _, tc := range []struct {
		retryAfter *time.Duration
		attempt    int
		want       time.Duration
	}{
		{nil, 1, time.Second},
		{nil, 2, 2 * time.Second},
		{&five, 1, five},
		{&five, 2, 10 * time.Second},
		{&five, 4, conflictIntervalCap},
		{nil, 100, conflictIntervalCap},
		{new(time.Duration), 1, time.Second},
	} {
		if got := conflictDelay(tc.retryAfter, tc.attempt); got != tc.want {
			t.Errorf("conflictDelay(%v, %d) = %v, want %v", tc.retryAfter, tc.attempt, got, tc.want)
		}
	}
}

// TestClassifyFollowsTheRetryTable checks that classify follows the retry
// table.
func TestClassifyFollowsTheRetryTable(t *testing.T) {
	t.Parallel()
	zero := func() float64 { return 0 }
	sec := func(n int) *time.Duration { d := time.Duration(n) * time.Second; return &d }
	base := classification{maxRetryWait: 60 * time.Second, retryNumber: 1, conflictAttempt: 1}
	with := func(f func(*classification)) classification {
		c := base
		f(&c)
		return c
	}
	cases := []struct {
		name      string
		in        classification
		kind      actionKind
		ambiguous bool
		conflict  bool
		limited   bool
	}{
		{"200", with(func(c *classification) { c.status = 200 }), actionDone, false, false, false},
		{"301", with(func(c *classification) { c.status = 301 }), actionRaise, false, false, false},
		{"400", with(func(c *classification) { c.status = 400 }), actionRaise, false, false, false},
		{"404", with(func(c *classification) { c.status = 404 }), actionRaise, false, false, false},
		{"422", with(func(c *classification) { c.status = 422 }), actionRaise, false, false, false},
		{"GET 500", with(func(c *classification) { c.status = 500 }), actionRetry, false, false, false},
		{"POST 503", with(func(c *classification) { c.status, c.isPost = 503, true }), actionRetry, true, false, false},
		{"POST typed 500", with(func(c *classification) { c.status, c.isPost, c.typedStatus = 500, true, "internal_server" }), actionRetry, false, false, false},
		{"525", with(func(c *classification) { c.status = 525 }), actionRaise, false, false, false},
		{"526", with(func(c *classification) { c.status, c.isPost = 526, true }), actionRaise, false, false, false},
		{"429 within the wait", with(func(c *classification) { c.status, c.retryAfter = 429, sec(60) }), actionRetry, false, false, true},
		{"429 beyond the wait", with(func(c *classification) { c.status, c.retryAfter = 429, sec(61) }), actionRaise, false, false, false},
		{"429 beyond the wait in a poll", with(func(c *classification) { c.status, c.retryAfter, c.poll = 429, sec(600), true }), actionRetry, false, false, true},
		{"429 without Retry-After", with(func(c *classification) { c.status = 429 }), actionRetry, false, false, true},
		{"typed POST 409", with(func(c *classification) { c.status, c.isPost, c.typedStatus = 409, true, "idempotency_key_in_progress" }), actionRetry, true, true, false},
		{"untyped POST 409", with(func(c *classification) { c.status, c.isPost = 409, true }), actionRaise, false, false, false},
		{"typed GET 409", with(func(c *classification) { c.status, c.typedStatus = 409, "idempotency_key_in_progress" }), actionRaise, false, false, false},
	}
	for _, tc := range cases {
		got := classify(tc.in, zero)
		if got.kind != tc.kind || got.ambiguous != tc.ambiguous || got.conflict != tc.conflict || got.rateLimited != tc.limited {
			t.Errorf("%s: %+v", tc.name, got)
		}
	}
	wait := classify(with(func(c *classification) { c.status, c.retryAfter = 429, sec(2) }), func() float64 { return 0.5 })
	if got := wait.delay(); got != 2500*time.Millisecond {
		t.Errorf("a 429 sleeps %v", got)
	}
}

// TestBoundedDelayCutsAtTheEarliestBound checks that bounded delay cuts at
// the earliest bound.
func TestBoundedDelayCutsAtTheEarliestBound(t *testing.T) {
	t.Parallel()
	clock := &stepClock{current: time.Unix(0, 0)}
	in := func(d time.Duration) *bound { return newBound(clock.now, d) }
	if sleep, cut := boundedDelay(5*time.Second, in(10*time.Second), nil); sleep != 5*time.Second || cut {
		t.Errorf("sleep = %v, cut = %v", sleep, cut)
	}
	if sleep, cut := boundedDelay(5*time.Second, in(10*time.Second), in(3*time.Second)); sleep != 3*time.Second || !cut {
		t.Errorf("sleep = %v, cut = %v", sleep, cut)
	}
	if sleep, cut := boundedDelay(5*time.Second, in(5*time.Second)); sleep != 5*time.Second || !cut {
		t.Errorf("a sleep ending at the bound is cut: sleep = %v, cut = %v", sleep, cut)
	}
	if sleep, cut := boundedDelay(5*time.Second, nil, nil); sleep != 5*time.Second || cut {
		t.Errorf("no bounds: sleep = %v, cut = %v", sleep, cut)
	}
	expired := in(0)
	if !expired.expired() || (*bound)(nil).expired() {
		t.Error("expiry")
	}
}

// stepClock is a clock that moves only when a test moves it.
type stepClock struct {
	current time.Time
}

func (c *stepClock) now() time.Time { return c.current }

// TestEveryJitterDrawIsForASleptRetry checks that every jitter draw is for A
// slept retry.
func TestEveryJitterDrawIsForASleptRetry(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		draws := 0
		s := zeroJitter()
		s.random = func() float64 { draws++; return 0 }
		stack := &fakeStack{script: []reply0{{status: 500}, {status: 500}, {status: 500}}}
		_, err := newUnitClient(t, stack, withSeams(s)).GetAccount(t.Context())
		if err == nil || draws != 2 || len(stack.seen()) != 3 {
			t.Errorf("err = %v, draws = %d", err, draws)
		}
		// A non-retryable status draws nothing.
		draws = 0
		stack = &fakeStack{script: []reply0{{status: 404}}}
		if _, err = newUnitClient(t, stack, withSeams(s)).GetAccount(t.Context()); err == nil || draws != 0 {
			t.Errorf("err = %v, draws = %d", err, draws)
		}
	})
}

// TestNoErrorOrClientFormLeaksTheKey checks that no error or client form
// leaks the key.
func TestNoErrorOrClientFormLeaksTheKey(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		t.Helper()
		boom := errors.New("connection reset")
		runs := map[string]struct {
			script []reply0
			call   func(*Client) error
		}{
			"api error": {
				[]reply0{jsonReply(http.StatusNotFound, `{"status":"not_found","message":"No."}`)},
				func(c *Client) error { _, err := c.GetSearch(t.Context(), "abc"); return err },
			},
			"connection": {
				[]reply0{{err: boom}, {err: boom}, {err: boom}},
				func(c *Client) error { _, err := c.GetAccount(t.Context()); return err },
			},
			"outcome unknown": {
				[]reply0{{err: boom}, {err: boom}, {err: boom}},
				func(c *Client) error { _, err := c.StartSearch(t.Context(), []string{"a"}, nil); return err },
			},
			"unexpected": {
				[]reply0{jsonReply(http.StatusOK, "nope")},
				func(c *Client) error { _, err := c.GetAccount(t.Context()); return err },
			},
			"timeout": {
				[]reply0{{delay: time.Hour}},
				func(c *Client) error {
					ctx, cancel := context.WithTimeout(t.Context(), time.Second)
					defer cancel()
					_, err := c.GetAccount(ctx)
					return err
				},
			},
			"wait": {
				[]reply0{jsonReply(http.StatusOK, runningSearchBody)},
				func(c *Client) error { _, err := c.WaitForSearch(t.Context(), "abc", WithWaitTimeout(0)); return err },
			},
			"invalid": {nil, func(c *Client) error { _, err := c.GetSearch(t.Context(), "a b"); return err }},
		}
		for name, run := range runs {
			stack := &fakeStack{script: run.script}
			client := newUnitClient(t, stack)
			err := run.call(client)
			if err == nil {
				t.Errorf("%s: no error", name)
				continue
			}
			for _, form := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
				if text := fmt.Sprintf(form, err); strings.Contains(text, sandboxKey) {
					t.Errorf("%s: %s leaks the key", name, form)
				}
			}
			for _, form := range []string{"%v", "%+v", "%#v", "%s"} {
				if text := fmt.Sprintf(form, client); strings.Contains(text, sandboxKey) {
					t.Errorf("the client's %s leaks the key: %s", form, text)
				}
			}
		}
	})
}

// TestAccountFormatsWithoutEmailOrName checks that account formats without
// email or name.
func TestAccountFormatsWithoutEmailOrName(t *testing.T) {
	t.Parallel()
	account := Account{
		ID: "acc1", Name: "Mantis Toboggan", Email: "mantis@example.com", PlanType: PlanTypePro, Credits: 110,
		PlanCredits: 100, PayAsYouGoCredits: 10,
	}
	var logged strings.Builder
	slog.New(slog.NewTextHandler(&logged, nil)).Info("got", slog.Any("account", account), slog.Any("pointer", &account))
	values := map[string]any{
		"pointer": &account, "value": account, "slice": []Account{account}, "pointer slice": []*Account{&account},
		"struct field": struct{ A Account }{account}, "map": map[string]Account{"a": account},
	}
	for name, value := range values {
		for _, form := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x"} {
			text := fmt.Sprintf(form, value)
			if strings.Contains(text, "Mantis") || strings.Contains(text, "mantis@") || !strings.Contains(text, "acc1") {
				t.Errorf("%s %s = %s", name, form, text)
			}
		}
	}
	if text := logged.String(); strings.Contains(text, "Mantis") || strings.Contains(text, "mantis@") || !strings.Contains(text, "acc1") {
		t.Errorf("slog text handler: %s", text)
	}
	var none *Account
	if got := fmt.Sprintf("%v", none); got != "<nil>" {
		t.Errorf("a nil account = %s", got)
	}
}

// TestErrorTypesAreNotComparableToEachOtherByTheirCause checks that error
// types are not comparable to each other by their cause.
func TestErrorTypesAreNotComparableToEachOtherByTheirCause(t *testing.T) {
	t.Parallel()
	unknown := &SearchOutcomeUnknownError{Cause: &APIError{StatusCode: 500, Type: "internal_server"}}
	if errors.Is(unknown, ErrServer) || unknown.Unwrap() != nil {
		t.Error("the cause is in the chain")
	}
	deadline := &SearchOutcomeUnknownError{ctxErr: context.DeadlineExceeded}
	canceled := &SearchOutcomeUnknownError{ctxErr: context.Canceled}
	if !errors.Is(deadline, context.DeadlineExceeded) || errors.Is(deadline, context.Canceled) ||
		!errors.Is(canceled, context.Canceled) || errors.Is(canceled, context.DeadlineExceeded) {
		t.Error("the context errors are wrong")
	}
	timeout := &APITimeoutError{APIConnectionError: APIConnectionError{cause: context.DeadlineExceeded}}
	if !errors.Is(timeout, context.DeadlineExceeded) {
		t.Error("an APITimeoutError doesn't reach its cause")
	}
	if _, ok := errors.AsType[*APIConnectionError](timeout); !ok {
		t.Error("an APITimeoutError doesn't match *APIConnectionError")
	}
}

// TestRequestSuffixForms checks that request suffix forms.
func TestRequestSuffixForms(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 12, 0, 1, 500_000_000, time.UTC)
	sent := at.Add(-time.Second)
	now := at.Add(time.Hour)
	cases := []struct {
		id   requestIdentity
		want string
	}{
		{requestIdentity{requestIDs: []string{"a", "b"}, method: "GET", path: "/account"}, " Request IDs: a, b."},
		{
			requestIdentity{rayIDs: []string{"r1", "r2"}, method: "GET", path: "/account", lastResponseAt: at},
			" No request ID; Ray ID r2, last response at 2026-12-01T12:00:01Z, GET /account.",
		},
		{
			requestIdentity{method: "POST", path: "/search", lastResponseAt: at},
			" No request ID; last response at 2026-12-01T12:00:01Z, POST /search.",
		},
		{
			requestIdentity{method: "DELETE", path: "/search/x", lastAttemptAt: sent},
			" No response; last attempt sent at 2026-12-01T12:00:00Z, DELETE /search/x.",
		},
		{requestIdentity{method: "GET", path: "/account"}, " No response; last attempt sent at 2026-12-01T13:00:01Z, GET /account."},
	}
	for _, tc := range cases {
		if got := requestSuffix(&tc.id, now); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	if got := attemptsPhrase(1); got != "1 attempt" {
		t.Error(got)
	}
	if got := bodyExcerpt([]byte(strings.Repeat("é", 600))); len([]rune(got)) != 500 {
		t.Errorf("excerpt has %d code points", len([]rune(got)))
	}
	if got := bodyExcerpt([]byte("a\xffb")); got != "a\ufffdb" {
		t.Errorf("excerpt = %q", got)
	}
}
