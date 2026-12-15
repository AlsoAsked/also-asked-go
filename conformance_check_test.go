package alsoasked_test

import (
	"context"
	"errors"
	"fmt"
	"math"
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
	"construct": true, "distinctIdempotencyKeys": true, "elapsed": true, "proxySawConnect": true,
	"realTime": true, "steps": true,
}

// errorSkipKeys are the keys of an error expectation that have a check of
// their own.
var errorSkipKeys = map[string]bool{
	"class": true, "messageContains": true, "messageNotContains": true, "present": true, "absent": true,
	"fields": true, "secretsAbsent": true, "bodyExcerptLength": true, "argument": true,
	"hasCause": true, "serialisedKeeps": true, "serialisedDrops": true, "searchInputsOmit": true,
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
	if asBool(outcome["secretsAbsent"]) {
		if leakedSecret(valueForms(client), []string{r.apiKey}) {
			failures = append(failures, "c1: secretsAbsent: a secret appears in the client")
		}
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
	failures = append(failures, r.checkDistinctKeys()...)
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

// checkTiming checks the elapsed bounds and the real-time ceiling.
func (r *runner) checkTiming(elapsed, wall time.Duration) []string {
	var failures []string
	if ceiling, ok := asFloat(asObject(r.expected["realTime"])["max"]); ok && wall.Seconds() > ceiling {
		failures = append(failures, fmt.Sprintf("realTime: the call took %.2f real seconds, over the %s s ceiling", wall.Seconds(), formatSeconds(secondsOf(ceiling))))
	}
	if bounds := asObject(r.expected["elapsed"]); bounds != nil {
		low, _ := asFloat(bounds["min"])
		high, ok := asFloat(bounds["max"])
		if !ok {
			high = math.Inf(1)
		}
		const slack = 1e-6
		if got := elapsed.Seconds(); got < low-slack || got > high+slack {
			failures = append(failures, fmt.Sprintf("elapsed %s outside %s", formatSeconds(elapsed), show(bounds)))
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
		if out.cancelled && out.err != nil && errors.Is(out.err, context.Canceled) {
			return nil
		}
		return []string{fmt.Sprintf("%s: expected cancellation, got %s", id, describeOutcome(out))}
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
func (r *runner) checkMeta(id string, value any, want jsonObject) []string {
	meta := dumpMeta(metaOf(value))
	if meta == nil {
		return []string{id + ": meta missing"}
	}
	var failures []string
	for _, name := range asStrings(want["present"]) {
		if meta[name] == nil {
			failures = append(failures, fmt.Sprintf("%s: meta.%s missing", id, name))
		}
	}
	for _, name := range asStrings(want["absent"]) {
		if name == "replayed" && meta[name] == false {
			continue
		}
		if meta[name] != nil {
			failures = append(failures, fmt.Sprintf("%s: meta.%s present", id, name))
		}
	}
	for _, name := range sortedKeys(want) {
		if name == "present" || name == "absent" {
			continue
		}
		if problems := mismatches(meta[name], r.bindings(want[name]), name); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: meta.%s mismatch: %s", id, name, problems[0]))
		}
	}
	return failures
}

// checkValue checks a step's value against the scenario's, and that the
// named fields stay out of its string forms.
func (r *runner) checkValue(id string, value any, expected jsonObject, secrets []string) []string {
	var failures []string
	dump := dumpValue(value)
	for _, name := range asStrings(expected["stringFormsOmit"]) {
		text := fmt.Sprint(pick(dump, name))
		if _, shown := shownText(printForms(value), []string{text}); shown {
			failures = append(failures, fmt.Sprintf("%s: stringFormsOmit: %s appears in a string form", id, name))
		}
	}
	failures = append(failures, mismatches(dump, r.bindings(expected["value"]), id)...)
	if asBool(expected["secretsAbsent"]) && leakedSecret(valueForms(value), secrets) {
		failures = append(failures, id+": secretsAbsent: a secret appears in the value's forms")
	}
	return failures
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
		if errorSkipKeys[key] {
			continue
		}
		if problems := mismatches(dump[key], r.bindings(want[key]), key); len(problems) > 0 {
			failures = append(failures, fmt.Sprintf("%s: %s %s != %s", id, key, show(dump[key]), show(want[key])))
		}
	}
	failures = append(failures, checkErrorExtras(id, err, dump, want)...)
	failures = append(failures, checkPresence(id, dump, want)...)
	failures = append(failures, checkMessage(id, dump, want)...)
	if asBool(want["secretsAbsent"]) && leakedSecret(errorForms(err), secrets) {
		failures = append(failures, id+": secretsAbsent: a secret appears in the error's forms")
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
	if asBool(want["hasCause"]) && causeOf(err) == nil {
		failures = append(failures, id+": hasCause: the error dropped its cause")
	}
	text := show(dump["searchInputs"])
	for _, item := range asStrings(want["searchInputsOmit"]) {
		if strings.Contains(text, item) {
			return append(failures, id+": searchInputsOmit: searchInputs holds a value it must omit")
		}
	}
	return failures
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
	for _, text := range asStrings(want["messageNotContains"]) {
		if part := fill(text, values); strings.Contains(message, part) {
			failures = append(failures, fmt.Sprintf("%s: message contains %q", id, part))
		}
	}
	for _, repeated := range repeatedSentences(message) {
		failures = append(failures, fmt.Sprintf("%s: %s", id, repeated))
	}
	return failures
}
