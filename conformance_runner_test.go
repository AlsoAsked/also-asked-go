package alsoasked

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// cfSequence returns a function that gives the values in order and repeats
// the last.
func cfSequence(values []float64) func() float64 {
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

// cfKeySeam gives the scenario's keys in order and records a request for
// more.
type cfKeySeam struct {
	mu     sync.Mutex
	keys   []string
	asked  int
	custom bool
}

func cfNewKeySeam(scenario cfJSONObject) *cfKeySeam {
	if _, ok := scenario["keys"]; !ok {
		return &cfKeySeam{}
	}
	return &cfKeySeam{keys: cfAsStrings(scenario["keys"]), custom: true}
}

func (k *cfKeySeam) next() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.asked++
	if k.asked <= len(k.keys) {
		return k.keys[k.asked-1]
	}
	return fmt.Sprintf("overflow-key-%04d", k.asked)
}

func (k *cfKeySeam) failures() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.custom && k.asked > len(k.keys) {
		return []string{fmt.Sprintf("the SDK asked for %d keys, but the scenario lists %d", k.asked, len(k.keys))}
	}
	return nil
}

// cfRunClock is the clock the runner itself uses for waits, timers and
// elapsed time.
type cfRunClock struct {
	now       func() time.Time
	afterFunc func(d time.Duration, call func()) (stop func())
	// sleepTo waits until the given virtual time since the scenario start.
	sleepTo func(since time.Duration)
	// elapsed is the virtual time since the scenario start.
	elapsed func() time.Duration
}

// cfStepOutcome is what a call produced.
type cfStepOutcome struct {
	value any
	err   error
	// cancelled is true when the runner's cancel step fired during the call.
	cancelled bool
}

// cfRunResult is one results-file entry.
type cfRunResult struct {
	status        string
	passes        []string
	reason        string
	trace         cfJSONObject
	notApplicable map[string]string
}

func cfFailedResult(pass string, failures ...string) cfRunResult {
	return cfRunResult{status: "failed", passes: []string{pass}, reason: strings.Join(failures[:min(len(failures), 8)], "; ")}
}

// cfRunner plays one scenario or case through one pass.
type cfRunner struct {
	item     cfRunItem
	pass     string
	scenario cfJSONObject
	expected cfJSONObject
	socket   bool
	server   *cfMockServer
	session  string
	apiKey   string

	placeholders map[string]string
	baseURL      string
	clock        cfRunClock
	manual       *cfManualClock
	transport    *cfScriptedTransport
	keys         *cfKeySeam
	random       func() float64
	overrun      time.Duration

	mu     sync.Mutex
	steps  map[string]*cfStepOutcome
	failed []string
}

const cfInProcessMockBase = "http://127.0.0.1/s/inprocess"

// cfInProcessPlaceholders are the URLs an in-process run picks, of the shape
// the server's are.
var cfInProcessPlaceholders = map[string]string{
	"$mockBaseUrl":       cfInProcessMockBase + "/v1.1",
	"$mockSessionUrl":    cfInProcessMockBase,
	"$closedPortBaseUrl": "http://127.0.0.1:1/v1.1",
	"$redirectTargetUrl": "http://localhost/r/inprocess/v1.1/account",
	"$mockProxyUrl":      "http://127.0.0.1",
}

