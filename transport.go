package alsoasked

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
)

// timeoutError is the cause of an attempt that one of its own time limits
// ended: the time to headers, or a gap without body bytes.
type timeoutError struct {
	text string
}

func (e *timeoutError) Error() string {
	return "alsoasked: " + e.text
}

// Timeout reports that the error is a time limit, as [net.Error] does.
func (*timeoutError) Timeout() bool {
	return true
}

var (
	errHeadersTimeout = &timeoutError{text: "the response headers didn't arrive within the request timeout"}
	errBodyTimeout    = &timeoutError{text: "no body bytes arrived within the body inactivity limit"}
	errWaitTimeout    = &timeoutError{text: "the wait timeout passed"}
)

type sentKind int

const (
	// sentNone is an attempt that got no response.
	sentNone sentKind = iota
	// sentPartial is an attempt that got headers but not the whole body.
	sentPartial
	// sentWhole is an attempt that got a whole response.
	sentWhole
)

// sent is what one attempt produced: a whole response, the headers of one whose
// body failed to arrive, or nothing.
type sent struct {
	kind  sentKind
	reply *reply
	// err is why a none or partial attempt failed.
	err error
	// local is whether the request failed before anything was sent: the body
	// couldn't be built or the request couldn't be constructed.
	local bool
	// timedOut is whether one of the SDK's own time limits (the time to headers
	// or the body inactivity limit) or the context's deadline ended the attempt.
	timedOut bool
	sentAt   time.Time
	// timeout is the attempt's time-to-headers limit.
	timeout time.Duration
}

// transport sends one attempt of a request over an HTTP client and reads its
// whole body, under the attempt's own timers.
type transport struct {
	cfg    *config
	client *http.Client
}

// attempt sends the next attempt of an exchange.
func (t *transport) attempt(ctx context.Context, ex *exchange) *sent {
	body, timeout, err := t.prepare(ex)
	facts := sent{sentAt: t.cfg.seams.now(), timeout: timeout}
	if err != nil {
		facts.kind, facts.err, facts.local = sentNone, err, true
		return &facts
	}
	attemptCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	req, err := t.newRequest(attemptCtx, ex, body)
	if err != nil {
		facts.kind, facts.err, facts.local = sentNone, err, true
		return &facts
	}
	if t.cfg.seams.onAttempt != nil {
		t.cfg.seams.onAttempt(req, timeout)
	}
	headerTimer := time.AfterFunc(timeout, func() { cancel(errHeadersTimeout) })
	resp, err := t.client.Do(req)
	headerTimer.Stop()
	if err != nil {
		return t.failed(attemptCtx, ex, err, nil, facts)
	}
	defer resp.Body.Close()
	data, err := t.readBody(attemptCtx, cancel, ex, resp.Body)
	if err != nil {
		return t.failed(attemptCtx, ex, err, resp, facts)
	}
	data, err = decodeContentEncoding(data, resp.Header)
	if err != nil {
		return t.failed(attemptCtx, ex, err, resp, facts)
	}
	facts.kind = sentWhole
	facts.reply = &reply{status: resp.StatusCode, header: resp.Header, body: data, arrivedAt: t.cfg.seams.now()}
	return &facts
}

// decodeContentEncoding decodes the compressed bodies the SDK asks for with
// gzip. Go always asks for gzip; unlike net/http's gzip reader, it decodes
// concatenated members as one stream and ignores trailing bytes after a
// complete member. An encoding it can't decode is left as sent, header
// included, for the caller's UnexpectedResponseError.
func decodeContentEncoding(data []byte, header http.Header) ([]byte, error) {
	value := header.Get("Content-Encoding")
	if value == "" {
		return data, nil
	}
	var codings []string
	for token := range strings.SplitSeq(value, ",") {
		if token = strings.TrimSpace(token); token != "" {
			codings = append(codings, token)
		}
	}
	for _, coding := range codings {
		if !strings.EqualFold(coding, "gzip") && !strings.EqualFold(coding, "identity") {
			return data, nil
		}
	}
	for _, coding := range slices.Backward(codings) {
		if !strings.EqualFold(coding, "gzip") {
			continue
		}
		decoded, err := gunzip(data)
		if err != nil {
			return nil, err
		}
		data = decoded
	}
	header.Del("Content-Encoding")
	return data, nil
}

