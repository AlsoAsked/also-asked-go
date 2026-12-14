package alsoasked_test

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var uuid4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// numbersEqual compares two JSON numbers by value; ok is false when either
// isn't a number.
func numbersEqual(actual, expected any) (equal, ok bool) {
	_, actualIsBool := actual.(bool)
	want, wantOK := asFloat(expected)
	got, gotOK := asFloat(actual)
	if actualIsBool || !wantOK {
		return false, false
	}
	return gotOK && got == want, true
}

// mismatches lists where actual fails the partial match against expected,
// as tools/normalise.py's mismatches does: every expected key must match,
// lists match element by element, and $any, $absent and $uuid4 are the
// placeholders.
func mismatches(actual, expected any, path string) []string {
	if text, ok := expected.(string); ok {
		switch text {
		case "$any":
			return nil
		case "$absent":
			if actual == nil {
				return nil
			}
			return []string{path + " is present"}
		case "$uuid4":
			if value, isString := actual.(string); isString && uuid4Pattern.MatchString(value) {
				return nil
			}
			return []string{fmt.Sprintf("%s is %s, not a UUID v4", path, show(actual))}
		}
	}
	switch want := expected.(type) {
	case jsonObject:
		return objectMismatches(actual, want, path)
	case []any:
		return listMismatches(actual, want, path)
	}
	if equal, isNumber := numbersEqual(actual, expected); isNumber {
		if equal {
			return nil
		}
		return []string{fmt.Sprintf("%s is %s, expected %s", path, show(actual), show(expected))}
	}
	if scalarsEqual(actual, expected) {
		return nil
	}
	return []string{fmt.Sprintf("%s is %s, expected %s", path, show(actual), show(expected))}
}

// scalarsEqual compares the non-number scalars: strings, booleans and
// null.
func scalarsEqual(actual, expected any) bool {
	switch want := expected.(type) {
	case nil:
		return actual == nil
	case string:
		got, ok := actual.(string)
		return ok && got == want
	case bool:
		got, ok := actual.(bool)
		return ok && got == want
	default:
		return false
	}
}

func listMismatches(actual any, want []any, path string) []string {
	got, ok := actual.([]any)
	if !ok || len(got) != len(want) {
		return []string{fmt.Sprintf("%s is %s, expected %d items", path, show(actual), len(want))}
	}
	var out []string
	for index, item := range want {
		out = append(out, mismatches(got[index], item, fmt.Sprintf("%s[%d]", path, index))...)
	}
	return out
}

func objectMismatches(actual any, want jsonObject, path string) []string {
	got, ok := actual.(jsonObject)
	if !ok {
		return []string{fmt.Sprintf("%s is %s, not an object", path, show(actual))}
	}
	var out []string
	for _, key := range sortedKeys(want) {
		item := want[key]
		switch {
		case item == "$absent":
			// Absent or null: dumps list nullable fields as null.
			if got[key] != nil {
				out = append(out, fmt.Sprintf("%s.%s is present", path, key))
			}
		case !has(got, key):
			out = append(out, fmt.Sprintf("%s.%s isn't in the decoded value", path, key))
		default:
			out = append(out, mismatches(got[key], item, path+"."+key)...)
		}
	}
	return out
}

// matches reports whether actual matches expected.
func matches(actual, expected any) bool {
	return len(mismatches(actual, expected, "value")) == 0
}

// show renders a value for a failure reason, short enough to read.
func show(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	text := string(encoded)
	if len(text) > 200 {
		return text[:200] + "..."
	}
	return text
}

// leakedSecret reports whether a secret, raw or trimmed, appears in one of
// the strings.
func leakedSecret(forms, secrets []string) bool {
	for _, secret := range secrets {
		// A blank secret has nothing to leak, and its raw form is in any text.
		if strings.TrimSpace(secret) == "" {
			continue
		}
		for _, form := range []string{secret, strings.TrimSpace(secret)} {
			for _, text := range forms {
				if strings.Contains(text, form) {
					return true
				}
			}
		}
	}
	return false
}

// shownText returns the first non-empty text found in one of the string
// forms.
func shownText(forms, texts []string) (string, bool) {
	for _, text := range texts {
		if text == "" {
			continue
		}
		for _, form := range forms {
			if strings.Contains(form, text) {
				return text, true
			}
		}
	}
	return "", false
}

// repeatedSentences names each sentence a message says twice:
// messageContains alone can't see a doubled sentence.
func repeatedSentences(message string) []string {
	var sentences []string
	runes := []rune(message)
	start := 0
	for index, char := range runes {
		if (char == '.' || char == '!' || char == '?') && index+1 < len(runes) && unicode.IsSpace(runes[index+1]) {
			sentences = append(sentences, strings.TrimSpace(string(runes[start:index+1])))
			start = index + 1
		}
	}
	sentences = append(sentences, strings.TrimSpace(string(runes[start:])))
	seen := map[string]int{}
	var out []string
	for _, sentence := range sentences {
		if sentence == "" {
			continue
		}
		seen[sentence]++
		if seen[sentence] == 2 {
			out = append(out, fmt.Sprintf("message repeats %q", sentence))
		}
	}
	return out
}

