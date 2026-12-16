package alsoasked_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// scriptedExchange is one scripted exchange of a scenario and what the
// transport saw of it.
type scriptedExchange struct {
	id      string
	step    string
	lane    int
	request jsonObject
	reply   jsonObject
	// dateOffset is the virtual time the reply's Date reports, since the scenario start.
	dateOffset time.Duration
	consumed   bool
	key        string
	failures   []string
}

// loggedRequest is a request as the transport saw it, for the trace.
type loggedRequest struct {
	request string
	at      time.Time
	lane    int
}

// scriptedTransport is the in-process transport: it answers each request
// from the scenario's exchanges on the virtual clock of a synctest bubble
// and checks everything the socket pass checks on the wire.
type scriptedTransport struct {
	apiKey       string
	basePath     string
	start        time.Time
	serverOffset time.Duration
	// resolve gives the value a binding names, once the step that produces it has run.
	resolve func(ref string) (any, bool)
	// lenient skips the windows and the time-to-headers limit, which only the
	// in-process pass checks, as the mock server does.
	lenient bool

	mu         sync.Mutex
	exchanges  []*scriptedExchange
	unexpected []string
	log        []loggedRequest
	laneByKey  map[string]int
	laneStart  map[int]time.Time
	origin     time.Time
	// limits holds the time-to-headers limit the SDK reported for each
	// attempt, keyed by the request's context so concurrent attempts keep
	// their own limits.
	limits map[context.Context]time.Duration
}

// newScriptedTransport builds the transport of a scenario run. origin is
// the virtual time the scenario started, which windows count from.
func newScriptedTransport(scenario jsonObject, basePath, apiKey string, origin time.Time) (*scriptedTransport, error) {
	start, err := startOf(scenario)
	if err != nil {
		return nil, err
	}
	offset, _ := asFloat(asObject(scenario["clock"])["serverOffset"])
	transport := &scriptedTransport{
		apiKey: apiKey, basePath: basePath, start: start, serverOffset: secondsOf(offset),
		laneByKey: map[string]int{}, laneStart: map[int]time.Time{}, origin: origin,
		limits: map[context.Context]time.Duration{},
	}
	var dateOffset time.Duration
	for _, item := range asList(scenario["exchanges"]) {
		spec := asObject(item)
		request := asObject(spec["request"])
		if window := asList(request["window"]); len(window) == 2 {
			seconds, _ := asFloat(window[0])
			dateOffset = secondsOf(seconds)
		}
		lane, _ := asInt(spec["lane"])
		transport.exchanges = append(transport.exchanges, &scriptedExchange{
			id: asString(spec["id"]), step: asString(spec["step"]), lane: lane,
			request: request, reply: asObject(spec["reply"]), dateOffset: dateOffset,
		})
	}
	return transport, nil
}

// setLimit records the time-to-headers limit of the attempt that is
// starting, attached to its request context.
func (s *scriptedTransport) setLimit(req *http.Request, limit time.Duration) {
	s.mu.Lock()
	s.limits[req.Context()] = limit
	s.mu.Unlock()
}

// remaining counts the exchanges nothing consumed.
func (s *scriptedTransport) remaining() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, exchange := range s.exchanges {
		if !exchange.consumed {
			count++
		}
	}
	return count
}

// problems lists what the run left wrong: an unconsumed exchange, a failed
// request check and a request the script doesn't expect.
func (s *scriptedTransport) problems() []string {
	failures, unconsumed := s.verdict()
	if len(unconsumed) > 0 {
		failures = append(failures, "unconsumed exchanges: "+strings.Join(unconsumed, ", "))
	}
	return failures
}

// verdict lists the failed request checks and the requests the script doesn't
// expect, and the ids of the exchanges nothing consumed.
func (s *scriptedTransport) verdict() (failures, unconsumed []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, exchange := range s.exchanges {
		failures = append(failures, exchange.failures...)
		if !exchange.consumed {
			unconsumed = append(unconsumed, exchange.id)
		}
	}
	for _, text := range s.unexpected {
		failures = append(failures, "unexpected request "+text)
	}
	return failures, unconsumed
}

// keysOf returns the Idempotency-Key of each exchange with an id in ids.
func (s *scriptedTransport) keysOf(ids []string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var keys []string
	for _, exchange := range s.exchanges {
		for _, id := range ids {
			if exchange.id == id {
				keys = append(keys, exchange.key)
			}
		}
	}
	return keys
}

