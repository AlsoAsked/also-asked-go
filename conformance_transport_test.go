package alsoasked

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

// cfScriptedExchange is one scripted exchange of a scenario and what the
// transport saw of it.
type cfScriptedExchange struct {
	id      string
	step    string
	lane    int
	request cfJSONObject
	reply   cfJSONObject
	// dateOffset is the virtual time the reply's Date reports, since the scenario start.
	dateOffset time.Duration
	consumed   bool
	key        string
	failures   []string
}

// cfLoggedRequest is a request as the transport saw it, for the trace.
type cfLoggedRequest struct {
	request string
	at      time.Time
	lane    int
}

// cfScriptedTransport is the in-process transport: it answers each request
// from the scenario's exchanges on the virtual clock of a synctest bubble
// and checks everything the socket pass checks on the wire.
type cfScriptedTransport struct {
	apiKey       string
	basePath     string
	start        time.Time
	serverOffset time.Duration
	// resolve gives the value a binding names, once the step that produces it has run.
	resolve func(ref string) (any, bool)

	mu         sync.Mutex
	exchanges  []*cfScriptedExchange
	unexpected []string
	log        []cfLoggedRequest
	laneByKey  map[string]int
	laneStart  map[int]time.Time
	origin     time.Time
	// limit is the time-to-headers limit the SDK reported for its latest attempt.
	limit time.Duration
}

// cfNewScriptedTransport builds the transport of a scenario run. origin is
// the virtual time the scenario started, which windows count from.
func cfNewScriptedTransport(scenario cfJSONObject, basePath, apiKey string, origin time.Time) (*cfScriptedTransport, error) {
	start, err := cfStartOf(scenario)
	if err != nil {
		return nil, err
	}
	offset, _ := cfAsFloat(cfAsObject(scenario["clock"])["serverOffset"])
	transport := &cfScriptedTransport{
		apiKey: apiKey, basePath: basePath, start: start, serverOffset: cfSecondsOf(offset),
		laneByKey: map[string]int{}, laneStart: map[int]time.Time{}, origin: origin,
	}
	var dateOffset time.Duration
	for _, item := range cfAsList(scenario["exchanges"]) {
		spec := cfAsObject(item)
		request := cfAsObject(spec["request"])
		if window := cfAsList(request["window"]); len(window) == 2 {
			seconds, _ := cfAsFloat(window[0])
			dateOffset = cfSecondsOf(seconds)
		}
		lane, _ := cfAsInt(spec["lane"])
		transport.exchanges = append(transport.exchanges, &cfScriptedExchange{
			id: cfAsString(spec["id"]), step: cfAsString(spec["step"]), lane: lane,
			request: request, reply: cfAsObject(spec["reply"]), dateOffset: dateOffset,
		})
	}
	return transport, nil
}

// setLimit records the time-to-headers limit of the attempt that is
// starting.
func (s *cfScriptedTransport) setLimit(limit time.Duration) {
	s.mu.Lock()
	s.limit = limit
	s.mu.Unlock()
}

// remaining counts the exchanges nothing consumed.
func (s *cfScriptedTransport) remaining() int {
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
func (s *cfScriptedTransport) problems() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, exchange := range s.exchanges {
		out = append(out, exchange.failures...)
	}
	for _, text := range s.unexpected {
		out = append(out, "unexpected request "+text)
	}
	var unconsumed []string
	for _, exchange := range s.exchanges {
		if !exchange.consumed {
			unconsumed = append(unconsumed, exchange.id)
		}
	}
	if len(unconsumed) > 0 {
		out = append(out, "unconsumed exchanges: "+strings.Join(unconsumed, ", "))
	}
	return out
}

