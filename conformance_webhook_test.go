package alsoasked

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// cfVectorBody decodes a vector's raw body.
func cfVectorBody(vector cfJSONObject) ([]byte, error) {
	body, err := base64.StdEncoding.DecodeString(cfAsString(cfAsObject(vector["body"])["base64"]))
	if err != nil {
		return nil, fmt.Errorf("decode the body of vector %s: %w", cfAsString(vector["id"]), err)
	}
	return body, nil
}

// cfHasForm reports whether the vector lists a form.
func cfHasForm(vector cfJSONObject, form string) bool {
	return slices.Contains(cfAsStrings(vector["forms"]), form)
}

// cfVectorHeaders builds request headers from a vector's ordered pairs; a
// name that repeats keeps every value, as a server's parsed header does.
func cfVectorHeaders(vector cfJSONObject) http.Header {
	header := http.Header{}
	for _, item := range cfAsList(vector["headers"]) {
		pair := cfAsList(item)
		if len(pair) == 2 {
			header.Add(cfAsString(pair[0]), cfAsString(pair[1]))
		}
	}
	return header
}

// cfChunkReader hands a body out in fixed chunks and records how much was
// read.
type cfChunkReader struct {
	data       []byte
	chunk      int
	offset     int
	chunksRead int
	closed     bool
}

// Read returns the next chunk.
func (r *cfChunkReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	end := min(r.offset+min(r.chunk, len(p)), len(r.data))
	n := copy(p, r.data[r.offset:end])
	r.offset += n
	r.chunksRead++
	return n, nil
}

// Close records that the reader was cancelled.
func (r *cfChunkReader) Close() error {
	r.closed = true
	return nil
}

// cfVectorOutcome is what verifying a vector produced.
type cfVectorOutcome struct {
	event      *WebhookEvent
	err        error
	chunksRead int
	cancelled  bool
}

// cfWebhookMoment is a vector's clock: its `now` as given, fractions
// included.
func cfWebhookMoment(vector cfJSONObject) (time.Time, error) {
	seconds, ok := cfAsFloat(vector["now"])
	if !ok {
		return time.Time{}, fmt.Errorf("vector %s has no clock", cfAsString(vector["id"]))
	}
	whole := int64(seconds)
	nanos := int64((seconds - float64(whole)) * 1e9)
	return time.Unix(whole, nanos).UTC(), nil
}

// cfRunVector verifies a vector through one form of the Go API, on the
// vector's own clock, which the library's internal webhook clock seam takes.
func cfRunVector(vector cfJSONObject, form string) cfVectorOutcome {
	moment, err := cfWebhookMoment(vector)
	if err != nil {
		return cfVectorOutcome{err: err}
	}
	body, err := cfVectorBody(vector)
	if err != nil {
		return cfVectorOutcome{err: err}
	}
	return cfVerifyVector(vector, form, body, moment)
}

// cfVerifyVector calls the form under test and records what the body reader
// saw.
func cfVerifyVector(vector cfJSONObject, form string, body []byte, moment time.Time) (outcome cfVectorOutcome) {
	defer func() {
		if recovered := recover(); recovered != nil {
			outcome = cfVectorOutcome{err: &cfPanicError{value: recovered}}
		}
	}()
	key := cfAsString(vector["signingKey"])
	options := cfWebhookNowOptions(func() time.Time { return moment })
	if limit, ok := cfAsFloat(vector["maxBodyBytes"]); ok {
		options = append(options, WithMaxBodyBytes(int64(limit)))
	}
	headers := cfVectorHeaders(vector)
	if form == "raw" {
		outcome.event, outcome.err = VerifyWebhook(body, headers, key, options...)
		return outcome
	}
	chunk := 64 * 1024
	if value, ok := cfAsInt(cfAsObject(vector["reads"])["chunkBytes"]); ok {
		chunk = value
	}
	reader := &cfChunkReader{data: body, chunk: chunk}
	request := &http.Request{Method: http.MethodPost, Header: headers, Body: reader, ContentLength: -1}
	if length := headers.Get("Content-Length"); length != "" {
		if parsed, err := strconv.ParseInt(length, 10, 64); err == nil {
			request.ContentLength = parsed
		}
	}
	outcome.event, outcome.err = VerifyWebhookRequest(request, key, options...)
	outcome.chunksRead, outcome.cancelled = reader.chunksRead, reader.closed
	return outcome
}

// cfCheckVector returns what differs between a vector's outcome and its
// expectation.
func cfCheckVector(vector cfJSONObject, outcome cfVectorOutcome) []string {
	expected := cfAsObject(vector["expect"])
	if want, ok := expected["event"]; ok {
		if outcome.err != nil {
			return []string{fmt.Sprintf("event: got %s: %s", cfErrorClass(outcome.err), cfSafeError(outcome.err))}
		}
		if outcome.event == nil {
			return []string{"event: the call returned neither an event nor an error"}
		}
		return cfMismatches(cfDumpEvent(outcome.event), want, "event")
	}
	if outcome.err == nil {
		return []string{fmt.Sprintf("error: expected %s, got an event", cfAsString(cfAsObject(expected["error"])["class"]))}
	}
	var failures []string
	want := cfAsObject(expected["error"])
	dump := cfDumpError(outcome.err)
	if dump["class"] != cfAsString(want["class"]) {
		failures = append(failures, fmt.Sprintf("error: class %v != %s", dump["class"], cfAsString(want["class"])))
	}
	if reason, ok := want["reason"]; ok && dump["reason"] != reason {
		failures = append(failures, fmt.Sprintf("error: reason %v != %v", dump["reason"], reason))
	}
	if retryable, ok := want["retryable"]; ok && dump["retryable"] != retryable {
		failures = append(failures, fmt.Sprintf("error: retryable %v != %v", dump["retryable"], retryable))
	}
	for _, text := range cfAsStrings(want["messageContains"]) {
		if !strings.Contains(cfAsString(dump["message"]), cfFill(text, nil)) {
			failures = append(failures, fmt.Sprintf("error: message lacks %q", text))
		}
	}
	failures = append(failures, cfCheckReads(vector, outcome)...)
	if cfAsBool(want["secretsAbsent"]) {
		if cfLeakedSecret(cfErrorForms(outcome.err), []string{cfAsString(vector["signingKey"])}) {
			failures = append(failures, "error: secretsAbsent: the signing key appears in the error forms")
		}
	}
	return failures
}

// cfCheckReads checks how much of the body was read and whether the reader
// was cancelled.
func cfCheckReads(vector cfJSONObject, outcome cfVectorOutcome) []string {
	reads := cfAsObject(vector["reads"])
	var failures []string
	if cfAsBool(reads["cancelled"]) && !outcome.cancelled {
		failures = append(failures, "reads: the body was not cancelled")
	}
	if limit, ok := cfAsInt(reads["maxChunksRead"]); ok && outcome.chunksRead > limit {
		failures = append(failures, fmt.Sprintf("reads: %d chunks read, over %d", outcome.chunksRead, limit))
	}
	return failures
}

// cfVectorForms lists the forms of a vector that the Go API has: raw and
// request.
func cfVectorForms(vector cfJSONObject) []string {
	var forms []string
	for _, form := range []string{"raw", "request"} {
		if cfHasForm(vector, form) {
			forms = append(forms, form)
		}
	}
	return forms
}
