package alsoasked_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	alsoasked "github.com/AlsoAsked/also-asked-go"
)

// outcomeKeys are the keys an outcome expectation may have; any other
// fails the run.
var outcomeKeys = map[string]bool{
	"error": true, "cancelled": true, "value": true, "meta": true, "stringFormsOmit": true, "secretsAbsent": true,
}

// expectKeys are the keys the top level of `expect` may have.
var expectKeys = map[string]bool{
	"construct": true, "distinctIdempotencyKeys": true, "distinctSteps": true, "elapsed": true, "proxySawConnect": true,
	"realTime": true, "steps": true,
}

// errorSkipKeys are the keys of an error expectation that have a check of
// their own.
var errorSkipKeys = map[string]bool{
	"class": true, "messageContains": true, "messageNotContains": true, "present": true, "absent": true,
	"fields": true, "secretsAbsent": true, "bodyExcerptLength": true, "argument": true,
	"hasCause": true, "serialisedKeeps": true, "serialisedDrops": true, "searchInputsOmit": true,
}

// errorKeys are the keys an error expectation may have: the keys with a check
// of their own and the error fields the dump holds.
var errorKeys = func() map[string]bool {
	keys := map[string]bool{}
	for key := range errorSkipKeys {
		keys[key] = true
	}
	for _, field := range errorFields {
		keys[field[0]] = true
	}
	return keys
}()

// metaKeys are the keys a meta expectation may have: the dumped metadata
// fields and the present/absent lists.
var metaKeys = map[string]bool{
	"requestId": true, "rayId": true, "credits": true, "rateLimit": true, "retryAfter": true,
	"idempotencyKey": true, "replayed": true, "present": true, "absent": true,
}

// bindings resolves the $ref values inside an expectation.
func (r *runner) bindings(value any) any {
	resolved, err := resolveBindings(value, r.resolveRef)
	if err != nil {
		return value
	}
	return resolved
}

// constructFailures checks expect.construct against what the constructor
// returned. stop is true when the steps must not run: the client wasn't
// built.
func (r *runner) constructFailures(client *alsoasked.Client, buildErr error) (failures []string, stop bool) {
	want, expected := r.expected["construct"], r.expected["construct"] != nil
	if !expected {
		if buildErr != nil {
			return []string{"unexpected construction error: " + describeError(buildErr)}, true
		}
		return nil, false
	}
	outcome := asObject(want)
	for key := range outcome {
		if !outcomeKeys[key] {
			return []string{"c1: unknown expectation key " + key}, true
		}
	}
	if wantError := asObject(outcome["error"]); wantError != nil {
		if buildErr == nil {
			return []string{"c1: construction succeeded"}, true
		}
		return r.checkError("c1", buildErr, wantError, []string{r.apiKey}), true
	}
	if buildErr != nil {
		return []string{"c1: unexpected construction error: " + describeError(buildErr)}, true
	}
	environment := any(nil)
	if value := string(client.Environment()); value != "" {
		environment = value
	}
	dump := jsonObject{"environment": environment, "baseUrl": alsoasked.ClientBaseURL(client), "defaults": alsoasked.ResolvedDefaults(client)}
	failures = mismatches(dump, outcome["value"], "c1")
	if problem := checkSecretsAbsent(outcome["secretsAbsent"], valueForms(client), []string{r.apiKey}); problem != "" {
		failures = append(failures, "c1: secretsAbsent: "+problem)
	}
	return failures, false
}

// describeError names an error's class and message.
func describeError(err error) string {
	return errorClass(err) + ": " + safeError(err)
}

// checkPlayed checks what the scenario says about the steps: the real-time
// ceiling, the keys, each step's outcome and the elapsed bounds.
func (r *runner) checkPlayed(elapsed, wall time.Duration) []string {
	var failures []string
	for key := range r.expected {
		if !expectKeys[key] {
			failures = append(failures, "unknown expectation key "+key)
		}
	}
	steps := asObject(r.expected["steps"])
	for _, id := range sortedKeys(steps) {
		out := r.steps[id]
		if out == nil {
			failures = append(failures, id+": the scenario has no such step")
			continue
		}
		failures = append(failures, r.checkOutcome(id, out, asObject(steps[id]))...)
	}
	for _, id := range r.stepIDs() {
		if _, ok := steps[id]; !ok {
			failures = append(failures, id+": the scenario step has no expectation")
		}
	}
	failures = append(failures, r.checkDistinctKeys()...)
	failures = append(failures, r.checkDistinctSteps()...)
	return append(failures, r.checkTiming(elapsed, wall)...)
}