// keysOf returns the Idempotency-Key of each exchange with an id in ids.
func (s *cfScriptedTransport) keysOf(ids []string) []string {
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
func (s *cfScriptedTransport) pickExchange(method, path, key string) *cfScriptedExchange {
	if lane, ok := s.laneByKey[key]; ok && key != "" {
		return s.laneHead(lane)
	}
	var pending []*cfScriptedExchange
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
func (s *cfScriptedTransport) laneHead(lane int) *cfScriptedExchange {
	for _, exchange := range s.exchanges {
		if exchange.lane == lane && !exchange.consumed {
			return exchange
		}
	}
	return nil
}

// takeFreeLane binds the key to the first lane no key holds.
func (s *cfScriptedTransport) takeFreeLane(pending []*cfScriptedExchange, key string) *cfScriptedExchange {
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
func laneByPath(pending []*cfScriptedExchange, method, path string) *cfScriptedExchange {
	seen := map[int]bool{}
	for _, exchange := range pending {
		if exchange.lane == 0 || seen[exchange.lane] {
			continue
		}
		seen[exchange.lane] = true
		if cfAsString(exchange.request["method"]) == method && cfAsString(exchange.request["path"]) == path {
			return exchange
		}
	}
	return nil
}

// RoundTrip answers a request from the script.
func (s *cfScriptedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		body, _ = io.ReadAll(req.Body)
		_ = req.Body.Close()
	}
	path := strings.TrimPrefix(req.URL.Path, s.basePath)
	if !strings.HasPrefix(req.URL.Path, s.basePath) {
		path = req.URL.Path
	}
	key := cfFirstHeader(req.Header, "Idempotency-Key")

	s.mu.Lock()
	exchange := s.pickExchange(req.Method, path, key)
	if exchange == nil {
		s.unexpected = append(s.unexpected, req.Method+" "+req.URL.Path)
		s.mu.Unlock()
		return cfPlainResponse(req, http.StatusTeapot, `{"message":"unexpected request"}`), nil
	}
	exchange.consumed = true
	now := time.Now()
	if exchange.lane != 0 {
		if _, started := s.laneStart[exchange.lane]; !started {
			s.laneStart[exchange.lane] = now
		}
	}
	s.log = append(s.log, cfLoggedRequest{request: cfTraceRequest(req.Method, path, req.URL.Query().Encode()), at: now, lane: exchange.lane})
	laneOrigin := s.origin
	if exchange.lane != 0 {
		laneOrigin = s.laneStart[exchange.lane]
	}
	limit := s.limit
	s.mu.Unlock()

	problems := s.check(exchange, req, path, body, now.Sub(laneOrigin), limit)
	s.mu.Lock()
	exchange.key = key
	exchange.failures = append(exchange.failures, problems...)
	s.mu.Unlock()
	return s.reply(req, exchange, limit)
}

// cfTraceRequest writes a request as the trace does: the method, the path
// after the base URL and the query with its keys sorted, which is how a
// parsed query encodes.
func cfTraceRequest(method, path, encodedQuery string) string {
	if encodedQuery == "" {
		return method + " " + path
	}
	return method + " " + path + "?" + encodedQuery
}

// cfPlainResponse builds a small JSON response.
func cfPlainResponse(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), StatusCode: status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header:        http.Header{"Content-Type": {"application/json"}},
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: int64(len(body)), Request: req,
	}
}

// cfHeaderValues lists every value of every header whose name matches
// without case.
func cfHeaderValues(header http.Header, name string) []string {
	var values []string
	for key, list := range header {
		if strings.EqualFold(key, name) {
			values = append(values, list...)
		}
	}
	return values
}

func cfFirstHeader(header http.Header, name string) string {
	if values := cfHeaderValues(header, name); len(values) > 0 {
		return values[0]
	}
	return ""
}

