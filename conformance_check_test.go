package alsoasked

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// cfOutcomeKeys are the keys an outcome expectation may have; any other
// fails the run.
var cfOutcomeKeys = map[string]bool{
	"error": true, "cancelled": true, "value": true, "meta": true, "stringFormsOmit": true, "secretsAbsent": true,
}

// cfExpectKeys are the keys the top level of `expect` may have.
var cfExpectKeys = map[string]bool{
	"construct": true, "distinctIdempotencyKeys": true, "elapsed": true, "proxySawConnect": true,
	"realTime": true, "steps": true,
}

// cfErrorSkipKeys are the keys of an error expectation that have a check of
// their own.
var cfErrorSkipKeys = map[string]bool{
	"class": true, "messageContains": true, "messageNotContains": true, "present": true, "absent": true,
	"fields": true, "secretsAbsent": true, "bodyExcerptLength": true, "argument": true,
	"hasCause": true, "serialisedKeeps": true, "serialisedDrops": true, "searchInputsOmit": true,
}

// bindings resolves the $ref values inside an expectation.
func (r *cfRunner) bindings(value any) any {
	resolved, err := cfResolveBindings(value, r.resolveRef)
	if err != nil {
		return value
	}
	return resolved
}

// constructFailures checks expect.construct against what the constructor
// returned. stop is true when the steps must not run: the client wasn't
// built.
func (r *cfRunner) constructFailures(client *Client, buildErr error) (failures []string, stop bool) {
	want, expected := r.expected["construct"], r.expected["construct"] != nil
	if !expected {
		if buildErr != nil {
			return []string{"unexpected construction error: " + cfDescribeError(buildErr)}, true
		}
		return nil, false
	}
	outcome := cfAsObject(want)
	for key := range outcome {
		if !cfOutcomeKeys[key] {
			return []string{"c1: unknown expectation key " + key}, true
		}
	}
	if wantError := cfAsObject(outcome["error"]); wantError != nil {
		if buildErr == nil {
			return []string{"c1: construction succeeded"}, true
		}
		return r.checkError("c1", buildErr, wantError, []string{r.apiKey}), true
	}
	if buildErr != nil {
		return []string{"c1: unexpected construction error: " + cfDescribeError(buildErr)}, true
	}
	environment := any(nil)
	if value := string(client.Environment()); value != "" {
		environment = value
	}
	dump := cfJSONObject{"environment": environment, "baseUrl": cfClientBaseURL(client), "defaults": cfResolvedDefaults(client)}
	failures = cfMismatches(dump, outcome["value"], "c1")
	if cfAsBool(outcome["secretsAbsent"]) {
		if cfLeakedSecret(cfValueForms(client), []string{r.apiKey}) {
			failures = append(failures, "c1: secretsAbsent: a secret appears in the client")
		}
	}
	return failures, false
}

// cfDescribeError names an error's class and message.
func cfDescribeError(err error) string {
	return cfErrorClass(err) + ": " + cfSafeError(err)
}

// checkPlayed checks what the scenario says about the steps: the real-time
// ceiling, the keys, each step's outcome and the elapsed bounds.
func (r *cfRunner) checkPlayed(elapsed, wall time.Duration) []string {
	var failures []string
	for key := range r.expected {
		if !cfExpectKeys[key] {
			failures = append(failures, "unknown expectation key "+key)
		}
	}
	steps := cfAsObject(r.expected["steps"])
	for _, id := range cfSortedKeys(steps) {
		out := r.steps[id]
		if out == nil {
			failures = append(failures, id+": the scenario has no such step")
			continue
		}
		failures = append(failures, r.checkOutcome(id, out, cfAsObject(steps[id]))...)
	}
	failures = append(failures, r.checkDistinctKeys()...)
	return append(failures, r.checkTiming(elapsed, wall)...)
}

// checkDistinctKeys checks that the exchanges named by distinctIdempotencyKeys
// carry different keys.
func (r *cfRunner) checkDistinctKeys() []string {
	distinct := cfAsStrings(r.expected["distinctIdempotencyKeys"])
	if len(distinct) == 0 || r.transport == nil {
		return nil
	}
	seen := map[string]bool{}
	for _, key := range r.transport.keysOf(distinct) {
		if seen[key] {
			return []string{"distinctIdempotencyKeys: Idempotency-Key values of " + strings.Join(distinct, ", ") + " must all differ"}
		}
		seen[key] = true
	}
	return nil
}