// pickExchange chooses the exchange a request answers, as the mock server
// does (Session.next_exchange): in order, except lanes, where a keyed
// request takes the next free lane and keeps it, and a request without a key
// takes the lane whose next exchange has its method and path. The caller
// holds the lock.
func (s *scriptedTransport) pickExchange(method, path, key string) *scriptedExchange {
	if lane, ok := s.laneByKey[key]; ok && key != "" {
		return s.laneHead(lane)
	}
	var pending []*scriptedExchange
	for _, exchange := range s.exchanges {
		if !exchange.consumed {
			pending = append(pending, exchange)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	head := pending[0]
	switch {
	case head.lane != 0 && key != "":
		return s.takeFreeLane(pending, key)
	case head.lane != 0:
		if found := laneByPath(pending, method, path); found != nil {
			return found
		}
		return head
	default:
		return head
	}
}

// laneHead is the next unconsumed exchange of a lane.
func (s *scriptedTransport) laneHead(lane int) *scriptedExchange {
	for _, exchange := range s.exchanges {
		if exchange.lane == lane && !exchange.consumed {
			return exchange
		}
	}
	return nil
}

// takeFreeLane binds the key to the first lane no key holds.
func (s *scriptedTransport) takeFreeLane(pending []*scriptedExchange, key string) *scriptedExchange {
	used := map[int]bool{}
	for _, lane := range s.laneByKey {
		used[lane] = true
	}
	for _, exchange := range pending {
		if exchange.lane != 0 && !used[exchange.lane] {
			s.laneByKey[key] = exchange.lane
			return exchange
		}
	}
	return nil
}

// laneByPath is the head of the lane whose next request has the method and
// path.
func laneByPath(pending []*scriptedExchange, method, path string) *scriptedExchange {
	seen := map[int]bool{}
	for _, exchange := range pending {
		if exchange.lane == 0 || seen[exchange.lane] {
			continue
		}
		seen[exchange.lane] = true
		if asString(exchange.request["method"]) == method && asString(exchange.request["path"]) == path {
			return exchange
		}
	}
	return nil
}

// RoundTrip answers a request from the script.
func (s *scriptedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	path := strings.TrimPrefix(req.URL.Path, s.basePath)
	if !strings.HasPrefix(req.URL.Path, s.basePath) {
		path = req.URL.Path
	}
	key := firstHeader(req.Header, "Idempotency-Key")

	s.mu.Lock()
	exchange := s.pickExchange(req.Method, path, key)
	if exchange == nil {
		s.unexpected = append(s.unexpected, req.Method+" "+req.URL.Path)
		s.mu.Unlock()
		return plainResponse(req, http.StatusTeapot, `{"message":"unexpected request"}`), nil
	}
	exchange.consumed = true
	now := time.Now()
	if exchange.lane != 0 {
		if _, started := s.laneStart[exchange.lane]; !started {
			s.laneStart[exchange.lane] = now
		}
	}
	s.log = append(s.log, loggedRequest{request: traceRequest(req.Method, path, req.URL.Query().Encode()), at: now, lane: exchange.lane})
	laneOrigin := s.origin
	if exchange.lane != 0 {
		laneOrigin = s.laneStart[exchange.lane]
	}
	limit := s.limits[req.Context()]
	delete(s.limits, req.Context())
	s.mu.Unlock()

	problems := s.check(exchange, req, path, body, now.Sub(laneOrigin), limit)
	s.mu.Lock()
	exchange.key = key
	exchange.failures = append(exchange.failures, problems...)
	s.mu.Unlock()
	return s.reply(req, exchange, limit)
}

// traceRequest writes a request as the trace does: the method, the path
// after the base URL and the query with its keys sorted, which is how a
// parsed query encodes.
func traceRequest(method, path, encodedQuery string) string {
	if encodedQuery == "" {
		return method + " " + path
	}
	return method + " " + path + "?" + encodedQuery
}

// plainResponse builds a small JSON response.
func plainResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), StatusCode: status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)), Request: req,
	}
}

// headerValues lists every value of every header whose name matches
// without case.
func headerValues(header http.Header, name string) []string {
	var values []string
	for key, list := range header {
		if strings.EqualFold(key, name) {
			values = append(values, list...)
		}
	}
	return values
}