// checkDistinctKeys checks that the exchanges named by distinctIdempotencyKeys
// carry different keys.
func (r *runner) checkDistinctKeys() []string {
	distinct := asStrings(r.expected["distinctIdempotencyKeys"])
	if len(distinct) == 0 || r.transport == nil {
		return nil
	}
	seen := map[string]bool{}
	keys := r.transport.keysOf(distinct)
	if len(keys) != len(distinct) {
		return []string{fmt.Sprintf(
			"distinctIdempotencyKeys: %d exchanges named, %d keyed requests found",
			len(distinct), len(keys),
		)}
	}
	for _, key := range keys {
		if seen[key] {
			return []string{"distinctIdempotencyKeys: Idempotency-Key values of " + strings.Join(distinct, ", ") + " must all differ"}
		}
		seen[key] = true
	}
	return nil
}

// checkDistinctSteps checks that the steps named by distinctSteps each
// returned a value and that every value differs, using the normalised dump as
// the stable form.
func (r *runner) checkDistinctSteps() []string {
	steps := asStrings(r.expected["distinctSteps"])
	if len(steps) == 0 {
		return nil
	}
	seen := map[string]string{}
	var failures []string
	for _, id := range steps {
		out := r.steps[id]
		if out == nil || out.err != nil || out.value == nil {
			failures = append(failures, fmt.Sprintf("distinctSteps: step %s returned no value", id))
			continue
		}
		value := serialise(dumpValue(out.value))
		if first, duplicate := seen[value]; duplicate {
			failures = append(failures, fmt.Sprintf("distinctSteps: steps %s and %s returned equal values", first, id))
			continue
		}
		seen[value] = id
	}
	return failures
}

// checkTiming checks the elapsed bounds and the real-time ceiling. A malformed
// bound fails the run rather than being skipped.
//
//nolint:gocognit // one branch per expected timing bound
func (r *runner) checkTiming(elapsed, wall time.Duration) []string {
	var failures []string
	if value, present := r.expected["realTime"]; present {
		ceiling, bounds := asObject(value), asObject(value)
		for _, key := range sortedKeys(bounds) {
			if key != "max" {
				failures = append(failures, "realTime: unknown expectation key "+key)
			}
		}
		ceilingValue, ok := asFloat(ceiling["max"])
		switch {
		case bounds == nil || !ok:
			failures = append(failures, "realTime: max isn't a number")
		case wall.Seconds() > ceilingValue:
			failures = append(failures, fmt.Sprintf(
				"realTime: the call took %.2f real seconds, over the %s s ceiling",
				wall.Seconds(), formatSeconds(secondsOf(ceilingValue)),
			))
		}
	}
	if value, present := r.expected["elapsed"]; present {
		bounds := asObject(value)
		if bounds == nil {
			failures = append(failures, "elapsed: expectation isn't an object")
		} else {
			for _, key := range sortedKeys(bounds) {
				if key != "min" && key != "max" {
					failures = append(failures, "elapsed: unknown expectation key "+key)
				}
			}
			low, lowOK := asFloat(bounds["min"])
			high, highOK := asFloat(bounds["max"])
			switch {
			case !lowOK:
				failures = append(failures, "elapsed: min isn't a number")
			case !highOK:
				failures = append(failures, "elapsed: max isn't a number")
			default:
				const slack = 1e-6
				if got := elapsed.Seconds(); got < low-slack || got > high+slack {
					failures = append(failures, fmt.Sprintf("elapsed %s outside %s", formatSeconds(elapsed), show(bounds)))
				}
			}
		}
	}
	return failures
}

