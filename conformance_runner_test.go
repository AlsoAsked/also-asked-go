package alsoasked_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// sequence returns a function that gives the values in order and repeats
// the last.
func sequence(values []float64) func() float64 {
	var mu sync.Mutex
	index := 0
	return func() float64 {
		mu.Lock()
		defer mu.Unlock()
		if len(values) == 0 {
			return 0
		}
		value := values[min(index, len(values)-1)]
		index++
		return value
	}
}

// keySeam gives the scenario's keys in order and records a request for
// more.
type keySeam struct {
	mu     sync.Mutex
	keys   []string
	asked  int
	custom bool
}

func newKeySeam(scenario jsonObject) *keySeam {
	if _, ok := scenario["keys"]; !ok {
		return &keySeam{}
	}
	return &keySeam{keys: asStrings(scenario["keys"]), custom: true}
}

func (k *keySeam) next() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked++
	if k.asked <= len(k.keys) {
		return k.keys[k.asked-1]
	}
	return fmt.Sprintf("overflow-key-%04d", k.asked)
}

func (k *keySeam) failures() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.custom && k.asked > len(k.keys) {
		return []string{fmt.Sprintf("the SDK asked for %d keys, but the scenario lists %d", k.asked, len(k.keys))}
	}
	return nil
}

// TestRunnerKeySeamReportsOverrun checks that the key seam records asking
// for more keys than the scenario lists, and doesn't fail a scenario without
// a custom key list.
func TestRunnerKeySeamReportsOverrun(t *testing.T) {
	t.Parallel()
	custom := newKeySeam(jsonObject{"keys": []any{"k1"}})
	if got := custom.next(); got != "k1" {
		t.Errorf("first key = %q", got)
	}
	if failures := custom.failures(); len(failures) != 0 {
		t.Errorf("unused failure: %v", failures)
	}
	if got := custom.next(); !strings.HasPrefix(got, "overflow-key-") {
		t.Errorf("overflow key = %q", got)
	}
	if failures := custom.failures(); len(failures) != 1 || !strings.Contains(failures[0], "asked for 2 keys") {
		t.Errorf("failures = %v", failures)
	}
	uncustomed := newKeySeam(jsonObject{})
	_ = uncustomed.next()
	if failures := uncustomed.failures(); len(failures) != 0 {
		t.Errorf("a scenario without keys failed: %v", failures)
	}
}

// runClock is the clock the runner itself uses for waits, timers and
// elapsed time.
type runClock struct {
	now       func() time.Time
	afterFunc func(d time.Duration, call func()) (stop func())
	// sleepTo waits until the given virtual time since the scenario start.
	sleepTo func(since time.Duration)
	// elapsed is the virtual time since the scenario start.
	elapsed func() time.Duration
}

// stepOutcome is what a call produced.
type stepOutcome struct {
	value any
	err   error
	// cancelled is true when the runner's cancel step fired during the call.
	cancelled bool
}

// runResult is one results-file entry.
type runResult struct {
	status        string
	passes        []string
	reason        string
	trace         jsonObject
	notApplicable map[string]string
}

func failedResult(pass string, failures ...string) runResult {
	return runResult{status: "failed", passes: []string{pass}, reason: strings.Join(failures[:min(len(failures), 8)], "; ")}
}

// runner plays one scenario or case through one pass.
type runner struct {
	item     runItem
	pass     string
	scenario jsonObject
	expected jsonObject
	socket   bool
	server   sessionServer
	session  string
	apiKey   string

	placeholders map[string]string
	baseURL      string
	clock        runClock
	manual       *manualClock
	transport    *scriptedTransport
	keys         *keySeam
	random       func() float64
	overrun      time.Duration

	mu     sync.Mutex
	steps  map[string]*stepOutcome
	failed []string
}

const inProcessMockBase = "http://127.0.0.1/s/inprocess"

// inProcessPlaceholders are the URLs an in-process run picks, of the shape
// the server's are.
var inProcessPlaceholders = map[string]string{
	"$mockBaseUrl":       inProcessMockBase + "/v1.1",
	"$mockSessionUrl":    inProcessMockBase,
	"$closedPortBaseUrl": "http://127.0.0.1:1/v1.1",
	"$redirectTargetUrl": "http://localhost/r/inprocess/v1.1/account",
	"$mockProxyUrl":      "http://127.0.0.1",
}

