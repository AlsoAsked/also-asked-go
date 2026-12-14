package alsoasked

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
)

// cfMarkerTransport adds a header to every request it sends: the
// marker-header injected client, a wrapper around the transport.
type cfMarkerTransport struct {
	next http.RoundTripper
}

// RoundTrip sends the request with X-Injected-Client: 1.
func (m cfMarkerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("X-Injected-Client", "1")
	return m.next.RoundTrip(clone) //nolint:wrapcheck // A transparent wrapper.
}

// cfCountingTransport counts the requests it sends: the README's form of an
// injected client.
type cfCountingTransport struct {
	next  http.RoundTripper
	count *int
	mu    *sync.Mutex
}

// RoundTrip counts and sends the request.
func (c cfCountingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c.mu.Lock()
	*c.count++
	c.mu.Unlock()
	return c.next.RoundTrip(req) //nolint:wrapcheck // A transparent wrapper.
}

// cfDeadlineStripper hands the real transport a context with the caller's
// cancellation but no deadline. In the socket pass a call's context reports
// a deadline on the virtual clock, which is long past in real time:
// [net.Dialer] would give up at once.
type cfDeadlineStripper struct {
	next http.RoundTripper
}

// RoundTrip sends the request under a context without the virtual deadline.
func (d cfDeadlineStripper) RoundTrip(req *http.Request) (*http.Response, error) {
	parent := req.Context()
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	stop := context.AfterFunc(parent, cancel)
	response, err := d.next.RoundTrip(req.WithContext(ctx))
	if err != nil {
		stop()
		cancel()
		return nil, err //nolint:wrapcheck // A transparent wrapper.
	}
	response.Body = &cfReleasingBody{body: response.Body, release: func() { stop(); cancel() }}
	return response, nil
}

// cfReleasingBody runs release when the body is closed.
type cfReleasingBody struct {
	body    io.ReadCloser
	release func()
}

// Read reads the wrapped body.
func (b *cfReleasingBody) Read(p []byte) (int, error) {
	return b.body.Read(p) //nolint:wrapcheck // A transparent wrapper.
}

// Close closes the wrapped body and releases the context.
func (b *cfReleasingBody) Close() error {
	defer b.release()
	return b.body.Close() //nolint:wrapcheck // A transparent wrapper.
}

// cfHasDeadlineStep reports whether a step of the scenario gives its call a
// deadline.
func cfHasDeadlineStep(scenario cfJSONObject) bool {
	for _, raw := range cfAsList(scenario["steps"]) {
		step := cfAsObject(raw)
		calls := cfAsList(step["parallel"])
		if len(calls) == 0 {
			calls = []any{step}
		}
		for _, call := range calls {
			if cfHas(cfAsObject(cfAsObject(call)["args"]), "deadline") {
				return true
			}
		}
	}
	return false
}

