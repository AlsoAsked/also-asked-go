package alsoasked_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// markerTransport adds a header to every request it sends: the
// marker-header injected client, a wrapper around the transport.
type markerTransport struct {
	next http.RoundTripper
}

// RoundTrip sends the request with X-Injected-Client: 1.
func (m markerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-Injected-Client", "1")
	return m.next.RoundTrip(clone) //nolint:wrapcheck // A transparent wrapper.
}

// countingTransport counts the requests it sends: the README's form of an
// injected client.
type countingTransport struct {
	next  http.RoundTripper
	count *int
	mu    *sync.Mutex
}

// RoundTrip counts and sends the request.
func (c countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	*c.count++
	c.mu.Unlock()
	return c.next.RoundTrip(req) //nolint:wrapcheck // A transparent wrapper.
}

// deadlineStripper hands the real transport a context with the caller's
// cancellation but no deadline. In the socket pass a call's context reports
// a deadline on the virtual clock, which is long past in real time:
// [net.Dialer] would give up at once.
type deadlineStripper struct {
	next http.RoundTripper
}

// RoundTrip sends the request under a context without the virtual deadline.
func (d deadlineStripper) RoundTrip(req *http.Request) (*http.Response, error) {
	parent := req.Context()
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	stop := context.AfterFunc(parent, cancel)
	response, err := d.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		stop()
		cancel()
		return nil, err //nolint:wrapcheck // A transparent wrapper.
	}
	response.Body = &releasingBody{body: response.Body, release: func() { stop(); cancel() }}
	return response, nil
}

// releasingBody runs release when the body is closed.
type releasingBody struct {
	body    io.ReadCloser
	release func()
}

// Read reads the wrapped body.
func (b *releasingBody) Read(p []byte) (int, error) {
	return b.body.Read(p) //nolint:wrapcheck // A transparent wrapper.
}

// Close closes the wrapped body and releases the context.
func (b *releasingBody) Close() error {
	defer b.release()
	return b.body.Close() //nolint:wrapcheck // A transparent wrapper.
}

// hasDeadlineStep reports whether a step of the scenario gives its call a
// deadline.
func hasDeadlineStep(scenario jsonObject) bool {
	for _, raw := range asList(scenario["steps"]) {
		step := asObject(raw)
		calls := asList(step["parallel"])
		if len(calls) == 0 {
			calls = []any{step}
		}
		for _, call := range calls {
			if has(asObject(asObject(call)["args"]), "deadline") {
				return true
			}
		}
	}
	return false
}

// injectedClient builds the [http.Client] a scenario's httpClient names, over
// the pass's own transport, or nil when the SDK keeps its own.
func (r *runner) injectedClient(kind string) *http.Client {
	var base http.RoundTripper
	switch {
	case r.transport != nil:
		base = r.transport
	case kind == "marker-header" || kind == "readme-form" || kind == "default-timeout-2s" || hasDeadlineStep(r.scenario):
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if r.socket && base != nil && hasDeadlineStep(r.scenario) {
		base = deadlineStripper{next: base}
	}
	switch kind {
	case "marker-header":
		return &http.Client{Transport: markerTransport{next: base}}
	case "readme-form":
		count := 0
		return &http.Client{Transport: countingTransport{next: base, count: &count, mu: &sync.Mutex{}}}
	case "default-timeout-2s":
		return &http.Client{Transport: base, Timeout: 2 * time.Second}
	}
	if base != nil {
		return &http.Client{Transport: base}
	}
	if kind == "default" || kind == "default-with-headers" {
		return &http.Client{}
	}
	return nil
}

// panicHandler is a [slog.Handler] whose Handle records the call and panics:
// the throwing logger of logging/throwing-logger.
type panicHandler struct {
	onCall func()
}

// Enabled reports that every level is enabled.
func (panicHandler) Enabled(context.Context, slog.Level) bool { return true }

// Handle panics, as the throwing logger does.
func (h panicHandler) Handle(context.Context, slog.Record) error {
	if h.onCall != nil {
		h.onCall()
	}
	panic("throwing logger")
}

// WithAttrs returns the same handler.
func (h panicHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

// WithGroup returns the same handler.
func (h panicHandler) WithGroup(string) slog.Handler { return h }

// clientOptions turns the scenario's option names into the SDK's options;
// the runner passes only what the scenario states.
func (r *runner) clientOptions() ([]alsoasked.ClientOption, error) {
	given := asObject(asObject(r.scenario["client"])["options"])
	var options []alsoasked.ClientOption
	for _, name := range sortedKeys(given) {
		value := given[name]
		switch name {
		case "environment":
			options = append(options, alsoasked.WithEnvironment(alsoasked.Environment(asString(value))))
		case "baseUrl":
			options = append(options, alsoasked.WithBaseURL(replacePlaceholders(asString(value), r.placeholders)))
		case "maxRetries":
			count, ok := asInt(value)
			if !ok {
				return nil, fmt.Errorf("maxRetries %s isn't an integer", show(value))
			}
			options = append(options, alsoasked.WithMaxRetries(count))
		case "requestTimeout", "maxRetryWait":
			duration, ok := durationArg(value)
			if !ok {
				return nil, fmt.Errorf("%s %s isn't a duration", name, show(value))
			}
			if name == "requestTimeout" {
				options = append(options, alsoasked.WithRequestTimeout(duration))
			} else {
				options = append(options, alsoasked.WithMaxRetryWait(duration))
			}
		case "userAgentSuffix":
			options = append(options, alsoasked.WithUserAgentSuffix(asString(value)))
		case "httpClient":
			// Handled below, after the other options.
		default:
			return nil, fmt.Errorf("unknown client option %s", name)
		}
	}
	if !has(given, "baseUrl") && r.placeholders["injectedBaseUrl"] != "" {
		options = append(options, alsoasked.WithBaseURL(r.placeholders["injectedBaseUrl"]))
	}
	kind := asString(given["httpClient"])
	if client := r.injectedClient(kind); client != nil {
		options = append(options, alsoasked.WithHTTPClient(client))
	}
	if logger := asString(asObject(asObject(r.scenario["client"])["seams"])["logger"]); logger == "throwing" {
		options = append(options, alsoasked.WithLogger(slog.New(panicHandler{onCall: func() {
			r.mu.Lock()
			r.loggerCalled = true
			r.mu.Unlock()
		}})))
	}
	return append(options, alsoasked.SeamOptions(r.seamSet())...), nil
}

// buildClient builds the client through the public constructor, or fromEnv.
func (r *runner) buildClient() (client *alsoasked.Client, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			client, err = nil, &panicError{value: recovered}
		}
	}()
	options, err := r.clientOptions()
	if err != nil {
		return nil, err
	}
	if asString(asObject(r.scenario["client"])["construct"]) == "fromEnv" {
		return alsoasked.NewClientFromEnv(options...)
	}
	return alsoasked.NewClient(r.apiKey, options...)
}