// replacePlaceholders fills the URL placeholders of a text, longest name
// first.
func replacePlaceholders(text string, placeholders map[string]string) string {
	names := make([]string, 0, len(placeholders))
	for name := range placeholders {
		names = append(names, name)
	}
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	for _, name := range names {
		text = strings.ReplaceAll(text, name, placeholders[name])
	}
	return text
}

// newRunner loads a scenario and opens its session when the pass is the
// socket one.
func newRunner(item runItem, pass string, server sessionServer) (*runner, error) {
	scenario, err := loadScenario(item.entry, item.caseName)
	if err != nil {
		return nil, err
	}
	r := &runner{
		item: item, pass: pass, scenario: scenario, expected: asObject(scenario["expect"]),
		socket: pass == "socket", server: server, apiKey: apiKeyOf(scenario),
		placeholders: inProcessPlaceholders, steps: map[string]*stepOutcome{},
		keys: newKeySeam(scenario),
	}
	values := []float64{0}
	if list, ok := scenario["random"]; ok {
		values = nil
		for _, item := range asList(list) {
			number, _ := asFloat(item)
			values = append(values, number)
		}
	}
	r.random = sequence(values)
	overrun, _ := asFloat(asObject(scenario["clock"])["sleepOverrun"])
	r.overrun = secondsOf(overrun)
	if r.socket {
		if err := r.openSession(); err != nil {
			return nil, err
		}
	}
	r.baseURL = r.effectiveBaseURL()
	return r, nil
}

// openSession opens the mock server's session of the scenario.
func (r *runner) openSession() error {
	scale := 0.01
	if r.item.entry.hasTag("wire-only") {
		scale = 1
	}
	session, err := r.server.createSession(r.item.entry.id, r.item.caseName, scale)
	if err != nil {
		return err
	}
	r.session = asString(session["id"])
	r.server.bind(r.session, r.resolveRef)
	r.placeholders = map[string]string{}
	for name, value := range asObject(session["placeholders"]) {
		r.placeholders[name] = asString(value)
	}
	client := asObject(r.scenario["client"])
	hasBase := asObject(client["options"])["baseUrl"] != nil || asObject(client["env"])["ALSOASKED_BASE_URL"] != nil
	if !hasBase {
		r.placeholders["injectedBaseUrl"] = asString(session["baseUrl"])
	}
	return nil
}

// effectiveBaseURL is the base URL the scenario's client sends to.
func (r *runner) effectiveBaseURL() string {
	client := asObject(r.scenario["client"])
	base := asString(asObject(client["options"])["baseUrl"])
	if base == "" && asString(client["construct"]) == "fromEnv" {
		base = asString(asObject(client["env"])["ALSOASKED_BASE_URL"])
	}
	if base == "" {
		if injected := r.placeholders["injectedBaseUrl"]; injected != "" {
			return injected
		}
		return "https://sandbox.alsoaskedapi.com/v1.1"
	}
	return replacePlaceholders(base, r.placeholders)
}

// close forgets the session.
func (r *runner) close() {
	if r.session != "" && r.server != nil {
		r.server.forget(r.session)
	}
}

// setEnvironment sets the variables fromEnv and the HTTP stack read, and
// clears the SDK's own so a developer's environment never reaches a
// scenario.
func (r *runner) setEnvironment(t interface{ Setenv(key, value string) }) {
	client := asObject(r.scenario["client"])
	env := asObject(client["env"])
	t.Setenv("ALSOASKED_API_KEY", "")
	t.Setenv("ALSOASKED_BASE_URL", "")
	if asString(client["construct"]) == "fromEnv" {
		t.Setenv("ALSOASKED_API_KEY", r.apiKey)
		if base := asString(env["ALSOASKED_BASE_URL"]); base != "" {
			t.Setenv("ALSOASKED_BASE_URL", replacePlaceholders(base, r.placeholders))
		}
	}
	for _, name := range sortedKeys(env) {
		if !strings.HasPrefix(name, "ALSOASKED_") {
			value := replacePlaceholders(asString(env[name]), r.placeholders)
			t.Setenv(name, value)
			if strings.Contains(name, "PROXY") {
				t.Setenv(strings.ToLower(name), value)
			}
		}
	}
}