// stepSecrets are the secrets a step's forms must not show: the API key, and
// the signing key of the webhook vector the step verifies.
func (r *runner) stepSecrets(id string) []string {
	secrets := []string{r.apiKey}
	for _, raw := range asList(r.scenario["steps"]) {
		for _, call := range callsOf(asObject(raw)) {
			if asString(call["id"]) != id {
				continue
			}
			if name := asString(asObject(call["args"])["vector"]); name != "" {
				if vector, err := loadVector(name); err == nil {
					secrets = append(secrets, asString(vector["signingKey"]))
				}
			}
		}
	}
	return secrets
}

// checkOutcome checks one step's outcome against its expectation.
func (r *runner) checkOutcome(id string, out *stepOutcome, expected jsonObject) []string {
	for _, key := range sortedKeys(expected) {
		if !outcomeKeys[key] {
			return []string{fmt.Sprintf("%s: unknown expectation key %s", id, key)}
		}
	}
	secrets := r.stepSecrets(id)
	switch {
	case has(expected, "error"):
		if out.err == nil {
			return []string{fmt.Sprintf("%s: expected error %s, got a value", id, asString(asObject(expected["error"])["class"]))}
		}
		return r.checkError(id, out.err, asObject(expected["error"]), secrets)
	case has(expected, "cancelled"):
		return r.checkCancelled(id, out)
	case out.err != nil:
		return []string{fmt.Sprintf("%s: unexpected error %s", id, describeError(out.err))}
	}
	var failures []string
	if want := asObject(expected["meta"]); want != nil {
		failures = append(failures, r.checkMeta(id, out.value, want)...)
	}
	if has(expected, "value") {
		failures = append(failures, r.checkValue(id, out.value, expected, secrets)...)
	}
	return failures
}

func describeOutcome(out *stepOutcome) string {
	if out.err != nil {
		return describeError(out.err)
	}
	return "a value"
}

// checkMeta checks the response metadata of a step's value.
//
//nolint:gocognit // one branch per expected metadata shape
func (r *runner) checkMeta(id string, value any, want jsonObject) []string {
	meta := dumpMeta(metaOf(value))
	if meta == nil {
		return []string{id + ": meta missing"}
	}
	var failures []string
	for _, name := range sortedKeys(want) {
		if !metaKeys[name] {
			failures = append(failures, fmt.Sprintf("%s: unknown meta expectation key %s", id, name))
		}
	}
	for _, name := range asStrings(want["present"]) {
		if !metaKeys[name] || name == "present" || name == "absent" {
			failures = append(failures, fmt.Sprintf("%s: unknown meta field %s", id, name))
			continue
		}
		if name == "replayed" {
			failures = append(failures, id+": meta.replayed is a value, not a presence field")
			continue
		}
		if meta[name] == nil {
			failures = append(failures, fmt.Sprintf("%s: meta.%s missing", id, name))
		}
	}
	for _, name := range asStrings(want["absent"]) {
		if !metaKeys[name] || name == "present" || name == "absent" {
			failures = append(failures, fmt.Sprintf("%s: unknown meta field %s", id, name))
			continue
		}
		if name == "replayed" {
			failures = append(failures, id+": meta.replayed is a value, not an absence field")
			continue
		}
		if meta[name] != nil {
			failures = append(failures, fmt.Sprintf("%s: meta.%s present", id, name))
		}
	}
	for _, name := range sortedKeys(want) {
		if name == "present" || name == "absent" || !metaKeys[name] {
			continue
		}
		if name == "replayed" {
			if problem := checkReplayed(meta[name], r.bindings(want[name])); problem != "" {
				failures = append(failures, fmt.Sprintf("%s: meta.%s mismatch: %s", id, name, problem))
			}
			continue
		}
		if problems := mismatches(meta[name], r.bindings(want[name]), name); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: meta.%s mismatch: %s", id, name, problems[0]))
		}
	}
	return failures
}