// injectedClient builds the [http.Client] a scenario's httpClient names, over
// the pass's own transport, or nil when the SDK keeps its own.
func (r *cfRunner) injectedClient(kind string) *http.Client {
	var base http.RoundTripper
	switch {
	case r.transport != nil:
		base = r.transport
	case kind == "marker-header" || kind == "readme-form" || kind == "default-timeout-2s" || cfHasDeadlineStep(r.scenario):
		base = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	if r.socket && base != nil && cfHasDeadlineStep(r.scenario) {
		base = cfDeadlineStripper{next: base}
	}
	switch kind {
	case "marker-header":
		return &http.Client{Transport: cfMarkerTransport{next: base}}
	case "readme-form":
		count := 0
		return &http.Client{Transport: cfCountingTransport{next: base, count: &count, mu: &sync.Mutex{}}}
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

// clientOptions turns the scenario's option names into the SDK's options;
// the runner passes only what the scenario states.
func (r *cfRunner) clientOptions() ([]ClientOption, error) {
	given := cfAsObject(cfAsObject(r.scenario["client"])["options"])
	var options []ClientOption
	for _, name := range cfSortedKeys(given) {
		value := given[name]
		switch name {
		case "environment":
			options = append(options, WithEnvironment(Environment(cfAsString(value))))
		case "baseUrl":
			options = append(options, WithBaseURL(cfReplacePlaceholders(cfAsString(value), r.placeholders)))
		case "maxRetries":
			count, ok := cfAsInt(value)
			if !ok {
				return nil, fmt.Errorf("maxRetries %s isn't an integer", cfShow(value))
			}
			options = append(options, WithMaxRetries(count))
		case "requestTimeout", "maxRetryWait":
			duration, ok := cfDurationArg(value)
			if !ok {
				return nil, fmt.Errorf("%s %s isn't a duration", name, cfShow(value))
			}
			if name == "requestTimeout" {
				options = append(options, WithRequestTimeout(duration))
			} else {
				options = append(options, WithMaxRetryWait(duration))
			}
		case "userAgentSuffix":
			options = append(options, WithUserAgentSuffix(cfAsString(value)))
		case "httpClient":
			// Handled below, after the other options.
		default:
			return nil, fmt.Errorf("unknown client option %s", name)
		}
	}
	if !cfHas(given, "baseUrl") && r.placeholders["injectedBaseUrl"] != "" {
		options = append(options, WithBaseURL(r.placeholders["injectedBaseUrl"]))
	}
	kind := cfAsString(given["httpClient"])
	if client := r.injectedClient(kind); client != nil {
		options = append(options, WithHTTPClient(client))
	}
	return append(options, cfSeamOptions(r.seamSet())...), nil
}

// buildClient builds the client through the public constructor, or fromEnv.
func (r *cfRunner) buildClient() (client *Client, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			client, err = nil, &cfPanicError{value: recovered}
		}
	}()
	options, err := r.clientOptions()
	if err != nil {
		return nil, err
	}
	if cfAsString(cfAsObject(r.scenario["client"])["construct"]) == "fromEnv" {
		return NewClientFromEnv(options...)
	}
	return NewClient(r.apiKey, options...)
}

// cfCallsOf lists the calls of a step: its parallel calls, or itself.
func cfCallsOf(step cfJSONObject) []cfJSONObject {
	list := cfAsList(step["parallel"])
	if len(list) == 0 {
		return []cfJSONObject{step}
	}
	calls := make([]cfJSONObject, 0, len(list))
	for _, item := range list {
		calls = append(calls, cfAsObject(item))
	}
	return calls
}

// callStarts is when each call that a cancel step targets is cancelled.
func cfCancelTimes(scenario cfJSONObject) map[string]time.Duration {
	times := map[string]time.Duration{}
	for _, raw := range cfAsList(scenario["steps"]) {
		step := cfAsObject(raw)
		if target := cfAsString(step["cancel"]); target != "" {
			at, _ := cfAsFloat(step["at"])
			times[target] = cfSecondsOf(at)
		}
	}
	return times
}

// runCall runs one call of a step on its own context.
func (r *cfRunner) runCall(client *Client, call cfJSONObject, cancels map[string]time.Duration) *cfStepOutcome {
	out := &cfStepOutcome{}
	id := cfAsString(call["id"])
	rawArgs := cfAsObject(call["args"])
	resolved, err := cfResolveBindings(rawArgs, r.resolveRef)
	if err != nil {
		out.err = err
		return out
	}
	args := cfAsObject(resolved)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := base
	if duration, ok := cfDurationArg(args["deadline"]); ok {
		stop := r.clock.afterFunc(duration, cancel)
		defer stop()
		ctx = cfVirtualDeadlineContext{Context: base, deadline: r.clock.now().Add(duration)}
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
	out.value, out.err = cfSafeInvoke(ctx, client, cfAsString(call["call"]), args)
	return out
}

// playSteps runs the steps in order, with the calls of a parallel step
// started together.
func (r *cfRunner) playSteps(client *Client) {
	cancels := cfCancelTimes(r.scenario)
	for _, raw := range cfAsList(r.scenario["steps"]) {
		step := cfAsObject(raw)
		if cfHas(step, "cancel") {
			continue
		}
		if at, ok := cfAsFloat(step["at"]); ok {
			target := cfSecondsOf(at)
			if target < r.clock.elapsed()-time.Millisecond {
				r.fail(fmt.Sprintf("step %s: at %s is before the previous step's end", cfAsString(step["id"]), cfShow(step["at"])))
			}
			r.clock.sleepTo(target)
		}
		calls := cfCallsOf(step)
		if len(calls) == 1 {
			r.store(cfAsString(calls[0]["id"]), r.runCall(client, calls[0], cancels))
			continue
		}
		var wg sync.WaitGroup
		for _, call := range calls {
			wg.Go(func() {
				r.store(cfAsString(call["id"]), r.runCall(client, call, cancels))
			})
		}
		wg.Wait()
	}
}

func (r *cfRunner) store(id string, out *cfStepOutcome) {
	r.mu.Lock()
	r.steps[id] = out
	r.mu.Unlock()
}

func (r *cfRunner) fail(text string) {
	r.mu.Lock()
	r.failed = append(r.failed, text)
	r.mu.Unlock()
}

// stepIDs lists the ids of the scenario's call steps, in order.
func (r *cfRunner) stepIDs() []string {
	var ids []string
	for _, raw := range cfAsList(r.scenario["steps"]) {
		step := cfAsObject(raw)
		if cfHas(step, "cancel") {
			continue
		}
		for _, call := range cfCallsOf(step) {
			ids = append(ids, cfAsString(call["id"]))
		}
	}
	return ids
}

// execute runs the scenario and returns its results entry. In process it
// runs inside a synctest bubble.
func (r *cfRunner) execute() (result cfRunResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = cfFailedResult(r.pass, cfPanicText(recovered))
		}
	}()
	if err := r.begin(); err != nil {
		return cfFailedResult(r.pass, err.Error())
	}
	client, buildErr := r.buildClient()
	failures, stop := r.constructFailures(client, buildErr)
	if stop {
		return r.finish(failures, 0)
	}
	realStart := time.Now()
	r.playSteps(client)
	elapsed := r.clock.elapsed()
	var wall time.Duration
	if r.socket {
		wall = time.Since(realStart)
	}
	if client != nil {
		_ = cfSafeClose(client)
	}
	failures = append(failures, r.checkPlayed(elapsed, wall)...)
	return r.finish(failures, elapsed)
}