// callsOf lists the calls of a step: its parallel calls, or itself.
func callsOf(step jsonObject) []jsonObject {
	list := asList(step["parallel"])
	if len(list) == 0 {
		return []jsonObject{step}
	}
	calls := make([]jsonObject, 0, len(list))
	for _, item := range list {
		calls = append(calls, asObject(item))
	}
	return calls
}

// callStarts is when each call that a cancel step targets is cancelled.
func cancelTimes(scenario jsonObject) map[string]time.Duration {
	times := map[string]time.Duration{}
	for _, raw := range asList(scenario["steps"]) {
		step := asObject(raw)
		if target := asString(step["cancel"]); target != "" {
			at, _ := asFloat(step["at"])
			times[target] = secondsOf(at)
		}
	}
	return times
}

// runCall runs one call of a step on its own context.
func (r *runner) runCall(client *alsoasked.Client, call jsonObject, cancels map[string]time.Duration) *stepOutcome {
	out := &stepOutcome{}
	id := asString(call["id"])
	rawArgs := asObject(call["args"])
	resolved, err := resolveBindings(rawArgs, r.resolveRef)
	if err != nil {
		out.bindingErr = err
		return out
	}
	args := asObject(resolved)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := base
	if duration, ok := durationArg(args["deadline"]); ok {
		stop := r.clock.afterFunc(duration, cancel)
		defer stop()
		ctx = virtualDeadlineContext{Context: base, deadline: r.clock.now().Add(duration)}
	}
	if at, ok := cancels[id]; ok {
		var fired bool
		var mu sync.Mutex
		stop := r.clock.afterFunc(at-r.clock.elapsed(), func() {
			mu.Lock()
			fired = true
			mu.Unlock()
			cancel()
		})
		defer func() {
			stop()
			mu.Lock()
			out.cancelled = fired
			mu.Unlock()
		}()
	}
	out.value, out.err = safeInvoke(ctx, client, asString(call["call"]), args)
	return out
}

// playSteps runs the steps in order, with the calls of a parallel step
// started together.
func (r *runner) playSteps(client *alsoasked.Client) {
	cancels := cancelTimes(r.scenario)
	for _, raw := range asList(r.scenario["steps"]) {
		step := asObject(raw)
		if has(step, "cancel") {
			continue
		}
		if at, ok := asFloat(step["at"]); ok {
			target := secondsOf(at)
			if target < r.clock.elapsed()-time.Millisecond {
				r.fail(fmt.Sprintf("step %s: at %s is before the previous step's end", asString(step["id"]), show(step["at"])))
			}
			r.clock.sleepTo(target)
		}
		calls := callsOf(step)
		if len(calls) == 1 {
			r.store(asString(calls[0]["id"]), r.runCall(client, calls[0], cancels))
			continue
		}
		var wg sync.WaitGroup
		for _, call := range calls {
			wg.Go(func() {
				r.store(asString(call["id"]), r.runCall(client, call, cancels))
			})
		}
		wg.Wait()
	}
}