// cfReplacePlaceholders fills the URL placeholders of a text, longest name
// first.
func cfReplacePlaceholders(text string, placeholders map[string]string) string {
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

// cfNewRunner loads a scenario and opens its session when the pass is the
// socket one.
func cfNewRunner(item cfRunItem, pass string, server *cfMockServer) (*cfRunner, error) {
	scenario, err := cfLoadScenario(item.entry, item.caseName)
	if err != nil {
		return nil, err
	}
	r := &cfRunner{
		item: item, pass: pass, scenario: scenario, expected: cfAsObject(scenario["expect"]),
		socket: pass == "socket", server: server, apiKey: cfAPIKeyOf(scenario),
		placeholders: cfInProcessPlaceholders, steps: map[string]*cfStepOutcome{},
		keys: cfNewKeySeam(scenario),
	}
	values := []float64{0}
	if list, ok := scenario["random"]; ok {
		values = nil
		for _, item := range cfAsList(list) {
			number, _ := cfAsFloat(item)
			values = append(values, number)
		}
	}
	r.random = cfSequence(values)
	overrun, _ := cfAsFloat(cfAsObject(scenario["clock"])["sleepOverrun"])
	r.overrun = cfSecondsOf(overrun)
	if r.socket {
		if err := r.openSession(); err != nil {
			return nil, err
		}
	}
	r.baseURL = r.effectiveBaseURL()
	return r, nil
}

// openSession opens the mock server's session of the scenario.
func (r *cfRunner) openSession() error {
	scale := 0.01
	if r.item.entry.hasTag("wire-only") {
		scale = 1
	}
	session, err := r.server.createSession(r.item.entry.id, r.item.caseName, scale)
	if err != nil {
		return err
	}
	r.session = cfAsString(session["id"])
	r.placeholders = map[string]string{}
	for name, value := range cfAsObject(session["placeholders"]) {
		r.placeholders[name] = cfAsString(value)
	}
	client := cfAsObject(r.scenario["client"])
	hasBase := cfAsObject(client["options"])["baseUrl"] != nil || cfAsObject(client["env"])["ALSOASKED_BASE_URL"] != nil
	if !hasBase {
		r.placeholders["injectedBaseUrl"] = cfAsString(session["baseUrl"])
	}
	return nil
}

// effectiveBaseURL is the base URL the scenario's client sends to.
func (r *cfRunner) effectiveBaseURL() string {
	client := cfAsObject(r.scenario["client"])
	base := cfAsString(cfAsObject(client["options"])["baseUrl"])
	if base == "" && cfAsString(client["construct"]) == "fromEnv" {
		base = cfAsString(cfAsObject(client["env"])["ALSOASKED_BASE_URL"])
	}
	if base == "" {
		if injected := r.placeholders["injectedBaseUrl"]; injected != "" {
			return injected
		}
		return "https://sandbox.alsoaskedapi.com/v1.1"
	}
	return cfReplacePlaceholders(base, r.placeholders)
}

// close forgets the session.
func (r *cfRunner) close() {
	if r.session != "" && r.server != nil {
		r.server.forget(r.session)
	}
}

// setEnvironment sets the variables fromEnv and the HTTP stack read, and
// clears the SDK's own so a developer's environment never reaches a
// scenario.
func (r *cfRunner) setEnvironment(t interface{ Setenv(key, value string) }) {
	client := cfAsObject(r.scenario["client"])
	env := cfAsObject(client["env"])
	t.Setenv("ALSOASKED_API_KEY", "")
	t.Setenv("ALSOASKED_BASE_URL", "")
	if cfAsString(client["construct"]) == "fromEnv" {
		t.Setenv("ALSOASKED_API_KEY", r.apiKey)
		if base := cfAsString(env["ALSOASKED_BASE_URL"]); base != "" {
			t.Setenv("ALSOASKED_BASE_URL", cfReplacePlaceholders(base, r.placeholders))
		}
	}
	for _, name := range cfSortedKeys(env) {
		if !strings.HasPrefix(name, "ALSOASKED_") {
			t.Setenv(name, cfReplacePlaceholders(cfAsString(env[name]), r.placeholders))
		}
	}
}

// seamSet builds the seams of this run.
func (r *cfRunner) seamSet() cfRunnerSeams {
	seams := cfRunnerSeams{random: r.random}
	if r.keys.custom {
		seams.newKey = r.keys.next
	}
	if limit, ok := cfDurationArg(cfAsObject(cfAsObject(r.scenario["client"])["seams"])["bodyInactivityLimit"]); ok {
		seams.bodyInactivityLimit = limit
	}
	if r.socket {
		seams.now = r.manual.now
		seams.sleep = r.manual.sleep
		return seams
	}
	seams.onAttempt = r.transport.setLimit
	if r.overrun > 0 {
		overrun := r.overrun
		seams.sleep = func(ctx context.Context, d time.Duration) error {
			if d > 0 {
				d += overrun
			}
			return cfWaitFor(ctx, d)
		}
	}
	return seams
}

// begin sets up the clock and the transport. In process it must run inside
// the bubble.
func (r *cfRunner) begin() error {
	start, err := cfStartOf(r.scenario)
	if err != nil {
		return err
	}
	if r.socket {
		return r.beginSocket(start)
	}
	return r.beginInProcess(start)
}

// beginSocket gives the run the manual clock the socket pass uses.
func (r *cfRunner) beginSocket(start time.Time) error {
	if r.expected["proxySawConnect"] == "record" {
		if _, err := r.server.connects(true); err != nil {
			return err
		}
	}
	r.manual = cfNewManualClock(start, r.overrun)
	manual := r.manual
	r.clock = cfRunClock{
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
func (r *cfRunner) beginInProcess(start time.Time) error {
	if wait := time.Until(start); wait > 0 {
		_ = cfWaitFor(context.Background(), wait)
	}
	origin := time.Now()
	r.clock = cfRunClock{
		now:     time.Now,
		elapsed: func() time.Duration { return time.Since(origin) },
		afterFunc: func(d time.Duration, call func()) func() {
			timer := time.AfterFunc(max(d, 0), call)
			return func() { timer.Stop() }
		},
		sleepTo: func(since time.Duration) {
			_ = cfWaitFor(context.Background(), since-time.Since(origin))
		},
	}
	basePath := "/v1.1"
	if parsed, err := cfParseBasePath(r.baseURL); err == nil {
		basePath = parsed
	}
	transport, err := cfNewScriptedTransport(r.scenario, basePath, r.apiKey, origin)
	if err != nil {
		return err
	}
	transport.resolve = r.resolveRef
	r.transport = transport
	return nil
}

// resolveRef gives the value a binding like s1.error.idempotencyKey names.
func (r *cfRunner) resolveRef(ref string) (any, bool) {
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
		root = cfDumpError(out.err)
	case "value":
		root = cfDumpValue(out.value)
	case "meta":
		meta := cfDumpMeta(cfMetaOf(out.value))
		if meta == nil {
			return nil, false
		}
		root = meta
	default:
		return nil, false
	}
	value := cfPick(root, parts[2:]...)
	return value, value != nil
}

// baseURLPattern keeps the path of a base URL.
func cfParseBasePath(base string) (string, error) {
	request, err := http.NewRequestWithContext(context.Background(), http.MethodGet, strings.TrimSuffix(base, "/"), http.NoBody)
	if err != nil {
		return "", fmt.Errorf("parse the base URL: %w", err)
	}
	return request.URL.Path, nil
}

// cfPanicText is the failure a recovered panic becomes.
func cfPanicText(recovered any) string {
	return fmt.Sprintf("panic: %v", recovered)
}