// checkCancelled checks a cancellation: the context's own error when the
// call had no ambiguous POST /search, and an outcome-unknown error wrapping
// it after an ambiguous attempt.
func (r *runner) checkCancelled(id string, out *stepOutcome) []string {
	if !out.cancelled || out.err == nil || !errors.Is(out.err, context.Canceled) {
		return []string{fmt.Sprintf("%s: expected cancellation, got %s", id, describeOutcome(out))}
	}
	wantUnknown := r.cancelledExpectsOutcomeUnknown(id)
	_, isUnknown := errors.AsType[*alsoasked.SearchOutcomeUnknownError](out.err)
	if wantUnknown {
		if !isUnknown {
			return []string{fmt.Sprintf(
				"%s: cancelled: expected *SearchOutcomeUnknownError after an ambiguous POST /search, got %s",
				id, describeError(out.err),
			)}
		}
		return nil
	}
	if isUnknown || out.err != context.Canceled { //nolint:errorlint // the contract requires the plain sentinel, not a wrapped one
		return []string{fmt.Sprintf("%s: cancelled: expected plain context.Canceled, got %s", id, describeError(out.err))}
	}
	return nil
}

// cancelledExpectsOutcomeUnknown reports whether the scenario's script has an
// ambiguous POST /search attempt for the cancelled step: one sent before the
// cancel that either had no complete response or ended on a response that
// doesn't prove no search exists. A complete 2xx before the cancel makes the
// search known, so a later cancel ends with the context's own error.
func (r *runner) cancelledExpectsOutcomeUnknown(id string) bool {
	cancelAt, ok := cancelTimeOf(r.scenario, id)
	if !ok {
		return false
	}
	known, ambiguous := false, false
	for _, raw := range asList(r.scenario["exchanges"]) {
		exchange := asObject(raw)
		if asString(exchange["step"]) != id {
			continue
		}
		request := asObject(exchange["request"])
		if asString(request["method"]) != http.MethodPost || asString(request["path"]) != "/search" {
			continue
		}
		start := requestWindowStart(request)
		if start > cancelAt {
			continue
		}
		reply := asObject(exchange["reply"])
		if !replyCompleteBefore(reply, start, cancelAt) {
			ambiguous = true
			continue
		}
		if status := replyStatus(reply); asString(reply["fault"]) == "" && status >= 200 && status < 300 {
			known, ambiguous = true, false
			continue
		}
		if replyAmbiguous(reply) {
			ambiguous = true
		}
	}
	return ambiguous && !known
}

// cancelTimeOf returns the virtual time at which the scenario cancels id.
func cancelTimeOf(scenario jsonObject, id string) (float64, bool) {
	for _, raw := range asList(scenario["steps"]) {
		step := asObject(raw)
		if asString(step["cancel"]) != id {
			continue
		}
		at, ok := asFloat(step["at"])
		return at, ok
	}
	return 0, false
}

// requestWindowStart returns the earliest virtual time the request may be
// sent.
func requestWindowStart(request jsonObject) float64 {
	window := asList(request["window"])
	if len(window) != 2 {
		return 0
	}
	start, _ := asFloat(window[0])
	return start
}

// replyCompleteBefore reports whether the exchange's reply would be read
// whole before the cancel time.
func replyCompleteBefore(reply jsonObject, start, cancelAt float64) bool {
	if asString(reply["fault"]) != "" {
		return false
	}
	delay, _ := asFloat(reply["delayHeaders"])
	gap, _ := asFloat(reply["bodyGap"])
	return start+delay+gap <= cancelAt
}

// replyStatus returns a reply's status, 200 when the script leaves it out.
func replyStatus(reply jsonObject) int {
	if status, ok := asInt(reply["status"]); ok {
		return status
	}
	return http.StatusOK
}

// replyAmbiguous reports whether a complete POST /search reply leaves the
// search's outcome unknown under the contract's retry table: a typed
// idempotency conflict, or any 5xx except 525 and 526 whose body type isn't
// exactly internal_server.
func replyAmbiguous(reply jsonObject) bool {
	status := replyStatus(reply)
	body := asObject(asObject(reply["body"])["json"])
	switch status {
	case http.StatusConflict:
		return asString(body["status"]) == "idempotency_key_in_progress"
	case 525, 526:
		return false
	default:
		return status >= 500 && status < 600 && asString(body["status"]) != "internal_server"
	}
}