// headerFromPairs builds headers from ordered [name, value] pairs; a name
// that repeats keeps every value.
func headerFromPairs(pairs any) http.Header {
	header := http.Header{}
	for _, item := range asList(pairs) {
		pair := asList(item)
		if len(pair) == 2 {
			header.Add(asString(pair[0]), asString(pair[1]))
		}
	}
	return header
}

func firstHeader(header http.Header, name string) string {
	if values := headerValues(header, name); len(values) > 0 {
		return values[0]
	}
	return ""
}

// check compares a request with its exchange's expectations and returns the
// failures. Each reason opens with the key it fails on, which the negative
// controls need.
func (s *scriptedTransport) check(
	exchange *scriptedExchange, req *http.Request, path string, body []byte,
	elapsed, limit time.Duration,
) []string {
	expected := exchange.request
	var out []string
	if want := asString(expected["method"]); req.Method != want {
		out = append(out, fmt.Sprintf("method %s != %s", req.Method, want))
	}
	if want := asString(expected["path"]); path != want {
		out = append(out, fmt.Sprintf("path %s != %s", path, want))
	}
	out = append(out, checkQuery(req, asObject(expected["query"]))...)
	out = append(out, s.checkHeaders(exchange, req, asObject(expected["headers"]))...)
	out = append(out, checkBody(body, expected)...)
	out = append(out, s.checkKeyRelation(exchange, firstHeader(req.Header, "Idempotency-Key"), expected)...)
	if s.lenient {
		return out
	}
	out = append(out, checkWindow(expected, elapsed)...)
	if want, ok := asFloat(expected["timeToHeaders"]); ok {
		if got := limit.Seconds(); limit == 0 || math.Abs(got-want) > 0.05 {
			out = append(out, fmt.Sprintf("timeToHeaders %s != %s", formatSeconds(limit), show(expected["timeToHeaders"])))
		}
	}
	return out
}

// checkQuery compares the exact query: an absent expectation is an empty
// one, and a repeated name never matches.
func checkQuery(req *http.Request, want jsonObject) []string {
	query := req.URL.Query()
	ok := !strings.Contains(req.URL.RawQuery, ";") && len(query) == len(want)
	for name, value := range want {
		values := query[name]
		if len(values) != 1 || values[0] != asString(value) {
			ok = false
		}
	}
	if ok {
		return nil
	}
	return []string{fmt.Sprintf("query %q != %s", req.URL.RawQuery, show(want))}
}

func checkWindow(expected jsonObject, elapsed time.Duration) []string {
	window := asList(expected["window"])
	if len(window) != 2 {
		return nil
	}
	low, _ := asFloat(window[0])
	high, _ := asFloat(window[1])
	const slack = time.Microsecond
	if elapsed < secondsOf(low)-slack || elapsed > secondsOf(high)+slack {
		return []string{fmt.Sprintf("window: request at %s outside %s..%s", formatSeconds(elapsed), show(window[0]), show(window[1]))}
	}
	return nil
}

// checkKeyRelation checks sameIdempotencyKeyAs against the earlier exchange.
func (s *scriptedTransport) checkKeyRelation(exchange *scriptedExchange, key string, expected jsonObject) []string {
	same := asString(expected["sameIdempotencyKeyAs"])
	if same == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.exchanges {
		if other.id == same {
			if other != exchange && other.consumed && other.key == key {
				return nil
			}
			break
		}
	}
	return []string{fmt.Sprintf("Idempotency-Key differs from exchange %s's", same)}
}

// checkHeaders checks the required, forbidden and exactly-once headers.
func (s *scriptedTransport) checkHeaders(exchange *scriptedExchange, req *http.Request, headers jsonObject) []string {
	var out []string
	required := asObject(headers["required"])
	for _, name := range sortedKeys(required) {
		values := headerValues(req.Header, name)
		switch {
		case len(values) == 0:
			out = append(out, "missing header "+name)
		case len(values) > 1:
			// A repeated required header fails whatever its first value is.
			out = append(out, fmt.Sprintf("header %s was sent %d times, expected exactly once", name, len(values)))
		default:
			out = append(out, s.headerProblem(exchange, name, values[0], required[name])...)
		}
	}
	for _, name := range asStrings(headers["forbidden"]) {
		if len(headerValues(req.Header, name)) > 0 {
			out = append(out, "forbidden header "+name)
		}
	}
	out = append(out, checkExactlyOnceHeaders(req.Header, headers["exactlyOnce"])...)
	return out
}

