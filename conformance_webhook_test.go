package alsoasked_test

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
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

// chunkReader hands a body out in fixed chunks.
type chunkReader struct {
	data   []byte
	chunk  int
	offset int
}

// Read returns the next chunk.
func (r *chunkReader) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	end := min(r.offset+min(r.chunk, len(p)), len(r.data))
	n := copy(p, r.data[r.offset:end])
	r.offset += n
	return n, nil
}

// Close ends the reader.
func (*chunkReader) Close() error {
	return nil
}

// vectorOutcome is what verifying a vector produced.
type vectorOutcome struct {
	event *alsoasked.WebhookEvent
	err   error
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
	return outcome
}

// observeVector records one form of a webhook vector as the central checker
// reads it.
func observeVector(vector jsonObject, form string) jsonObject {
	outcome := playVector(vector, form)
	expected := asObject(vector["expect"])
	var wanted jsonObject
	if errorWanted, ok := expected["error"]; ok {
		wanted = jsonObject{"error": errorWanted}
	} else {
		wanted = jsonObject{"value": expected["event"]}
	}
	var observed jsonObject
	if outcome.err != nil {
		observed = observeError(outcome.err, wanted)
	} else {
		observed = observeValue(outcome.event, wanted)
	}
	return jsonObject{"kind": "vector", "pass": "in-process", "outcome": observed}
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