// checkValue checks a step's value against the scenario's, and that the
// named fields stay out of its string forms.
func (r *runner) checkValue(id string, value any, expected jsonObject, secrets []string) []string {
	var failures []string
	dump := dumpValue(value)
	for _, name := range asStrings(expected["stringFormsOmit"]) {
		if !hasDumpField(dump, name) {
			failures = append(failures, fmt.Sprintf("%s: stringFormsOmit names a field the dumped value doesn't have: %s", id, name))
			continue
		}
		text := fmt.Sprint(pick(dump, name))
		if problem := checkStringFormsOmit(printForms(value), []string{text}); problem != "" {
			failures = append(failures, fmt.Sprintf("%s: stringFormsOmit: %s", id, problem))
		}
	}
	failures = append(failures, mismatches(dump, r.bindings(expected["value"]), id)...)
	if problem := checkSecretsAbsent(expected["secretsAbsent"], valueForms(value), secrets); problem != "" {
		failures = append(failures, id+": secretsAbsent: "+problem)
	}
	return failures
}

// hasDumpField reports whether a dotted field path exists in a dumped value.
func hasDumpField(value any, name string) bool {
	current := value
	for part := range strings.SplitSeq(name, ".") {
		object := asObject(current)
		if object == nil {
			return false
		}
		next, present := object[part]
		if !present {
			return false
		}
		current = next
	}
	return true
}

// checkError checks the error a step must have returned: its class, fields,
// message, and that no secret leaked into it.
func (r *runner) checkError(id string, err error, want jsonObject, secrets []string) []string {
	dump := dumpError(err)
	var failures []string
	if got := asString(dump["class"]); got != asString(want["class"]) {
		failures = append(failures, fmt.Sprintf("%s: error %s != %s", id, got, asString(want["class"])))
	}
	for _, key := range sortedKeys(want) {
		if !errorKeys[key] {
			failures = append(failures, fmt.Sprintf("%s: unknown error expectation key %s", id, key))
			continue
		}
		if errorSkipKeys[key] {
			continue
		}
		if key == "requestIds" {
			if problem := checkRequestIDs(dump[key], r.bindings(want[key])); problem != "" {
				failures = append(failures, id+": "+problem)
			}
			continue
		}
		if problems := mismatches(dump[key], r.bindings(want[key]), key); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: %s %s != %s", id, key, show(dump[key]), show(want[key])))
		}
	}
	failures = append(failures, checkErrorExtras(id, err, dump, want)...)
	failures = append(failures, checkPresence(id, dump, want)...)
	failures = append(failures, checkMessage(id, dump, want)...)
	if problem := checkSecretsAbsent(want["secretsAbsent"], errorForms(err), secrets); problem != "" {
		failures = append(failures, id+": secretsAbsent: "+problem)
	}
	return failures
}

// checkErrorExtras checks the keys with a check of their own: the excerpt
// length, the argument, the fields and the cause keys.
func checkErrorExtras(id string, err error, dump, want jsonObject) []string {
	var failures []string
	if limit, ok := asInt(want["bodyExcerptLength"]); ok {
		if got := utf8.RuneCountInString(asString(dump["bodyExcerpt"])); got != limit {
			failures = append(failures, fmt.Sprintf("%s: bodyExcerptLength %d != %d", id, got, limit))
		}
	}
	failures = append(failures, checkArgument(id, dump, want)...)
	fields := asObject(want["fields"])
	for _, name := range sortedKeys(fields) {
		if problems := mismatches(dump[name], fields[name], name); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: field %s %s != %s", id, name, show(dump[name]), show(fields[name])))
		}
	}
	// Go errors have no serialised form, so serialisedKeeps and serialisedDrops have nothing to read.
	if problem := checkHasCause(causeOf(err), want["hasCause"]); problem != "" {
		failures = append(failures, id+": hasCause: "+problem)
	}
	if problem := checkSearchInputsOmit(want["searchInputsOmit"], dump["searchInputs"]); problem != "" {
		return append(failures, id+": searchInputsOmit: "+problem)
	}
	return failures
}

// checkSecretsAbsent returns why one of the forms leaks a secret when the
// expectation asks for no leak.
func checkSecretsAbsent(wanted any, forms, secrets []string) string {
	if asBool(wanted) && leakedSecret(forms, secrets) {
		return "a secret appears in a message or string form"
	}
	return ""
}