// checkTiming checks the elapsed bounds and the real-time ceiling.
func (r *cfRunner) checkTiming(elapsed, wall time.Duration) []string {
	var failures []string
	if ceiling, ok := cfAsFloat(cfAsObject(r.expected["realTime"])["max"]); ok && wall.Seconds() > ceiling {
		failures = append(failures, fmt.Sprintf("realTime: the call took %.2f real seconds, over the %s s ceiling", wall.Seconds(), cfFormatSeconds(cfSecondsOf(ceiling))))
	}
	if bounds := cfAsObject(r.expected["elapsed"]); bounds != nil {
		low, _ := cfAsFloat(bounds["min"])
		high, ok := cfAsFloat(bounds["max"])
		if !ok {
			high = math.Inf(1)
		}
		const slack = 1e-6
		if got := elapsed.Seconds(); got < low-slack || got > high+slack {
			failures = append(failures, fmt.Sprintf("elapsed %s outside %s", cfFormatSeconds(elapsed), cfShow(bounds)))
		}
	}
	return failures
}

// stepSecrets are the secrets a step's forms must not show: the API key, and
// the signing key of the webhook vector the step verifies.
func (r *cfRunner) stepSecrets(id string) []string {
	secrets := []string{r.apiKey}
	for _, raw := range cfAsList(r.scenario["steps"]) {
		for _, call := range cfCallsOf(cfAsObject(raw)) {
			if cfAsString(call["id"]) != id {
				continue
			}
			if name := cfAsString(cfAsObject(call["args"])["vector"]); name != "" {
				if vector, err := cfLoadVector(name); err == nil {
					secrets = append(secrets, cfAsString(vector["signingKey"]))
				}
			}
		}
	}
	return secrets
}

// checkOutcome checks one step's outcome against its expectation.
func (r *cfRunner) checkOutcome(id string, out *cfStepOutcome, expected cfJSONObject) []string {
	for _, key := range cfSortedKeys(expected) {
		if !cfOutcomeKeys[key] {
			return []string{fmt.Sprintf("%s: unknown expectation key %s", id, key)}
		}
	}
	secrets := r.stepSecrets(id)
	switch {
	case cfHas(expected, "error"):
		if out.err == nil {
			return []string{fmt.Sprintf("%s: expected error %s, got a value", id, cfAsString(cfAsObject(expected["error"])["class"]))}
		}
		return r.checkError(id, out.err, cfAsObject(expected["error"]), secrets)
	case cfHas(expected, "cancelled"):
		if out.cancelled && out.err != nil && errors.Is(out.err, context.Canceled) {
			return nil
		}
		return []string{fmt.Sprintf("%s: expected cancellation, got %s", id, cfDescribeOutcome(out))}
	case out.err != nil:
		return []string{fmt.Sprintf("%s: unexpected error %s", id, cfDescribeError(out.err))}
	}
	var failures []string
	if want := cfAsObject(expected["meta"]); want != nil {
		failures = append(failures, r.checkMeta(id, out.value, want)...)
	}
	if cfHas(expected, "value") {
		failures = append(failures, r.checkValue(id, out.value, expected, secrets)...)
	}
	return failures
}

func cfDescribeOutcome(out *cfStepOutcome) string {
	if out.err != nil {
		return cfDescribeError(out.err)
	}
	return "a value"
}

// checkMeta checks the response metadata of a step's value.
func (r *cfRunner) checkMeta(id string, value any, want cfJSONObject) []string {
	meta := cfDumpMeta(cfMetaOf(value))
	if meta == nil {
		return []string{id + ": meta missing"}
	}
	var failures []string
	for _, name := range cfAsStrings(want["present"]) {
		if meta[name] == nil {
			failures = append(failures, fmt.Sprintf("%s: meta.%s missing", id, name))
		}
	}
	for _, name := range cfAsStrings(want["absent"]) {
		if name == "replayed" && meta[name] == false {
			continue
		}
		if meta[name] != nil {
			failures = append(failures, fmt.Sprintf("%s: meta.%s present", id, name))
		}
	}
	for _, name := range cfSortedKeys(want) {
		if name == "present" || name == "absent" {
			continue
		}
		if problems := cfMismatches(meta[name], r.bindings(want[name]), name); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: meta.%s mismatch: %s", id, name, problems[0]))
		}
	}
	return failures
}

// checkValue checks a step's value against the scenario's, and that the
// named fields stay out of its string forms.
func (r *cfRunner) checkValue(id string, value any, expected cfJSONObject, secrets []string) []string {
	var failures []string
	dump := cfDumpValue(value)
	for _, name := range cfAsStrings(expected["stringFormsOmit"]) {
		text := fmt.Sprint(cfPick(dump, name))
		if _, shown := cfShownText(cfPrintForms(value), []string{text}); shown {
			failures = append(failures, fmt.Sprintf("%s: stringFormsOmit: %s appears in a string form", id, name))
		}
	}
	failures = append(failures, cfMismatches(dump, r.bindings(expected["value"]), id)...)
	if cfAsBool(expected["secretsAbsent"]) && cfLeakedSecret(cfValueForms(value), secrets) {
		failures = append(failures, id+": secretsAbsent: a secret appears in the value's forms")
	}
	return failures
}

