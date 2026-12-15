// Package webhooktest drives an example webhook handler with signed deliveries: a valid event, a tampered one, a stale
// one, one from the other environment, an empty one and a body that isn't an event.
package webhooktest

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
	"github.com/AlsoAsked/also-asked-go/alsoaskedtest"
)

// SigningKey is the key the deliveries are signed with.
const SigningKey = "a-test-signing-key"

// Path is the route every example handler serves.
const Path = "/webhooks/alsoasked"

// Constructor builds a handler that checks deliveries against client and sends the search IDs it accepts to jobs.
type Constructor func(client *alsoasked.Client, startedHere func(string) bool, jobs chan<- string) http.Handler

// Run delivers each kind of event to a handler built by newHandler and checks the status and what was queued. The
// handler's client is a live one, and the sample body is a live event.
func Run(t *testing.T, newHandler Constructor) {
	t.Helper()
	body := alsoaskedtest.SampleWebhookBody()
	event, err := alsoasked.VerifyWebhook(body, alsoaskedtest.SignWebhookForTesting(body, SigningKey, time.Now()), SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	sandbox := bytes.Replace(body, []byte(`"environment":"live"`), []byte(`"environment":"sandbox"`), 1)
	if bytes.Equal(sandbox, body) {
		t.Fatal("the sample body has no live environment to replace")
	}
	v1 := []byte(`{"id":"` + event.Search.ID + `","status":"success","queries":[]}`)

	tests := []struct {
		name        string
		sent        []byte
		signed      []byte
		age         time.Duration
		startedHere bool
		status      int
		queued      bool
	}{
		{name: "valid", sent: body, signed: body, status: http.StatusOK, queued: true},
		{name: "tampered", sent: append(bytes.Clone(body), ' '), signed: body, status: http.StatusUnauthorized},
		{name: "stale", sent: body, signed: body, age: 10 * time.Minute, status: http.StatusUnauthorized},
		{name: "other environment", sent: sandbox, signed: sandbox, status: http.StatusOK},
		{name: "v1 body not started here", sent: v1, signed: v1, status: http.StatusOK},
		{name: "v1 body started here", sent: v1, signed: v1, startedHere: true, status: http.StatusOK, queued: true},
		{name: "empty", sent: nil, signed: nil, status: http.StatusOK},
		{name: "not an event", sent: []byte("not json"), signed: []byte("not json"), status: http.StatusOK},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			client, err := alsoasked.NewClient("aa-live-00000000000000000000000000000000")
			if err != nil {
				t.Fatal(err)
			}
			jobs := make(chan string, 10)
			handler := newHandler(client, func(string) bool { return test.startedHere }, jobs)

			headers := alsoaskedtest.SignWebhookForTesting(test.signed, SigningKey, time.Now().Add(-test.age))
			request := httptest.NewRequestWithContext(
				t.Context(), http.MethodPost, Path, bytes.NewReader(test.sent),
			)
			request.Header = headers
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			if recorder.Code != test.status {
				t.Errorf("status = %d, want %d", recorder.Code, test.status)
			}
			select {
			case id := <-jobs:
				wantID := event.Search.ID
				if !test.queued || id != wantID {
					t.Errorf("queued %q, want %v %q", id, test.queued, wantID)
				}
			default:
				if test.queued {
					t.Errorf("queued nothing, want %q", event.Search.ID)
				}
			}
		})
	}

	t.Run("unreadable body", func(t *testing.T) {
		client, err := alsoasked.NewClient("aa-live-00000000000000000000000000000000")
		if err != nil {
			t.Fatal(err)
		}
		jobs := make(chan string, 10)
		handler := newHandler(client, func(string) bool { return false }, jobs)

		request := httptest.NewRequestWithContext(
			t.Context(), http.MethodPost, Path, io.NopCloser(iotest.ErrReader(errors.New("connection reset"))),
		)
		request.Header = alsoaskedtest.SignWebhookForTesting(body, SigningKey, time.Now())
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		// Any error that is not one of the three webhook errors is the body's read error: 500.
		if recorder.Code != http.StatusInternalServerError {
			t.Errorf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
		}
		if len(jobs) != 0 {
			t.Errorf("queued %d searches, want none", len(jobs))
		}
	})

	t.Run("full queue", func(t *testing.T) {
		client, err := alsoasked.NewClient("aa-live-00000000000000000000000000000000")
		if err != nil {
			t.Fatal(err)
		}
		jobs := make(chan string, 1)
		jobs <- "already queued"
		handler := newHandler(client, func(string) bool { return false }, jobs)
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, Path, bytes.NewReader(body))
		request.Header = alsoaskedtest.SignWebhookForTesting(body, SigningKey, time.Now())
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Errorf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
		}
		if got := <-jobs; got != "already queued" {
			t.Errorf("first queued id = %q", got)
		}
		if len(jobs) != 0 {
			t.Errorf("queued %d searches on a full queue", len(jobs))
		}
	})

	t.Run("body over the cap", func(t *testing.T) {
		client, err := alsoasked.NewClient("aa-live-00000000000000000000000000000000")
		if err != nil {
			t.Fatal(err)
		}
		jobs := make(chan string, 10)
		handler := newHandler(client, func(string) bool { return false }, jobs)
		request := httptest.NewRequestWithContext(
			t.Context(), http.MethodPost, Path, strings.NewReader(""),
		)
		request.ContentLength = 1<<30 + 1
		request.Header = alsoaskedtest.SignWebhookForTesting(body, SigningKey, time.Now())
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("status = %d, want %d", recorder.Code, http.StatusRequestEntityTooLarge)
		}
		if len(jobs) != 0 {
			t.Errorf("queued %d searches, want none", len(jobs))
		}
	})
}
