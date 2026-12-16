package alsoasked_test

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// httptestSession is one session of the httptest host: a scenario's scripted
// exchanges, answered by the in-process matcher.
type httptestSession struct {
	transport  *scriptedTransport
	redirected []string
}

// httptestHost serves scenarios from a Go [httptest.Server], with the
// in-process matcher as its handler: the extra pass that sends every scenario
// through net/http's real client transport on every Go version, with no
// Python. It plays the part of the mock server for a socket-pass run, so the
// SDK keeps a manual clock and the windows aren't checked.
type httptestHost struct {
	server   *httptest.Server
	manifest *manifest
	mu       sync.Mutex
	sessions map[string]*httptestSession
	count    int
}

// newHTTPTestHost starts the server and stops it with the test.
func newHTTPTestHost(t *testing.T, m *manifest) *httptestHost {
	t.Helper()
	host := &httptestHost{manifest: m, sessions: map[string]*httptestSession{}}
	host.server = httptest.NewServer(host)
	t.Cleanup(host.server.Close)
	return host
}

// createSession opens a session for a scenario and a case.
func (h *httptestHost) createSession(scenarioID, caseName string, _ float64) (jsonObject, error) {
	var item *runItem
	items := h.manifest.items()
	for i := range items {
		if items[i].entry.id == scenarioID && items[i].caseName == caseName {
			item = &items[i]
			break
		}
	}
	if item == nil {
		return nil, fmt.Errorf("no scenario %s", scenarioID)
	}
	scenario, err := loadScenario(item.entry, caseName)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	h.count++
	id := fmt.Sprintf("%016x", h.count)
	h.mu.Unlock()
	root := "/s/" + id
	prefix := sessionPrefix(scenario, root)
	transport, err := newScriptedTransport(scenario, prefix, time.Now())
	if err != nil {
		return nil, err
	}
	transport.lenient = true
	h.mu.Lock()
	h.sessions[id] = &httptestSession{transport: transport}
	h.mu.Unlock()
	closed, err := closedPortBaseURL()
	if err != nil {
		return nil, err
	}
	base := h.server.URL
	placeholders := jsonObject{
		"$mockBaseUrl": base + root + "/v1.1", "$mockSessionUrl": base + root,
		"$redirectTargetUrl": strings.Replace(base, "127.0.0.1", "localhost", 1) + "/r/" + id + "/v1.1/account",
		"$mockProxyUrl":      base, "$sandboxKey": sandboxKey, "$liveKey": liveKey,
		"$closedPortBaseUrl": closed,
	}
	if key := apiKeyOf(scenario); key != "" {
		placeholders["$apiKey"] = key
	}
	return jsonObject{"id": id, "prefix": prefix, "baseUrl": base + prefix, "placeholders": placeholders}, nil
}

// sessionPrefix is the path a session serves, as mock/server.py api_prefix_for
// has it: the scenario's base URL path when it starts with a session
// placeholder, else /s/<id>/v1.1.
func sessionPrefix(scenario jsonObject, root string) string {
	client := asObject(scenario["client"])
	base := asString(asObject(client["options"])["baseUrl"])
	if base == "" {
		base = asString(asObject(client["env"])["ALSOASKED_BASE_URL"])
	}
	for _, placeholder := range []struct{ name, path string }{
		{"$mockSessionUrl", root}, {"$mockBaseUrl", root + "/v1.1"},
	} {
		if rest, found := strings.CutPrefix(base, placeholder.name); found {
			return placeholder.path + strings.TrimSuffix(rest, "/")
		}
	}
	return root + "/v1.1"
}

// closedPortBaseURL returns a base URL on a loopback port with nothing
// listening.
func closedPortBaseURL() (string, error) {
	listener, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		return "", fmt.Errorf("find a closed port: %w", err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		return "", fmt.Errorf("close the probe: %w", err)
	}
	return "http://" + address + "/v1.1", nil
}

// session finds an open session.
func (h *httptestHost) session(id string) *httptestSession {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.sessions[id]
}

// verdict is the server's verdict on a session, in the mock server's shape.
func (h *httptestHost) verdict(id string) (jsonObject, error) {
	session := h.session(id)
	if session == nil {
		return nil, fmt.Errorf("no session %s", id)
	}
	out := jsonObject{"failures": []any{}, "unconsumed": []any{}, "unchecked": []any{}}
	session.transport.mu.Lock()
	redirected := append([]string(nil), session.redirected...)
	session.transport.mu.Unlock()
	for _, text := range redirected {
		out["failures"] = append(asList(out["failures"]), text)
	}
	return out, nil
}

