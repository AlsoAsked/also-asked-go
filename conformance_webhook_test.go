package alsoasked_test

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// vectorBody decodes a vector's raw body.
func vectorBody(vector jsonObject) ([]byte, error) {
	body, err := base64.StdEncoding.DecodeString(asString(asObject(vector["body"])["base64"]))
	if err != nil {
		return nil, fmt.Errorf("decode the body of vector %s: %w", asString(vector["id"]), err)
	}
	return body, nil
}

// hasForm reports whether the vector lists a form.
func hasForm(vector jsonObject, form string) bool {
	return slices.Contains(asStrings(vector["forms"]), form)
}

// vectorHeaders builds request headers from a vector's ordered pairs; a
// name that repeats keeps every value, as a server's parsed header does.
func vectorHeaders(vector jsonObject) http.Header {
	return headerFromPairs(vector["headers"])
}

// chunkReader hands a body out in fixed chunks and records how much was
// read.
type chunkReader struct {
	data       []byte
	chunk      int
	offset     int
	chunksRead int
	closed     bool
}

// Read returns the next chunk.
func (r *chunkReader) Read(p []byte) (int, error) {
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
func (r *chunkReader) Close() error {
	r.closed = true
	return nil
}

// vectorOutcome is what verifying a vector produced.
type vectorOutcome struct {
	event      *alsoasked.WebhookEvent
	err        error
	chunksRead int
	cancelled  bool
}

// webhookMoment is a vector's clock: its `now` as given, fractions
// included.
func webhookMoment(vector jsonObject) (time.Time, error) {
	seconds, ok := asFloat(vector["now"])
	if !ok {
		return time.Time{}, fmt.Errorf("vector %s has no clock", asString(vector["id"]))
	}
	whole := int64(seconds)
	nanos := int64((seconds - float64(whole)) * 1e9)
	return time.Unix(whole, nanos).UTC(), nil
}

// playVector verifies a vector through one form of the Go API, on the
// vector's own clock, which the library's internal webhook clock seam takes.
func playVector(vector jsonObject, form string) vectorOutcome {
	moment, err := webhookMoment(vector)
	if err != nil {
		return vectorOutcome{err: err}
	}
	body, err := vectorBody(vector)
	if err != nil {
		return vectorOutcome{err: err}
	}
	return verifyVector(vector, form, body, moment)
}

// verifyVector calls the form under test and records what the body reader
// saw.
func verifyVector(vector jsonObject, form string, body []byte, moment time.Time) (outcome vectorOutcome) {
	defer func() {
		if recovered := recover(); recovered != nil {
			outcome = vectorOutcome{err: &panicError{value: recovered}}
		}
	}()
	key := asString(vector["signingKey"])
	options := []alsoasked.WebhookOption{alsoasked.WithWebhookNowForTesting(func() time.Time { return moment })}
	if limit, ok := asFloat(vector["maxBodyBytes"]); ok {
		options = append(options, alsoasked.WithMaxBodyBytes(int64(limit)))
	}
	headers := vectorHeaders(vector)
	if form == "raw" {
		outcome.event, outcome.err = alsoasked.VerifyWebhook(body, headers, key, options...)
		return outcome
	}
	chunk := 64 * 1024
	if value, ok := asInt(asObject(vector["reads"])["chunkBytes"]); ok {
		chunk = value
	}
	reader := &chunkReader{data: body, chunk: chunk}
	request := &http.Request{Method: http.MethodPost, Header: headers, Body: reader, ContentLength: -1}
	if length := headers.Get("Content-Length"); length != "" {
		if parsed, err := strconv.ParseInt(length, 10, 64); err == nil {
			request.ContentLength = parsed
		}
	}
	outcome.event, outcome.err = alsoasked.VerifyWebhookRequest(request, key, options...)
	outcome.chunksRead, outcome.cancelled = reader.chunksRead, reader.closed
	return outcome
}

// checkVector returns what differs between a vector's outcome and its
// expectation.
func checkVector(vector jsonObject, outcome vectorOutcome) []string {
	expected := asObject(vector["expect"])
	if failures := checkVectorExpectedKeys(expected); len(failures) > 0 {
		return failures
	}
	if want, ok := expected["event"]; ok {
		if outcome.err != nil {
			return []string{fmt.Sprintf("event: got %s: %s", errorClass(outcome.err), safeError(outcome.err))}
		}
		if outcome.event == nil {
			return []string{"event: the call returned neither an event nor an error"}
		}
		failures := mismatches(dumpEvent(outcome.event), want, "event")
		failures = append(failures, checkReads(vector, outcome)...)
		if problem := checkSecretsAbsent(
			asObject(want)["secretsAbsent"], valueForms(outcome.event), []string{asString(vector["signingKey"])},
		); problem != "" {
			failures = append(failures, "event: secretsAbsent: "+problem)
		}
		return failures
	}
	if outcome.err == nil {
		return []string{fmt.Sprintf("error: expected %s, got an event", asString(asObject(expected["error"])["class"]))}
	}
	var failures []string
	want := asObject(expected["error"])
	dump := dumpError(outcome.err)
	if dump["class"] != asString(want["class"]) {
		failures = append(failures, fmt.Sprintf("error: class %v != %s", dump["class"], asString(want["class"])))
	}
	if reason, ok := want["reason"]; ok && dump["reason"] != reason {
		failures = append(failures, fmt.Sprintf("error: reason %v != %v", dump["reason"], reason))
	}
	if retryable, ok := want["retryable"]; ok && dump["retryable"] != retryable {
		failures = append(failures, fmt.Sprintf("error: retryable %v != %v", dump["retryable"], retryable))
	}
	for _, text := range asStrings(want["messageContains"]) {
		if !strings.Contains(asString(dump["message"]), fill(text, nil)) {
			failures = append(failures, fmt.Sprintf("error: message lacks %q", text))
		}
	}
	failures = append(failures, checkReads(vector, outcome)...)
	if problem := checkSecretsAbsent(
		want["secretsAbsent"], errorForms(outcome.err), []string{asString(vector["signingKey"])},
	); problem != "" {
		failures = append(failures, "error: secretsAbsent: "+problem)
	}
	return failures
}

// checkVectorExpectedKeys refuses an expectation key the checker doesn't know.
func checkVectorExpectedKeys(expected jsonObject) []string {
	for key := range expected {
		if key != "event" && key != "error" {
			return []string{"unknown expectation key " + key}
		}
	}
	return nil
}

// checkReads checks how much of the body was read and whether the reader
// was cancelled.
func checkReads(vector jsonObject, outcome vectorOutcome) []string {
	reads := asObject(vector["reads"])
	var failures []string
	if asBool(reads["cancelled"]) && !outcome.cancelled {
		failures = append(failures, "reads: the body was not cancelled")
	}
	if limit, ok := asInt(reads["maxChunksRead"]); ok && outcome.chunksRead > limit {
		failures = append(failures, fmt.Sprintf("reads: %d chunks read, over %d", outcome.chunksRead, limit))
	}
	return failures
}

// vectorForms lists the forms of a vector that the Go API has: raw and
// request.
func vectorForms(vector jsonObject) []string {
	var forms []string
	for _, form := range []string{"raw", "request"} {
		if hasForm(vector, form) {
			forms = append(forms, form)
		}
	}
	return forms
}