// checkExactlyOnceHeaders checks that each named header is sent exactly once.
func checkExactlyOnceHeaders(header http.Header, wanted any) []string {
	var out []string
	for _, name := range asStrings(wanted) {
		if count := len(headerValues(header, name)); count != 1 {
			out = append(out, fmt.Sprintf("header %s was sent %d times, expected exactly once", name, count))
		}
	}
	return out
}

// checkUUID4Value returns why a header value isn't a lowercase UUID v4.
func checkUUID4Value(name, value string) string {
	if uuid4Pattern.MatchString(value) {
		return ""
	}
	return fmt.Sprintf("header %s %q isn't a lowercase UUID v4", name, value)
}

// checkUUID4Header checks that a named header is sent once as a lowercase
// UUID v4.
func checkUUID4Header(header http.Header, name string) string {
	values := headerValues(header, name)
	if len(values) != 1 {
		return fmt.Sprintf("header %s was sent %d times, expected exactly once", name, len(values))
	}
	return checkUUID4Value(name, values[0])
}

// headerProblem checks one required header's single value. A malformed
// expectation fails rather than constraining nothing.
func (s *scriptedTransport) headerProblem(_ *scriptedExchange, name, actual string, wanted any) []string {
	if text, ok := wanted.(string); ok {
		return s.literalHeaderProblem(name, actual, text)
	}
	object := asObject(wanted)
	if object == nil {
		return []string{fmt.Sprintf("header %s expectation %s isn't a string, $ref, mediaType or pattern", name, show(wanted))}
	}
	for key := range object {
		if key != "$ref" && key != "mediaType" && key != "pattern" {
			return []string{fmt.Sprintf("header %s expectation has unknown key %s", name, key)}
		}
	}
	if len(object) != 1 {
		return []string{fmt.Sprintf("header %s expectation %s has no single $ref, mediaType or pattern", name, show(object))}
	}
	switch {
	case has(object, "$ref"):
		return s.boundHeaderProblem(name, actual, asString(object["$ref"]))
	case has(object, "mediaType"):
		media := strings.ToLower(strings.TrimSpace(strings.SplitN(actual, ";", 2)[0]))
		if want := strings.ToLower(asString(object["mediaType"])); media != want {
			return []string{fmt.Sprintf("header %s has media type %q, expected %s", name, media, want)}
		}
	case has(object, "pattern"):
		pattern, err := regexp.Compile(asString(object["pattern"]))
		if err != nil {
			return []string{fmt.Sprintf("header %s pattern %q: %v", name, asString(object["pattern"]), err)}
		}
		if !pattern.MatchString(actual) {
			return []string{fmt.Sprintf("header %s %q doesn't match %s", name, s.redact(actual), asString(object["pattern"]))}
		}
	}
	return nil
}

func (s *scriptedTransport) literalHeaderProblem(name, actual, wanted string) []string {
	switch wanted {
	case "$any":
		return nil
	case "$uuid4":
		if problem := checkUUID4Value(name, actual); problem != "" {
			return []string{problem}
		}
		return nil
	case "$apiKey", "$sandboxKey":
		want := s.apiKey
		if wanted == "$sandboxKey" {
			want = sandboxKey
		}
		if actual != want {
			return []string{fmt.Sprintf("header %s isn't the scenario's API key (%d characters sent)", name, len(actual))}
		}
		return nil
	}
	if actual != wanted {
		return []string{fmt.Sprintf("header %s has %q, expected %q", name, s.redact(actual), wanted)}
	}
	return nil
}

func (s *scriptedTransport) boundHeaderProblem(name, actual, ref string) []string {
	if s.resolve == nil {
		return nil
	}
	value, ok := s.resolve(ref)
	if !ok {
		return []string{fmt.Sprintf("header %s binding %s names a value no step produced", name, ref)}
	}
	if want, isString := value.(string); !isString || want != actual {
		return []string{fmt.Sprintf("header %s has %q, expected the value of %s", name, s.redact(actual), ref)}
	}
	return nil
}