func (r *runner) store(id string, out *stepOutcome) {
	r.mu.Lock()
	r.steps[id] = out
	r.mu.Unlock()
}

func (r *runner) fail(text string) {
	r.mu.Lock()
	r.failed = append(r.failed, text)
	r.mu.Unlock()
}

// stepIDs lists the ids of the scenario's call steps, in order.
func (r *runner) stepIDs() []string {
	var ids []string
	for _, raw := range asList(r.scenario["steps"]) {
		step := asObject(raw)
		if has(step, "cancel") {
			continue
		}
		for _, call := range callsOf(step) {
			ids = append(ids, asString(call["id"]))
		}
	}
	return ids
}

// execute runs the scenario and returns its raw observation. In process it
// runs inside a synctest bubble.
func (r *runner) execute() (observation jsonObject, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			observation, err = nil, errors.New(panicText(recovered))
		}
	}()
	if err := r.begin(); err != nil {
		return nil, err
	}
	if rawExpected, hasConstruct := r.expected["construct"]; hasConstruct {
		expected := asObject(rawExpected)
		client, buildErr := r.buildClient()
		construct := observeConstruct(expected, client, buildErr)
		if buildErr != nil || has(expected, "error") {
			observation := jsonObject{"kind": "scenario", "pass": r.pass, "construct": construct}
			if !r.socket {
				observation["requests"] = r.requestsTrace()
			}
			return observation, nil
		}
		return r.observeSteps(client, construct)
	}
	client, buildErr := r.buildClient()
	if buildErr != nil {
		return nil, fmt.Errorf("unexpected construction error: %s", describeError(buildErr))
	}
	return r.observeSteps(client, nil)
}

// observeSteps plays the scenario's steps and records the raw observation.
func (r *runner) observeSteps(client *alsoasked.Client, construct jsonObject) (jsonObject, error) {
	startedAt := r.clock.elapsed()
	realStart := time.Now()
	r.playSteps(client)
	elapsed := r.clock.elapsed() - startedAt
	realTime := time.Since(realStart)
	r.mu.Lock()
	failures := append([]string(nil), r.failed...)
	r.mu.Unlock()
	if len(failures) > 0 {
		return nil, errors.New(strings.Join(failures, "; "))
	}
	expectedSteps := asObject(r.expected["steps"])
	steps := jsonObject{}
	for _, id := range r.stepIDs() {
		r.mu.Lock()
		out := r.steps[id]
		r.mu.Unlock()
		if out == nil {
			continue
		}
		steps[id] = observeOutcome(out, asObject(expectedSteps[id]))
	}
	observation := jsonObject{
		"kind":      "scenario",
		"pass":      r.pass,
		"steps":     steps,
		"startedAt": startedAt.Seconds(),
		"elapsed":   elapsed.Seconds(),
		"keysAsked": r.keys.count(),
	}
	if _, ok := asObject(r.expected)["loggerCalled"]; ok {
		r.mu.Lock()
		observation["loggerCalled"] = r.loggerCalled
		r.mu.Unlock()
	}
	if construct != nil {
		observation["construct"] = construct
	}
	if r.socket {
		observation["realTime"] = realTime.Seconds()
	}
	if !r.socket {
		observation["requests"] = r.requestsTrace()
	}
	if r.session != "" {
		verdict, err := r.server.verdict(r.session)
		if err != nil {
			return nil, err
		}
		observation["server"] = jsonObject{
			"failures":   listOrEmpty(verdict["failures"]),
			"unconsumed": listOrEmpty(verdict["unconsumed"]),
			"unchecked":  listOrEmpty(verdict["unchecked"]),
		}
	}
	if tracer, ok := r.server.(requestTracer); ok && r.session != "" {
		if requests := tracer.requests(r.session); requests != nil {
			observation["requests"] = requests
		}
	}
	if r.expected["proxySawConnect"] == "record" {
		connects, err := r.server.connects(false)
		if err != nil {
			return nil, err
		}
		observation["proxySawConnect"] = len(connects) > 0
	}
	return observation, nil
}

// requestsTrace returns the in-process transport's request trace, an empty
// list when no request was sent.
func (r *runner) requestsTrace() []any {
	if r.transport != nil {
		return r.transport.requests()
	}
	return []any{}
}

// listOrEmpty returns a JSON list, or an empty one when the value isn't a
// list.
func listOrEmpty(value any) []any {
	if list := asList(value); list != nil {
		return list
	}
	return []any{}
}