// requests hands over the raw request trace of a session.
func (h *httptestHost) requests(id string) []any {
	session := h.session(id)
	if session == nil {
		return nil
	}
	return session.transport.requests()
}

// forget deletes a session.
func (h *httptestHost) forget(id string) {
	h.mu.Lock()
	delete(h.sessions, id)
	h.mu.Unlock()
}

// connects reports no proxy CONNECT: the httptest host runs no proxy case.
func (*httptestHost) connects(bool) ([]any, error) {
	return nil, nil
}

// ServeHTTP answers a request from its session's script.
func (h *httptestHost) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	parts := strings.Split(strings.TrimPrefix(req.URL.Path, "/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, req)
		return
	}
	session := h.session(parts[1])
	if session == nil {
		http.NotFound(w, req)
		return
	}
	if parts[0] == "r" {
		session.transport.mu.Lock()
		session.redirected = append(session.redirected, "a redirect to another host was followed: "+req.URL.Path)
		session.transport.mu.Unlock()
		http.NotFound(w, req)
		return
	}
	response, err := session.transport.RoundTrip(req)
	if err != nil {
		abortConnection(w)
		return
	}
	defer response.Body.Close()
	header := w.Header()
	maps.Copy(header, response.Header)
	if response.Header.Get("Date") == "" {
		// A nil value stops the server from adding its own Date.
		header["Date"] = nil
	}
	header.Set("Connection", "close")
	w.WriteHeader(response.StatusCode)
	if _, err := io.Copy(w, response.Body); err != nil {
		// A body cut short: the declared length stays unmet and the connection ends.
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler)
	}
}

// abortConnection resets the connection without a reply.
func abortConnection(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(http.ErrAbortHandler)
	}
	if tcp, ok := conn.(*net.TCPConn); ok {
		_ = tcp.SetLinger(0)
	}
	_ = conn.Close()
}

// TestConformanceThroughAnHTTPTestServer is the extra pass of plan section 3:
// every scenario that the socket pass runs, served by a Go [httptest.Server]
// with the in-process matcher as its handler, in every matrix cell. It is not
// reported in the results file.
func TestConformanceThroughAnHTTPTestServer(t *testing.T) { //nolint:paralleltest,gocognit // Scenarios set the process environment.
	m := fixturesAvailable(t)
	skips, err := loadSkips()
	if err != nil {
		t.Fatal(err)
	}
	host := newHTTPTestHost(t, m)
	var mu sync.Mutex
	observations := map[string]jsonObject{}
	attempted := map[string]runItem{}
	for _, item := range m.items() {
		entry := item.entry
		if entry.hasTag("wire-only") || entry.hasTag("in-process") || entry.hasTag("local") {
			continue
		}
		if _, skipped := skips[item.key()]; skipped {
			continue
		}
		t.Run(item.key(), func(t *testing.T) {
			observation, runErr := observeScenarioPass(t, item, "socket", host)
			if runErr != nil {
				t.Error(runErr)
				return
			}
			mu.Lock()
			observations[item.key()] = observation
			attempted[item.key()] = item
			mu.Unlock()
		})
	}
	var results jsonObject
	if len(observations) > 0 {
		document, checkErr := checkObservationDocument(observations, "socket", "")
		if checkErr != nil {
			t.Errorf("check the httptest observations: %v", checkErr)
		} else {
			results = asObject(document["results"])
		}
	}
	for _, item := range m.items() { //nolint:paralleltest // Only checks the results the subtests recorded.
		entry := item.entry
		if _, ran := attempted[item.key()]; !ran {
			continue
		}
		entryJSON := asObject(results[item.key()])
		if entryJSON == nil {
			t.Errorf("%s: no result recorded", item.key())
			continue
		}
		result := resultFromChecker(entryJSON)
		if entry.hasTag("negative-control") {
			if result.status != "failed" {
				t.Errorf("%s: the negative control passed, but must fail on the socket pass: %s", item.key(), result.status)
			} else if !controlPattern(entry.controlKey).MatchString(result.reason) {
				t.Errorf("%s: the negative control's reason must open with %q: %s", item.key(), entry.controlKey, result.reason)
			}
			continue
		}
		if result.status == "failed" {
			t.Errorf("%s: %s", item.key(), result.reason)
		}
	}
}
