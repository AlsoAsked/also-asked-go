package alsoasked_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// scriptedExchange is one scripted exchange of a scenario and whether the
// transport consumed it.
type scriptedExchange struct {
	id         string
	lane       int
	request    jsonObject
	reply      jsonObject
	dateOffset time.Duration
	consumed   bool
}

// scriptedTransport is the in-process transport: it answers each request
// from the scenario's exchanges on the virtual clock of a synctest bubble and
// records the raw request trace the central checker validates.
type scriptedTransport struct {
	basePath     string
	start        time.Time
	serverOffset time.Duration
	// lenient fills request timings from the exchange, as the socket pass
	// doesn't check windows or time-to-headers.
	lenient bool

	mu        sync.Mutex
	exchanges []*scriptedExchange
	log       []jsonObject
	laneByKey map[string]int
	laneStart map[int]time.Time
	origin    time.Time
	// limits holds the time-to-headers limit the SDK reported for each
	// attempt, keyed by the request's context so concurrent attempts keep
	// their own limits.
	limits map[context.Context]time.Duration
}

// newScriptedTransport builds the transport of a scenario run. origin is
// the virtual time the scenario started, which windows count from.
func newScriptedTransport(scenario jsonObject, basePath string, origin time.Time) (*scriptedTransport, error) {
	start, err := startOf(scenario)
	if err != nil {
		return nil, err
	}
	offset, _ := asFloat(asObject(scenario["clock"])["serverOffset"])
	transport := &scriptedTransport{
		basePath: basePath, start: start, serverOffset: secondsOf(offset),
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
			id: asString(spec["id"]), lane: lane,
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

// requests copies the raw in-process request trace.
func (s *scriptedTransport) requests() []any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]any, 0, len(s.log))
	for _, entry := range s.log {
		out = append(out, entry)
	}
	return out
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

// RoundTrip answers a request from the script and records the raw request.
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
	var bodyJSON any
	if len(body) > 0 {
		if decoded, err := decodeJSON(body); err == nil {
			bodyJSON = decoded
		}
	}

	s.mu.Lock()
	exchange := s.pickExchange(req.Method, path, key)
	now := time.Now()
	limit, hasLimit := s.limits[req.Context()]
	delete(s.limits, req.Context())
	if exchange != nil {
		exchange.consumed = true
		if exchange.lane != 0 {
			if _, started := s.laneStart[exchange.lane]; !started {
				s.laneStart[exchange.lane] = now
			}
		}
	}
	record := s.requestRecord(req, path, body, bodyJSON, exchange, now, limit, hasLimit)
	s.log = append(s.log, record)
	s.mu.Unlock()
	if exchange == nil {
		return plainResponse(req, http.StatusTeapot, `{"message":"unexpected request"}`), nil
	}
	return s.reply(req, exchange, limit)
}

// requestRecord builds one entry of the raw request trace. The caller holds
// the lock.
func (s *scriptedTransport) requestRecord(
	req *http.Request, path string, body []byte, bodyJSON any,
	exchange *scriptedExchange, now time.Time, limit time.Duration, hasLimit bool,
) jsonObject {
	record := jsonObject{
		"exchange":      nil,
		"method":        req.Method,
		"path":          path,
		"urlPath":       req.URL.Path,
		"query":         queryPairs(req.URL.RawQuery),
		"headers":       headerPairs(req.Header),
		"body":          bodyJSON,
		"bodyPresent":   len(body) > 0,
		"timeToHeaders": nil,
		"at":            0.0,
		"laneStartedAt": nil,
	}
	if exchange != nil {
		record["exchange"] = exchange.id
	}
	if s.lenient {
		// The socket pass doesn't check windows or time-to-headers: fill them
		// from the exchange so the central checker checks the wire only.
		if exchange != nil {
			if expected, ok := asFloat(exchange.request["timeToHeaders"]); ok {
				record["timeToHeaders"] = expected
			}
			at := 0.0
			if window := asList(exchange.request["window"]); len(window) == 2 {
				at, _ = asFloat(window[0])
			}
			record["at"] = at
			if exchange.lane != 0 {
				record["laneStartedAt"] = 0.0
			}
		}
		return record
	}
	record["at"] = now.Sub(s.origin).Seconds()
	if exchange != nil && exchange.lane != 0 {
		if started, ok := s.laneStart[exchange.lane]; ok {
			record["laneStartedAt"] = started.Sub(s.origin).Seconds()
		}
	}
	if hasLimit {
		record["timeToHeaders"] = limit.Seconds()
	}
	return record
}

// queryPairs lists the query parameters in order, duplicates kept.
func queryPairs(raw string) []any {
	pairs := []any{}
	if raw == "" {
		return pairs
	}
	for part := range strings.SplitSeq(raw, "&") {
		if part == "" {
			continue
		}
		name, value, _ := strings.Cut(part, "=")
		decodedName, err := url.QueryUnescape(name)
		if err != nil {
			decodedName = name
		}
		decodedValue, err := url.QueryUnescape(value)
		if err != nil {
			decodedValue = value
		}
		pairs = append(pairs, []any{decodedName, decodedValue})
	}
	return pairs
}

// headerPairs lists the request headers in name order, duplicates kept.
func headerPairs(header http.Header) []any {
	names := make([]string, 0, len(header))
	for name := range header {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := []any{}
	for _, name := range names {
		for _, value := range header[name] {
			pairs = append(pairs, []any{name, value})
		}
	}
	return pairs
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