// check compares a request with its exchange's expectations and returns the
// failures. Each reason opens with the key it fails on, which the negative
// controls need.
func (s *cfScriptedTransport) check(
	exchange *cfScriptedExchange, req *http.Request, path string, body []byte,
	elapsed, limit time.Duration,
) []string {
	expected := exchange.request
	var out []string
	if want := cfAsString(expected["method"]); req.Method != want {
		out = append(out, fmt.Sprintf("method %s != %s", req.Method, want))
	}
	if want := cfAsString(expected["path"]); path != want {
		out = append(out, fmt.Sprintf("path %s != %s", path, want))
	}
	out = append(out, cfCheckQuery(req, cfAsObject(expected["query"]))...)
	out = append(out, s.checkHeaders(exchange, req, cfAsObject(expected["headers"]))...)
	out = append(out, cfCheckBody(body, expected)...)
	out = append(out, s.checkKeyRelation(exchange, cfFirstHeader(req.Header, "Idempotency-Key"), expected)...)
	out = append(out, cfCheckWindow(expected, elapsed)...)
	if want, ok := cfAsFloat(expected["timeToHeaders"]); ok {
		if got := limit.Seconds(); limit == 0 || math.Abs(got-want) > 0.05 {
			out = append(out, fmt.Sprintf("timeToHeaders %s != %s", cfFormatSeconds(limit), cfShow(expected["timeToHeaders"])))
		}
	}
	return out
}

// cfCheckQuery compares the exact query: an absent expectation is an empty
// one, and a repeated name never matches.
func cfCheckQuery(req *http.Request, want cfJSONObject) []string {
	query := req.URL.Query()
	ok := !strings.Contains(req.URL.RawQuery, ";") && len(query) == len(want)
	for name, value := range want {
		values := query[name]
		if len(values) != 1 || values[0] != cfAsString(value) {
			ok = false
		}
	}
	if ok {
		return nil
	}
	return []string{fmt.Sprintf("query %q != %s", req.URL.RawQuery, cfShow(want))}
}

func cfCheckWindow(expected cfJSONObject, elapsed time.Duration) []string {
	window := cfAsList(expected["window"])
	if len(window) != 2 {
		return nil
	}
	low, _ := cfAsFloat(window[0])
	high, _ := cfAsFloat(window[1])
	const slack = time.Microsecond
	if elapsed < cfSecondsOf(low)-slack || elapsed > cfSecondsOf(high)+slack {
		return []string{fmt.Sprintf("window: request at %s outside %s..%s", cfFormatSeconds(elapsed), cfShow(window[0]), cfShow(window[1]))}
	}
	return nil
}