// checkStringFormsOmit returns why one of the texts appears in a string form.
func checkStringFormsOmit(forms, texts []string) string {
	if text, shown := shownText(forms, texts); shown {
		return fmt.Sprintf("a string form shows %q", text)
	}
	return ""
}

// checkMessageNotContains returns why a message holds forbidden text.
func checkMessageNotContains(message string, wanted any, values map[string]string) string {
	for _, text := range asStrings(wanted) {
		if part := fill(text, values); strings.Contains(message, part) {
			return fmt.Sprintf("message contains %q", part)
		}
	}
	return ""
}

// checkReplayed returns why a response's replayed flag differs.
func checkReplayed(actual, wanted any) string {
	if got, ok := actual.(bool); !ok || got != asBool(wanted) {
		return "meta.replayed differs"
	}
	return ""
}

// checkRequestIDs returns why an error's request IDs differ, order included.
func checkRequestIDs(actual, wanted any) string {
	if show(actual) == show(wanted) {
		return ""
	}
	return fmt.Sprintf("requestIds %s != %s", show(actual), show(wanted))
}

// checkHasCause returns why an error's cause differs from the expectation.
func checkHasCause(actual, wanted any) string {
	wantedCause, ok := wanted.(bool)
	if !ok {
		return ""
	}
	if wantedCause && actual == nil {
		return "the error dropped its cause"
	}
	if !wantedCause && actual != nil {
		return "the error kept a cause it must not have"
	}
	return ""
}

// checkSearchInputsOmit returns why an error's serialised search inputs hold
// a value they must omit.
func checkSearchInputsOmit(wanted, searchInputs any) string {
	text := serialise(searchInputs)
	for _, item := range asStrings(wanted) {
		if strings.Contains(text, item) {
			return "searchInputs holds a value it must omit"
		}
	}
	return ""
}

// checkArgument checks an InvalidArgumentError's argument: literal text
// with the SDK's names filled in, or a pattern.
func checkArgument(id string, dump, want jsonObject) []string {
	wanted, ok := want["argument"]
	if !ok {
		return nil
	}
	got := asString(dump["argument"])
	if text, isText := wanted.(string); isText {
		if filled := fill(text, nil); got != filled {
			return []string{fmt.Sprintf("%s: argument %q != %q", id, got, filled)}
		}
		return nil
	}
	if pattern, err := regexp.Compile(asString(asObject(wanted)["pattern"])); err != nil || !pattern.MatchString(got) {
		return []string{fmt.Sprintf("%s: argument %q != %s", id, got, show(wanted))}
	}
	return nil
}

// checkPresence checks which of the five response fields the error
// carries.
func checkPresence(id string, dump, want jsonObject) []string {
	var failures []string
	for _, name := range asStrings(want["present"]) {
		if dump[name] == nil {
			failures = append(failures, fmt.Sprintf("%s: present %s missing", id, name))
		}
	}
	for _, name := range asStrings(want["absent"]) {
		if dump[name] != nil {
			failures = append(failures, fmt.Sprintf("%s: absent %s present", id, name))
		}
	}
	return failures
}

// checkMessage checks the message against the required and forbidden text
// and for a sentence it says twice.
func checkMessage(id string, dump, want jsonObject) []string {
	var failures []string
	message := asString(dump["message"])
	values := map[string]string{}
	for _, name := range []string{"idempotencyKey", "searchId"} {
		if text := asString(dump[name]); text != "" {
			values[name] = text
		}
	}
	for _, text := range asStrings(want["messageContains"]) {
		if part := fill(text, values); !strings.Contains(message, part) {
			failures = append(failures, fmt.Sprintf("%s: message lacks %q", id, part))
		}
	}
	if problem := checkMessageNotContains(message, want["messageNotContains"], values); problem != "" {
		failures = append(failures, id+": "+problem)
	}
	for _, repeated := range repeatedSentences(message) {
		failures = append(failures, fmt.Sprintf("%s: %s", id, repeated))
	}
	return failures
}