// checkError checks the error a step must have returned: its class, fields,
// message, and that no secret leaked into it.
func (r *cfRunner) checkError(id string, err error, want cfJSONObject, secrets []string) []string {
	dump := cfDumpError(err)
	var failures []string
	if got := cfAsString(dump["class"]); got != cfAsString(want["class"]) {
		failures = append(failures, fmt.Sprintf("%s: error %s != %s", id, got, cfAsString(want["class"])))
	}
	for _, key := range cfSortedKeys(want) {
		if cfErrorSkipKeys[key] {
			continue
		}
		if problems := cfMismatches(dump[key], r.bindings(want[key]), key); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: %s %s != %s", id, key, cfShow(dump[key]), cfShow(want[key])))
		}
	}
	failures = append(failures, r.checkErrorExtras(id, err, dump, want)...)
	failures = append(failures, cfCheckPresence(id, dump, want)...)
	failures = append(failures, cfCheckMessage(id, dump, want)...)
	if cfAsBool(want["secretsAbsent"]) && cfLeakedSecret(cfErrorForms(err), secrets) {
		failures = append(failures, id+": secretsAbsent: a secret appears in the error's forms")
	}
	return failures
}

// checkErrorExtras checks the keys with a check of their own: the excerpt
// length, the argument, the fields and the cause keys.
func (r *cfRunner) checkErrorExtras(id string, err error, dump, want cfJSONObject) []string {
	var failures []string
	if limit, ok := cfAsInt(want["bodyExcerptLength"]); ok {
		if got := utf8.RuneCountInString(cfAsString(dump["bodyExcerpt"])); got != limit {
			failures = append(failures, fmt.Sprintf("%s: bodyExcerptLength %d != %d", id, got, limit))
		}
	}
	failures = append(failures, cfCheckArgument(id, dump, want)...)
	fields := cfAsObject(want["fields"])
	for _, name := range cfSortedKeys(fields) {
		if problems := cfMismatches(dump[name], fields[name], name); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: field %s %s != %s", id, name, cfShow(dump[name]), cfShow(fields[name])))
		}
	}
	// Go errors have no serialised form, so serialisedKeeps and serialisedDrops have nothing to read.
	if cfAsBool(want["hasCause"]) && cfCauseOf(err) == nil {
		failures = append(failures, id+": hasCause: the error dropped its cause")
	}
	text := cfShow(dump["searchInputs"])
	for _, item := range cfAsStrings(want["searchInputsOmit"]) {
		if strings.Contains(text, item) {
			return append(failures, id+": searchInputsOmit: searchInputs holds a value it must omit")
		}
	}
	return failures
}

// cfCheckArgument checks an InvalidArgumentError's argument: literal text
// with the SDK's names filled in, or a pattern.
func cfCheckArgument(id string, dump, want cfJSONObject) []string {
	wanted, ok := want["argument"]
	if !ok {
		return nil
	}
	got := cfAsString(dump["argument"])
	if text, isText := wanted.(string); isText {
		if filled := cfFill(text, nil); got != filled {
			return []string{fmt.Sprintf("%s: argument %q != %q", id, got, filled)}
		}
		return nil
	}
	if pattern, err := regexp.Compile(cfAsString(cfAsObject(wanted)["pattern"])); err != nil || !pattern.MatchString(got) {
		return []string{fmt.Sprintf("%s: argument %q != %s", id, got, cfShow(wanted))}
	}
	return nil
}

// cfCheckPresence checks which of the five response fields the error
// carries.
func cfCheckPresence(id string, dump, want cfJSONObject) []string {
	var failures []string
	for _, name := range cfAsStrings(want["present"]) {
		if dump[name] == nil {
			failures = append(failures, fmt.Sprintf("%s: present %s missing", id, name))
		}
	}
	for _, name := range cfAsStrings(want["absent"]) {
		if dump[name] != nil {
			failures = append(failures, fmt.Sprintf("%s: absent %s present", id, name))
		}
	}
	return failures
}

// cfCheckMessage checks the message against the required and forbidden text
// and for a sentence it says twice.
func cfCheckMessage(id string, dump, want cfJSONObject) []string {
	var failures []string
	message := cfAsString(dump["message"])
	values := map[string]string{}
	for _, name := range []string{"idempotencyKey", "searchId"} {
		if text := cfAsString(dump[name]); text != "" {
			values[name] = text
		}
	}
	for _, text := range cfAsStrings(want["messageContains"]) {
		if part := cfFill(text, values); !strings.Contains(message, part) {
			failures = append(failures, fmt.Sprintf("%s: message lacks %q", id, part))
		}
	}
	for _, text := range cfAsStrings(want["messageNotContains"]) {
		if part := cfFill(text, values); strings.Contains(message, part) {
			failures = append(failures, fmt.Sprintf("%s: message contains %q", id, part))
		}
	}
	for _, repeated := range cfRepeatedSentences(message) {
		failures = append(failures, fmt.Sprintf("%s: %s", id, repeated))
	}
	return failures
}