// redact hides the API key in a failure.
func (s *scriptedTransport) redact(text string) string {
	if s.apiKey == "" {
		return text
	}
	return strings.ReplaceAll(text, s.apiKey, "<api key>")
}

// checkBody compares the request body with the exchange's expectation.
func checkBody(body []byte, expected jsonObject) []string {
	want, ok := expected["body"]
	if !ok {
		return nil
	}
	if want == nil {
		if len(body) > 0 {
			return []string{"body: a body was sent where none was expected"}
		}
		return nil
	}
	actual, err := decodeJSON(body)
	if err != nil || !utf8.Valid(body) {
		return []string{"body isn't UTF-8 JSON"}
	}
	types, err := requestTypes()
	if err != nil {
		return []string{err.Error()}
	}
	expectedJSON := asObject(want)["json"]
	if !jsonEqual(actual, expectedJSON, "", types) {
		return []string{fmt.Sprintf("body %s != %s", show(actual), show(expectedJSON))}
	}
	return nil
}

// requestTypes reads the JSON type of each request body field from
// spec/requests.json.
var requestTypes = sync.OnceValues(func() (map[string]string, error) {
	raw, err := readJSONFile(filepath.Join(conformanceDir, "spec", "requests.json"))
	if err != nil {
		return nil, err
	}
	types := map[string]string{}
	for _, operation := range asObject(asObject(raw)["operations"]) {
		for pointer, kind := range asObject(asObject(operation)["body"]) {
			types[pointer] = asString(kind)
		}
	}
	return types, nil
})

// jsonEqual compares parsed JSON. Key order doesn't matter. Where the
// request manifest says number, numbers compare by value; where it says
// integer, both must be integer tokens; elsewhere 2 and 2.0 differ
// (mock/server.py json_equal).
func jsonEqual(actual, expected any, pointer string, types map[string]string) bool {
	switch want := expected.(type) {
	case bool:
		got, ok := actual.(bool)
		return ok && got == want
	case json.Number:
		got, ok := actual.(json.Number)
		return ok && numberTokensEqual(got, want, types[pointer])
	case jsonObject:
		return objectsEqual(actual, want, pointer, types)
	case []any:
		return listsEqual(actual, want, pointer, types)
	default:
		return actual == expected
	}
}

func objectsEqual(actual any, want jsonObject, pointer string, types map[string]string) bool {
	got, ok := actual.(jsonObject)
	if !ok || len(got) != len(want) {
		return false
	}
	for key, item := range want {
		other, present := got[key]
		if !present || !jsonEqual(other, item, pointer+"/"+key, types) {
			return false
		}
	}
	return true
}

func listsEqual(actual any, want []any, pointer string, types map[string]string) bool {
	got, ok := actual.([]any)
	if !ok || len(got) != len(want) {
		return false
	}
	for index, item := range want {
		if !jsonEqual(got[index], item, pointer+"/*", types) {
			return false
		}
	}
	return true
}

func numberTokensEqual(got, want json.Number, kind string) bool {
	gotValue, gotErr := got.Float64()
	wantValue, wantErr := want.Float64()
	if gotErr != nil || wantErr != nil || gotValue != wantValue {
		return false
	}
	if kind == "number" {
		return true
	}
	return isIntegerLiteral(got) == isIntegerLiteral(want)
}

// reply builds the scripted reply: its fault, delay, headers and body.
func (s *scriptedTransport) reply(req *http.Request, exchange *scriptedExchange, limit time.Duration) (*http.Response, error) {
	reply := exchange.reply
	ctx := req.Context()
	switch asString(reply["fault"]) {
	case "timeout":
		// The SDK's own timer ends the attempt; the extra hour is a safety net against a deadlock.
		wait := limit
		if want, ok := asFloat(exchange.request["timeToHeaders"]); ok && limit == 0 {
			wait = secondsOf(want)
		}
		if err := waitFor(ctx, wait+time.Hour); err != nil {
			return nil, err
		}
		return nil, errors.New("conformance: scripted timeout was never cut by the SDK")
	case "reset-before-write", "reset-after-write":
		return nil, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	case "bad-encoding", "short-encoded-body":
		return nil, fmt.Errorf("conformance: fault %s runs only through the mock server", asString(reply["fault"]))
	}
	if delay, _ := asFloat(reply["delayHeaders"]); delay > 0 {
		if err := waitFor(ctx, secondsOf(delay)); err != nil {
			return nil, err
		}
	}
	body, err := replyBody(reply)
	if err != nil {
		return nil, err
	}
	status := 200
	if value, ok := asInt(reply["status"]); ok {
		status = value
	}
	header := s.replyHeader(exchange, status, len(body))
	response := &http.Response{
		Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), StatusCode: status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: header, Request: req,
		ContentLength: int64(len(body)),
	}
	gap, _ := asFloat(reply["bodyGap"])
	scripted := &scriptedBody{
		ctx: ctx, data: body, gapAt: -1, truncateAt: -1, closed: make(chan struct{}),
	}
	if gap > 0 && len(body) > 0 {
		scripted.gapAt, scripted.gap = len(body)/2, secondsOf(gap)
	}
	if asString(reply["fault"]) == "truncated-body" {
		scripted.truncateAt = len(body) / 2
	}
	if status == http.StatusNoContent || len(body) == 0 {
		response.Body = http.NoBody
		return response, nil
	}
	response.Body = scripted
	return response, nil
}