// knownCheckerKeys are the expectation keys the checker vectors use.
var knownCheckerKeys = map[string]bool{
	"secretsAbsent": true, "stringFormsOmit": true, "messageNotContains": true, "exactlyOnce": true,
	"uuid4": true, "replayed": true, "requestIds": true, "hasCause": true, "serialisedKeeps": true,
	"serialisedDrops": true, "searchInputsOmit": true, "match": true,
}

// checkerFailure returns why one expectation key fails against the
// observed value of a checker vector, or "" when it holds.
// tools/checker_vectors.py is the reference.
func checkerFailure(key string, wanted any, actual jsonObject, secrets []string) string {
	if check, ok := checkers[key]; ok {
		return check(wanted, actual, secrets)
	}
	return ""
}

// checkers hold one check per expectation key of the checker vectors.
var checkers = map[string]func(wanted any, actual jsonObject, secrets []string) string{
	"secretsAbsent":      checkSecretsAbsent,
	"stringFormsOmit":    checkStringFormsOmit,
	"messageNotContains": checkMessageNotContains,
	"exactlyOnce":        checkExactlyOnce,
	"uuid4":              checkUUID4,
	"replayed":           checkReplayed,
	"requestIds":         checkRequestIDs,
	"hasCause":           checkHasCause,
	"serialisedKeeps":    checkSerialisedKeeps,
	"serialisedDrops":    checkSerialisedDrops,
	"searchInputsOmit":   checkSearchInputsOmit,
	"match":              checkMatch,
}

func checkSecretsAbsent(wanted any, actual jsonObject, secrets []string) string {
	if leakedSecret(asStrings(actual["strings"]), secrets) && asBool(wanted) {
		return "a secret appears in a message or string form"
	}
	return ""
}

func checkStringFormsOmit(wanted any, actual jsonObject, _ []string) string {
	if text, shown := shownText(asStrings(actual["strings"]), asStrings(wanted)); shown {
		return fmt.Sprintf("a string form shows %q", text)
	}
	return ""
}

func checkMessageNotContains(wanted any, actual jsonObject, _ []string) string {
	for _, text := range asStrings(wanted) {
		if strings.Contains(asString(actual["message"]), text) {
			return fmt.Sprintf("the message contains %q", text)
		}
	}
	return ""
}

func checkExactlyOnce(wanted any, actual jsonObject, _ []string) string {
	for _, name := range asStrings(wanted) {
		if sent := len(headerPairValues(actual["headers"], name)); sent != 1 {
			return fmt.Sprintf("%s is sent %d times", name, sent)
		}
	}
	return ""
}

func checkUUID4(wanted any, actual jsonObject, _ []string) string {
	values := headerPairValues(actual["headers"], asString(wanted))
	if len(values) != 1 || !uuid4Pattern.MatchString(values[0]) {
		return asString(wanted) + " isn't one version 4 UUID"
	}
	return ""
}

func checkReplayed(wanted any, actual jsonObject, _ []string) string {
	if got, ok := asObject(actual["meta"])["replayed"].(bool); !ok || got != asBool(wanted) {
		return "meta.replayed differs"
	}
	return ""
}

func checkRequestIDs(wanted any, actual jsonObject, _ []string) string {
	if show(actual["requestIds"]) != show(wanted) {
		return "requestIds differ, or are in another order"
	}
	return ""
}

func checkHasCause(wanted any, actual jsonObject, _ []string) string {
	if asBool(wanted) && actual["cause"] == nil {
		return "the error dropped its cause"
	}
	return ""
}

func checkSerialisedKeeps(wanted any, actual jsonObject, _ []string) string {
	for _, name := range asStrings(wanted) {
		if !has(asObject(actual["serialised"]), name) {
			return "the serialised error lost " + name
		}
	}
	return ""
}

func checkSerialisedDrops(wanted any, actual jsonObject, _ []string) string {
	for _, name := range asStrings(wanted) {
		if has(asObject(actual["serialised"]), name) {
			return "the serialised error still holds " + name
		}
	}
	return ""
}

func checkSearchInputsOmit(wanted any, actual jsonObject, _ []string) string {
	encoded := show(actual["searchInputs"])
	for _, text := range asStrings(wanted) {
		if strings.Contains(encoded, text) {
			return "searchInputs holds a value it must omit"
		}
	}
	return ""
}

func checkMatch(wanted any, actual jsonObject, _ []string) string {
	if problems := mismatches(actual["value"], wanted, "value"); len(problems) > 0 {
		return problems[0]
	}
	return ""
}

// headerPairValues lists the values of the [name, value] pairs that carry
// the name.
func headerPairValues(headers any, name string) []string {
	var values []string
	for _, pair := range asList(headers) {
		items := asList(pair)
		if len(items) == 2 && strings.EqualFold(asString(items[0]), name) {
			values = append(values, asString(items[1]))
		}
	}
	return values
}

// vectorFailure returns why a checker vector's observed value fails its
// expectation, or "" when it matches.
func vectorFailure(vector jsonObject) string {
	actual := asObject(vector["actual"])
	secrets := asStrings(vector["secrets"])
	expect := asObject(vector["expect"])
	for _, key := range sortedKeys(expect) {
		if !knownCheckerKeys[key] {
			return "unknown expectation key " + key
		}
		if problem := checkerFailure(key, expect[key], actual, secrets); problem != "" {
			return problem
		}
	}
	return ""
}