// seamSet builds the seams of this run.
func (r *runner) seamSet() alsoasked.RunnerSeams {
	seams := alsoasked.RunnerSeams{Random: r.random}
	if r.keys.custom {
		seams.NewKey = r.keys.next
	}
	if limit, ok := durationArg(asObject(asObject(r.scenario["client"])["seams"])["bodyInactivityLimit"]); ok {
		seams.BodyInactivityLimit = limit
	}
	if r.socket {
		seams.Now = r.manual.now
		seams.Sleep = r.manual.sleep
		return seams
	}
	seams.OnAttempt = r.transport.setLimit
	if r.overrun > 0 {
		overrun := r.overrun
		seams.Sleep = func(ctx context.Context, d time.Duration) error {
			if d > 0 {
				d += overrun
			}
			return waitFor(ctx, d)
		}
	}
	return seams
}

// begin sets up the clock and the transport. In process it must run inside
// the bubble.
func (r *runner) begin() error {
	start, err := startOf(r.scenario)
	if err != nil {
		return err
	}
	if r.socket {
		return r.beginSocket(start)
	}
	return r.beginInProcess(start)
}

// beginSocket gives the run the manual clock the socket pass uses.
func (r *runner) beginSocket(start time.Time) error {
	if r.expected["proxySawConnect"] == "record" {
		if _, err := r.server.connects(true); err != nil {
			return err
		}
	}
	r.manual = newManualClock(start, r.overrun)
	manual := r.manual
	r.clock = runClock{
		now: manual.now, elapsed: manual.elapsed,
		afterFunc: manual.afterFunc,
		sleepTo: func(since time.Duration) {
			_ = manual.advanceTo(context.Background(), since)
		},
	}
	return nil
}

// beginInProcess moves the bubble's clock to the scenario's start and builds
// the scripted transport.
func (r *runner) beginInProcess(start time.Time) error {
	if wait := time.Until(start); wait > 0 {
		_ = waitFor(context.Background(), wait)
	}
	origin := time.Now()
	r.clock = runClock{
		now:     time.Now,
		elapsed: func() time.Duration { return time.Since(origin) },
		afterFunc: func(d time.Duration, call func()) func() {
			timer := time.AfterFunc(max(d, 0), call)
			return func() { timer.Stop() }
		},
		sleepTo: func(since time.Duration) {
			_ = waitFor(context.Background(), since-time.Since(origin))
		},
	}
	basePath := "/v1.1"
	if parsed, err := parseBasePath(r.baseURL); err == nil {
		basePath = parsed
	}
	transport, err := newScriptedTransport(r.scenario, basePath, r.apiKey, origin)
	if err != nil {
		return err
	}
	transport.resolve = r.resolveRef
	r.transport = transport
	return nil
}

// resolveRef gives the value a binding like s1.error.idempotencyKey names.
func (r *runner) resolveRef(ref string) (any, bool) {
	parts := strings.Split(ref, ".")
	if len(parts) < 3 {
		return nil, false
	}
	r.mu.Lock()
	out := r.steps[parts[0]]
	r.mu.Unlock()
	if out == nil {
		return nil, false
	}
	var root any
	switch parts[1] {
	case "error":
		if out.err == nil {
			return nil, false
		}
		root = dumpError(out.err)
	case "value":
		root = dumpValue(out.value)
	case "meta":
		meta := dumpMeta(metaOf(out.value))
		if meta == nil {
			return nil, false
		}
		root = meta
	default:
		return nil, false
	}
	value := pick(root, parts[2:]...)
	return value, value != nil
}

// baseURLPattern keeps the path of a base URL.
func parseBasePath(base string) (string, error) {
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, strings.TrimSuffix(base, "/"), http.NoBody)
	if err != nil {
		return "", fmt.Errorf("parse the base URL: %w", err)
	}
	return request.URL.Path, nil
}

// panicText is the failure a recovered panic becomes.
func panicText(recovered any) string {
	return fmt.Sprintf("panic: %v", recovered)
}