// cfSafeClose closes a client without letting a panic out.
func cfSafeClose(client *Client) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = &cfPanicError{value: recovered}
		}
	}()
	return client.Close()
}

// finish adds the checks of the transport and the server and builds the
// result.
func (r *cfRunner) finish(failures []string, elapsed time.Duration) cfRunResult {
	failures = append(failures, r.keys.failures()...)
	r.mu.Lock()
	failures = append(failures, r.failed...)
	r.mu.Unlock()
	if r.transport != nil {
		failures = append(failures, r.transport.problems()...)
	}
	if r.session != "" {
		failures = append(failures, r.serverFailures()...)
	}
	if len(failures) > 0 {
		return cfFailedResult(r.pass, failures...)
	}
	result := cfRunResult{status: "passed", passes: []string{r.pass}}
	if r.transport != nil {
		result.trace = r.trace(elapsed)
	}
	return result
}

// serverFailures asks the mock server for its verdict: the wire-level checks
// it ran itself.
func (r *cfRunner) serverFailures() []string {
	verdict, err := r.server.verdict(r.session)
	if err != nil {
		return []string{err.Error()}
	}
	var failures []string
	for _, text := range cfAsStrings(verdict["failures"]) {
		// "exchange x1: method GET, expected DELETE" reads "method GET, ...".
		if _, rest, found := strings.Cut(strings.TrimPrefix(text, "exchange "), ": "); found && strings.HasPrefix(text, "exchange ") {
			text = rest
		}
		failures = append(failures, text)
	}
	if unconsumed := cfAsList(verdict["unconsumed"]); len(unconsumed) > 0 {
		failures = append(failures, "unconsumed "+cfShow(unconsumed))
	}
	var unchecked []string
	for _, item := range cfAsStrings(verdict["unchecked"]) {
		if !strings.Contains(item, "the reset comes before it is read") && !strings.Contains(item, "(checked in process)") {
			unchecked = append(unchecked, item)
		}
	}
	if len(unchecked) > 0 {
		failures = append(failures, "unchecked "+cfShow(unchecked))
	}
	if r.expected["proxySawConnect"] == "record" {
		connects, connectErr := r.server.connects(false)
		if connectErr != nil {
			return append(failures, connectErr.Error())
		}
		if len(connects) == 0 {
			failures = append(failures, "proxySawConnect: the proxy saw no CONNECT, so the SDK's default client ignored HTTPS_PROXY")
		}
	}
	return failures
}

// trace is the normalised in-process trace of a run that passed.
func (r *cfRunner) trace(elapsed time.Duration) cfJSONObject {
	round := func(d time.Duration) float64 { return math.Round(d.Seconds()*100) / 100 }
	r.transport.mu.Lock()
	log := append([]cfLoggedRequest(nil), r.transport.log...)
	laneStart := maps.Clone(r.transport.laneStart)
	origin := r.transport.origin
	r.transport.mu.Unlock()
	requests := make([]any, 0, len(log))
	for _, entry := range log {
		from := origin
		if entry.lane != 0 {
			from = laneStart[entry.lane]
		}
		requests = append(requests, cfJSONObject{"request": entry.request, "at": round(entry.at.Sub(from))})
	}
	steps := cfJSONObject{}
	for _, id := range r.stepIDs() {
		out := r.steps[id]
		switch {
		case out == nil:
			continue
		case out.err == nil:
			steps[id] = cfJSONObject{"ok": true}
		case out.cancelled && errors.Is(out.err, context.Canceled):
			steps[id] = cfJSONObject{"cancelled": true}
		default:
			dump := cfDumpError(out.err)
			steps[id] = cfJSONObject{"error": dump["class"], "retryable": dump["retryable"], "attempts": dump["attempts"]}
		}
	}
	return cfJSONObject{"elapsed": round(elapsed), "requests": requests, "steps": steps}
}