// gunzip decodes every complete concatenated gzip member and, after at least
// one complete member, ignores trailing bytes that don't start another gzip
// member. A member that starts with gzip magic and is truncated or corrupt
// still fails.
func gunzip(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return data, nil
	}
	var out bytes.Buffer
	rest := data
	complete := 0
	for len(rest) > 0 {
		if complete > 0 && (len(rest) < 2 || rest[0] != 0x1f || rest[1] != 0x8b) {
			return out.Bytes(), nil
		}
		reader := bytes.NewReader(rest)
		zr, err := gzip.NewReader(reader)
		if err != nil {
			return nil, err //nolint:wrapcheck // The attempt reports it as a read failure.
		}
		zr.Multistream(false)
		if _, err = io.Copy(&out, zr); err != nil { //nolint:gosec // G110: API responses have no default body cap.
			_ = zr.Close()
			return nil, err //nolint:wrapcheck // The attempt reports it as a read failure.
		}
		if err := zr.Close(); err != nil {
			return nil, err //nolint:wrapcheck // The attempt reports it as a read failure.
		}
		rest = rest[len(rest)-reader.Len():]
		complete++
	}
	if complete == 0 {
		return nil, io.ErrUnexpectedEOF
	}
	return out.Bytes(), nil
}

// prepare returns the body to send and the time to headers: shortened to the
// wait bound and the context's deadline, and for an async POST.
func (*transport) prepare(ex *exchange) (body []byte, timeout time.Duration, err error) {
	spec := ex.spec
	timeout = spec.requestTimeout
	if wb := ex.attemptWaitBound(); wb != nil {
		timeout = min(timeout, wb.remaining())
	}
	if spec.ctxBound != nil {
		timeout = min(timeout, spec.ctxBound.remaining())
	}
	timeout = max(timeout, time.Millisecond)
	if spec.body == nil {
		return nil, timeout, nil
	}
	async := false
	if ex.isPost() && spec.search != nil {
		async = spec.search.wantsAsync(timeout)
		if async && spec.timeoutIsDefault {
			timeout = min(timeout, requestTimeoutOther)
		}
	}
	body, err = spec.body(async)
	return body, timeout, err
}

// newRequest builds the request an attempt sends.
func (t *transport) newRequest(ctx context.Context, ex *exchange, body []byte) (*http.Request, error) {
	spec := ex.spec
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, spec.method, t.cfg.baseURL+spec.path+spec.query, reader)
	if err != nil {
		return nil, err //nolint:wrapcheck // The retry loop reports it as the attempt's failure.
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", t.cfg.userAgent)
	req.Header.Set("X-Api-Key", t.cfg.apiKey())
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if ex.isPost() && spec.idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", spec.idempotencyKey)
	}
	return req, nil
}

// readBody reads the whole body, each read under the body inactivity limit,
// the wait bound and the context's deadline.
func (t *transport) readBody(
	ctx context.Context, cancel context.CancelCauseFunc, ex *exchange, body io.Reader,
) ([]byte, error) {
	limit := func() time.Duration {
		d := t.cfg.seams.bodyInactivityLimit
		if wb := ex.attemptWaitBound(); wb != nil {
			d = min(d, wb.remaining())
		}
		if cb := ex.spec.ctxBound; cb != nil {
			d = min(d, cb.remaining())
		}
		return max(d, time.Millisecond)
	}
	timer := time.AfterFunc(limit(), func() { cancel(errBodyTimeout) })
	defer timer.Stop()
	buf := make([]byte, 0, 512)
	for {
		n, err := body.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, context.Cause(ctx)
		}
		if errors.Is(err, io.EOF) {
			return buf, nil
		}
		if err != nil {
			return nil, err //nolint:wrapcheck // The retry loop reports it as the attempt's failure.
		}
		if n > 0 {
			timer.Reset(limit())
		}
		if len(buf) == cap(buf) {
			buf = append(buf, 0)[:len(buf)]
		}
	}
}

// failed describes an attempt that got no whole response. An attempt that one
// of the SDK's own time limits or the context's deadline ended is a timeout, as
// the contract says of ApiTimeoutError; a cancel is not.
func (t *transport) failed(attemptCtx context.Context, ex *exchange, err error, resp *http.Response, facts sent) *sent {
	var timeout *timeoutError
	cause := context.Cause(attemptCtx)
	switch {
	case errors.Is(cause, context.DeadlineExceeded) || ex.spec.ctxBound.expired():
		facts.timedOut = true
		err = context.DeadlineExceeded
	case errors.As(cause, &timeout):
		facts.timedOut = true
		err = timeout
	}
	facts.err = err
	if resp == nil {
		facts.kind = sentNone
		return &facts
	}
	facts.kind = sentPartial
	facts.reply = &reply{status: resp.StatusCode, header: resp.Header, arrivedAt: t.cfg.seams.now()}
	return &facts
}
