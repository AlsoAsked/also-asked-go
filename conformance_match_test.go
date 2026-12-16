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

// serialise renders a value as its complete JSON, without show's truncation,
// for checks that must see every byte.
func serialise(value any) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%v", value)
	}
	return string(encoded)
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
	switch key {
	case "secretsAbsent":
		return checkSecretsAbsent(wanted, asStrings(actual["strings"]), secrets)
	case "stringFormsOmit":
		return checkStringFormsOmit(asStrings(actual["strings"]), asStrings(wanted))
	case "messageNotContains":
		return checkMessageNotContains(asString(actual["message"]), wanted, nil)
	case "exactlyOnce":
		if problems := checkExactlyOnceHeaders(headerFromPairs(actual["headers"]), wanted); len(problems) > 0 {
			return problems[0]
		}
		return ""
	case "uuid4":
		return checkUUID4Header(headerFromPairs(actual["headers"]), asString(wanted))
	case "replayed":
		return checkReplayed(asObject(actual["meta"])["replayed"], wanted)
	case "requestIds":
		return checkRequestIDs(actual["requestIds"], wanted)
	case "hasCause":
		return checkHasCause(actual["cause"], wanted)
	case "serialisedKeeps":
		return checkSerialisedKeeps(wanted, actual)
	case "serialisedDrops":
		return checkSerialisedDrops(wanted, actual)
	case "searchInputsOmit":
		return checkSearchInputsOmit(wanted, actual["searchInputs"])
	case "match":
		return checkMatch(actual["value"], wanted)
	default:
		return "unknown expectation key " + key
	}
}

// The real runner checks neither serialised key: Go errors have no
// serialisation. These keep the checker vectors' documented behavior.
func checkSerialisedKeeps(wanted any, actual jsonObject) string {
	for _, name := range asStrings(wanted) {
		if !has(asObject(actual["serialised"]), name) {
			return "the serialised error lost " + name
		}
	}
	return ""
}

func checkSerialisedDrops(wanted any, actual jsonObject) string {
	for _, name := range asStrings(wanted) {
		if has(asObject(actual["serialised"]), name) {
			return "the serialised error still holds " + name
		}
	}
	return ""
}

func checkMatch(actual, wanted any) string {
	if problems := mismatches(actual, wanted, "value"); len(problems) > 0 {
		return problems[0]
	}
	return ""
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