// checkKeyRelation checks sameIdempotencyKeyAs against the earlier exchange.
func (s *cfScriptedTransport) checkKeyRelation(exchange *cfScriptedExchange, key string, expected cfJSONObject) []string {
	same := cfAsString(expected["sameIdempotencyKeyAs"])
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
func (s *cfScriptedTransport) checkHeaders(exchange *cfScriptedExchange, req *http.Request, headers cfJSONObject) []string {
	var out []string
	required := cfAsObject(headers["required"])
	for _, name := range cfSortedKeys(required) {
		values := cfHeaderValues(req.Header, name)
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
	for _, name := range cfAsStrings(headers["forbidden"]) {
		if len(cfHeaderValues(req.Header, name)) > 0 {
			out = append(out, "forbidden header "+name)
		}
	}
	for _, name := range cfAsStrings(headers["exactlyOnce"]) {
		if count := len(cfHeaderValues(req.Header, name)); count != 1 {
			out = append(out, fmt.Sprintf("header %s was sent %d times, expected exactly once", name, count))
		}
	}
	return out
}

// headerProblem checks one required header's single value.
func (s *cfScriptedTransport) headerProblem(_ *cfScriptedExchange, name, actual string, wanted any) []string {
	if text, ok := wanted.(string); ok {
		return s.literalHeaderProblem(name, actual, text)
	}
	object := cfAsObject(wanted)
	switch {
	case cfHas(object, "$ref"):
		return s.boundHeaderProblem(name, actual, cfAsString(object["$ref"]))
	case cfHas(object, "mediaType"):
		media := strings.ToLower(strings.TrimSpace(strings.SplitN(actual, ";", 2)[0]))
		if want := strings.ToLower(cfAsString(object["mediaType"])); media != want {
			return []string{fmt.Sprintf("header %s has media type %q, expected %s", name, media, want)}
		}
	case cfHas(object, "pattern"):
		pattern, err := regexp.Compile(cfAsString(object["pattern"]))
		if err != nil {
			return []string{fmt.Sprintf("header %s pattern %q: %v", name, cfAsString(object["pattern"]), err)}
		}
		if !pattern.MatchString(actual) {
			return []string{fmt.Sprintf("header %s %q doesn't match %s", name, s.redact(actual), cfAsString(object["pattern"]))}
		}
	}
	return nil
}

func (s *cfScriptedTransport) literalHeaderProblem(name, actual, wanted string) []string {
	switch wanted {
	case "$any":
		return nil
	case "$uuid4":
		if !cfUUID4Pattern.MatchString(actual) {
			return []string{fmt.Sprintf("header %s %q isn't a lowercase UUID v4", name, actual)}
		}
		return nil
	case "$apiKey", "$sandboxKey":
		want := s.apiKey
		if wanted == "$sandboxKey" {
			want = cfSandboxKey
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

func (s *cfScriptedTransport) boundHeaderProblem(name, actual, ref string) []string {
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
func (s *cfScriptedTransport) redact(text string) string {
	if s.apiKey == "" {
		return text
	}
	return strings.ReplaceAll(text, s.apiKey, "<api key>")
}

// cfCheckBody compares the request body with the exchange's expectation.
func cfCheckBody(body []byte, expected cfJSONObject) []string {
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
	actual, err := cfDecodeJSON(body)
	if err != nil || !utf8.Valid(body) {
		return []string{"body isn't UTF-8 JSON"}
	}
	types, err := cfRequestTypes()
	if err != nil {
		return []string{err.Error()}
	}
	expectedJSON := cfAsObject(want)["json"]
	if !cfJSONEqual(actual, expectedJSON, "", types) {
		return []string{fmt.Sprintf("body %s != %s", cfShow(actual), cfShow(expectedJSON))}
	}
	return nil
}

// cfRequestTypes reads the JSON type of each request body field from
// spec/requests.json.
var cfRequestTypes = sync.OnceValues(func() (map[string]string, error) {
	raw, err := cfReadJSONFile(filepath.Join(cfConformanceDir, "spec", "requests.json"))
	if err != nil {
		return nil, err
	}
	types := map[string]string{}
	for _, operation := range cfAsObject(cfAsObject(raw)["operations"]) {
		for pointer, kind := range cfAsObject(cfAsObject(operation)["body"]) {
			types[pointer] = cfAsString(kind)
		}
	}
	return types, nil
})

// cfJSONEqual compares parsed JSON. Key order doesn't matter. Where the
// request manifest says number, numbers compare by value; where it says
// integer, both must be integer tokens; elsewhere 2 and 2.0 differ
// (mock/server.py json_equal).
func cfJSONEqual(actual, expected any, pointer string, types map[string]string) bool {
	switch want := expected.(type) {
	case bool:
		got, ok := actual.(bool)
		return ok && got == want
	case json.Number:
		got, ok := actual.(json.Number)
		return ok && cfNumberTokensEqual(got, want, types[pointer])
	case cfJSONObject:
		return cfObjectsEqual(actual, want, pointer, types)
	case []any:
		return cfListsEqual(actual, want, pointer, types)
	default:
		return actual == expected
	}
}

func cfObjectsEqual(actual any, want cfJSONObject, pointer string, types map[string]string) bool {
	got, ok := actual.(cfJSONObject)
	if !ok || len(got) != len(want) {
		return false
	}
	for key, item := range want {
		other, present := got[key]
		if !present || !cfJSONEqual(other, item, pointer+"/"+key, types) {
			return false
		}
	}
	return true
}

func cfListsEqual(actual any, want []any, pointer string, types map[string]string) bool {
	got, ok := actual.([]any)
	if !ok || len(got) != len(want) {
		return false
	}
	for index, item := range want {
		if !cfJSONEqual(got[index], item, pointer+"/*", types) {
			return false
		}
	}
	return true
}

func cfNumberTokensEqual(got, want json.Number, kind string) bool {
	gotValue, gotErr := got.Float64()
	wantValue, wantErr := want.Float64()
	if gotErr != nil || wantErr != nil || gotValue != wantValue {
		return false
	}
	if kind == "number" {
		return true
	}
	return cfIsIntegerLiteral(got) == cfIsIntegerLiteral(want)
}

// reply builds the scripted reply: its fault, delay, headers and body.
func (s *cfScriptedTransport) reply(req *http.Request, exchange *cfScriptedExchange, limit time.Duration) (*http.Response, error) {
	reply := exchange.reply
	ctx := req.Context()
	switch cfAsString(reply["fault"]) {
	case "timeout":
		// The SDK's own timer ends the attempt; the extra hour is a safety net against a deadlock.
		wait := limit
		if want, ok := cfAsFloat(exchange.request["timeToHeaders"]); ok && limit == 0 {
			wait = cfSecondsOf(want)
		}
		if err := cfWaitFor(ctx, wait+time.Hour); err != nil {
			return nil, err
		}
		return nil, errors.New("conformance: scripted timeout was never cut by the SDK")
	case "reset-before-write", "reset-after-write":
		return nil, &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", syscall.ECONNRESET)}
	case "bad-encoding", "short-encoded-body":
		return nil, fmt.Errorf("conformance: fault %s runs only through the mock server", cfAsString(reply["fault"]))
	}
	if delay, _ := cfAsFloat(reply["delayHeaders"]); delay > 0 {
		if err := cfWaitFor(ctx, cfSecondsOf(delay)); err != nil {
			return nil, err
		}
	}
	body, err := cfReplyBody(reply)
	if err != nil {
		return nil, err
	}
	status := 200
	if value, ok := cfAsInt(reply["status"]); ok {
		status = value
	}
	header := s.replyHeader(exchange, status, len(body))
	response := &http.Response{
		Status: fmt.Sprintf("%d %s", status, http.StatusText(status)), StatusCode: status,
		Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1, Header: header, Request: req,
		ContentLength: int64(len(body)),
	}
	gap, _ := cfAsFloat(reply["bodyGap"])
	scripted := &cfScriptedBody{
		ctx: ctx, data: body, gapAt: -1, truncateAt: -1, closed: make(chan struct{}),
	}
	if gap > 0 && len(body) > 0 {
		scripted.gapAt, scripted.gap = len(body)/2, cfSecondsOf(gap)
	}
	if cfAsString(reply["fault"]) == "truncated-body" {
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
func (s *cfScriptedTransport) replyHeader(exchange *cfScriptedExchange, status, length int) http.Header {
	reply := exchange.reply
	header := http.Header{}
	omitted := map[string]bool{}
	for _, name := range cfAsStrings(reply["omitHeaders"]) {
		omitted[strings.ToLower(name)] = true
	}
	dateSet := false
	for _, item := range cfAsList(reply["headers"]) {
		pair := cfAsList(item)
		if len(pair) != 2 {
			continue
		}
		name := cfAsString(pair[0])
		header.Add(name, cfAsString(pair[1]))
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

// cfWaitFor sleeps on the virtual clock until d has passed or ctx ends.
func cfWaitFor(ctx context.Context, d time.Duration) error {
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

// cfScriptedBody is a response body that streams on the virtual clock: it
// can pause once mid-body (bodyGap) or end early with an unexpected EOF.
type cfScriptedBody struct {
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
func (b *cfScriptedBody) Read(p []byte) (int, error) {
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
func (b *cfScriptedBody) Close() error {
	b.closeOnce.Do(func() { close(b.closed) })
	return nil
}

// cfBodyOf reads a body for tests of the transport itself.
func cfBodyOf(response *http.Response) ([]byte, error) {
	var buffer bytes.Buffer
	_, err := io.Copy(&buffer, response.Body)
	_ = response.Body.Close()
	return buffer.Bytes(), err
}