// replyHeader builds the response header: the scripted pairs, the Date the
// mock server would send, and a Content-Length.
func (s *scriptedTransport) replyHeader(exchange *scriptedExchange, status, length int) http.Header {
	reply := exchange.reply
	header := http.Header{}
	omitted := map[string]bool{}
	for _, name := range asStrings(reply["omitHeaders"]) {
		omitted[strings.ToLower(name)] = true
	}
	dateSet := false
	for _, item := range asList(reply["headers"]) {
		pair := asList(item)
		if len(pair) != 2 {
			continue
		}
		name := asString(pair[0])
		header.Add(name, asString(pair[1]))
		dateSet = dateSet || strings.EqualFold(name, "Date")
	}
	if !dateSet && !omitted["date"] {
		moment := s.start.Add(s.serverOffset + exchange.dateOffset)
		header.Set("Date", moment.UTC().Format(http.TimeFormat))
	}
	if status != http.StatusNoContent && header.Get("Content-Length") == "" {
		header.Set("Content-Length", strconv.Itoa(length))
	}
	return header
}

// waitFor sleeps on the virtual clock until d has passed or ctx ends.
func waitFor(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("conformance: %w", context.Cause(ctx))
	case <-timer.C:
		return nil
	}
}

// scriptedBody is a response body that streams on the virtual clock: it
// can pause once mid-body (bodyGap) or end early with an unexpected EOF.
type scriptedBody struct {
	ctx        context.Context //nolint:containedctx // The body reads under the request's context, as net/http's does.
	data       []byte
	pos        int
	gapAt      int
	gap        time.Duration
	gapped     bool
	truncateAt int
	closeOnce  sync.Once
	closed     chan struct{}
}

// Read returns the next bytes, pausing and failing as the scripted reply
// says.
func (b *scriptedBody) Read(p []byte) (int, error) {
	select {
	case <-b.closed:
		return 0, errors.New("http: read on closed response body")
	default:
	}
	if err := b.ctx.Err(); err != nil {
		return 0, fmt.Errorf("conformance: %w", context.Cause(b.ctx))
	}
	if b.gapAt >= 0 && b.pos == b.gapAt && !b.gapped {
		b.gapped = true
		timer := time.NewTimer(b.gap)
		defer timer.Stop()
		select {
		case <-b.ctx.Done():
			return 0, fmt.Errorf("conformance: %w", context.Cause(b.ctx))
		case <-b.closed:
			return 0, errors.New("http: read on closed response body")
		case <-timer.C:
		}
	}
	end := len(b.data)
	switch {
	case b.truncateAt >= 0:
		end = b.truncateAt
	case b.gapAt >= 0 && !b.gapped:
		end = b.gapAt
	}
	if b.pos >= end {
		if b.truncateAt >= 0 {
			return 0, io.ErrUnexpectedEOF
		}
		return 0, io.EOF
	}
	n := copy(p, b.data[b.pos:end])
	b.pos += n
	return n, nil
}

// Close ends the body.
func (b *scriptedBody) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return nil
}

// bodyOf reads a body for tests of the transport itself.
func bodyOf(response *http.Response) ([]byte, error) {
	var buffer bytes.Buffer
	_, err := io.Copy(&buffer, response.Body)
	_ = response.Body.Close()
	return buffer.Bytes(), err
}
