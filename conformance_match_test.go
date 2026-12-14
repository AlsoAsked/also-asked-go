package alsoasked

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var cfUUID4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// cfNumbersEqual compares two JSON numbers by value; ok is false when either
// isn't a number.
func cfNumbersEqual(actual, expected any) (equal, ok bool) {
	_, actualIsBool := actual.(bool)
	want, wantOK := cfAsFloat(expected)
	got, gotOK := cfAsFloat(actual)
	if actualIsBool || !wantOK {
		return false, false
	}
	return gotOK && got == want, true
}

// cfMismatches lists where actual fails the partial match against expected,
// as tools/normalise.py's mismatches does: every expected key must match,
// lists match element by element, and $any, $absent and $uuid4 are the
// placeholders.
func cfMismatches(actual, expected any, path string) []string {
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
			if value, isString := actual.(string); isString && cfUUID4Pattern.MatchString(value) {
				return nil
			}
			return []string{fmt.Sprintf("%s is %s, not a UUID v4", path, cfShow(actual))}
		}
	}
	switch want := expected.(type) {
	case cfJSONObject:
		return cfObjectMismatches(actual, want, path)
	case []any:
		return cfListMismatches(actual, want, path)
	}
	if equal, isNumber := cfNumbersEqual(actual, expected); isNumber {
		if equal {
			return nil
		}
		return []string{fmt.Sprintf("%s is %s, expected %s", path, cfShow(actual), cfShow(expected))}
	}
	if cfScalarsEqual(actual, expected) {
		return nil
	}
	return []string{fmt.Sprintf("%s is %s, expected %s", path, cfShow(actual), cfShow(expected))}
}

// cfScalarsEqual compares the non-number scalars: strings, booleans and
// null.
func cfScalarsEqual(actual, expected any) bool {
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

func cfListMismatches(actual any, want []any, path string) []string {
	got, ok := actual.([]any)
	if !ok || len(got) != len(want) {
		return []string{fmt.Sprintf("%s is %s, expected %d items", path, cfShow(actual), len(want))}
	}
	var out []string
	for index, item := range want {
		out = append(out, cfMismatches(got[index], item, fmt.Sprintf("%s[%d]", path, index))...)
	}
	return out
}

func cfObjectMismatches(actual any, want cfJSONObject, path string) []string {
	got, ok := actual.(cfJSONObject)
	if !ok {
		return []string{fmt.Sprintf("%s is %s, not an object", path, cfShow(actual))}
	}
	var out []string
	for _, key := range cfSortedKeys(want) {
		item := want[key]
		switch {
		case item == "$absent":
			// Absent or null: dumps list nullable fields as null.
			if got[key] != nil {
				out = append(out, fmt.Sprintf("%s.%s is present", path, key))
			}
		case !cfHas(got, key):
			out = append(out, fmt.Sprintf("%s.%s isn't in the decoded value", path, key))
		default:
			out = append(out, cfMismatches(got[key], item, path+"."+key)...)
		}
	}
	return out
}

// cfMatches reports whether actual matches expected.
func cfMatches(actual, expected any) bool {
	return len(cfMismatches(actual, expected, "value")) == 0
}

// cfShow renders a value for a failure reason, short enough to read.
func cfShow(value any) string {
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

// cfLeakedSecret reports whether a secret, raw or trimmed, appears in one of
// the strings.
func cfLeakedSecret(forms, secrets []string) bool {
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

// cfShownText returns the first non-empty text found in one of the string
// forms.
func cfShownText(forms, texts []string) (string, bool) {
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

// cfRepeatedSentences names each sentence a message says twice:
// messageContains alone can't see a doubled sentence.
func cfRepeatedSentences(message string) []string {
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

// cfKnownCheckerKeys are the expectation keys the checker vectors use.
var cfKnownCheckerKeys = map[string]bool{
	"secretsAbsent": true, "stringFormsOmit": true, "messageNotContains": true, "exactlyOnce": true,
	"uuid4": true, "replayed": true, "requestIds": true, "hasCause": true, "serialisedKeeps": true,
	"serialisedDrops": true, "searchInputsOmit": true, "match": true,
}

// cfCheckerFailure returns why one expectation key fails against the
// observed value of a checker vector, or "" when it holds.
// tools/checker_vectors.py is the reference.
func cfCheckerFailure(key string, wanted any, actual cfJSONObject, secrets []string) string {
	if check, ok := cfCheckers[key]; ok {
		return check(wanted, actual, secrets)
	}
	return ""
}

// cfCheckers hold one check per expectation key of the checker vectors.
var cfCheckers = map[string]func(wanted any, actual cfJSONObject, secrets []string) string{
	"secretsAbsent":      cfCheckSecretsAbsent,
	"stringFormsOmit":    cfCheckStringFormsOmit,
	"messageNotContains": cfCheckMessageNotContains,
	"exactlyOnce":        cfCheckExactlyOnce,
	"uuid4":              cfCheckUUID4,
	"replayed":           cfCheckReplayed,
	"requestIds":         cfCheckRequestIDs,
	"hasCause":           cfCheckHasCause,
	"serialisedKeeps":    cfCheckSerialisedKeeps,
	"serialisedDrops":    cfCheckSerialisedDrops,
	"searchInputsOmit":   cfCheckSearchInputsOmit,
	"match":              cfCheckMatch,
}

func cfCheckSecretsAbsent(wanted any, actual cfJSONObject, secrets []string) string {
	if cfLeakedSecret(cfAsStrings(actual["strings"]), secrets) && cfAsBool(wanted) {
		return "a secret appears in a message or string form"
	}
	return ""
}

func cfCheckStringFormsOmit(wanted any, actual cfJSONObject, _ []string) string {
	if text, shown := cfShownText(cfAsStrings(actual["strings"]), cfAsStrings(wanted)); shown {
		return fmt.Sprintf("a string form shows %q", text)
	}
	return ""
}

func cfCheckMessageNotContains(wanted any, actual cfJSONObject, _ []string) string {
	for _, text := range cfAsStrings(wanted) {
		if strings.Contains(cfAsString(actual["message"]), text) {
			return fmt.Sprintf("the message contains %q", text)
		}
	}
	return ""
}

func cfCheckExactlyOnce(wanted any, actual cfJSONObject, _ []string) string {
	for _, name := range cfAsStrings(wanted) {
		if sent := len(cfHeaderPairValues(actual["headers"], name)); sent != 1 {
			return fmt.Sprintf("%s is sent %d times", name, sent)
		}
	}
	return ""
}

func cfCheckUUID4(wanted any, actual cfJSONObject, _ []string) string {
	values := cfHeaderPairValues(actual["headers"], cfAsString(wanted))
	if len(values) != 1 || !cfUUID4Pattern.MatchString(values[0]) {
		return cfAsString(wanted) + " isn't one version 4 UUID"
	}
	return ""
}

func cfCheckReplayed(wanted any, actual cfJSONObject, _ []string) string {
	if got, ok := cfAsObject(actual["meta"])["replayed"].(bool); !ok || got != cfAsBool(wanted) {
		return "meta.replayed differs"
	}
	return ""
}

func cfCheckRequestIDs(wanted any, actual cfJSONObject, _ []string) string {
	if cfShow(actual["requestIds"]) != cfShow(wanted) {
		return "requestIds differ, or are in another order"
	}
	return ""
}

func cfCheckHasCause(wanted any, actual cfJSONObject, _ []string) string {
	if cfAsBool(wanted) && actual["cause"] == nil {
		return "the error dropped its cause"
	}
	return ""
}

func cfCheckSerialisedKeeps(wanted any, actual cfJSONObject, _ []string) string {
	for _, name := range cfAsStrings(wanted) {
		if !cfHas(cfAsObject(actual["serialised"]), name) {
			return "the serialised error lost " + name
		}
	}
	return ""
}

func cfCheckSerialisedDrops(wanted any, actual cfJSONObject, _ []string) string {
	for _, name := range cfAsStrings(wanted) {
		if cfHas(cfAsObject(actual["serialised"]), name) {
			return "the serialised error still holds " + name
		}
	}
	return ""
}

func cfCheckSearchInputsOmit(wanted any, actual cfJSONObject, _ []string) string {
	encoded := cfShow(actual["searchInputs"])
	for _, text := range cfAsStrings(wanted) {
		if strings.Contains(encoded, text) {
			return "searchInputs holds a value it must omit"
		}
	}
	return ""
}

func cfCheckMatch(wanted any, actual cfJSONObject, _ []string) string {
	if problems := cfMismatches(actual["value"], wanted, "value"); len(problems) > 0 {
		return problems[0]
	}
	return ""
}

// cfHeaderPairValues lists the values of the [name, value] pairs that carry
// the name.
func cfHeaderPairValues(headers any, name string) []string {
	var values []string
	for _, pair := range cfAsList(headers) {
		items := cfAsList(pair)
		if len(items) == 2 && strings.EqualFold(cfAsString(items[0]), name) {
			values = append(values, cfAsString(items[1]))
		}
	}
	return values
}

// cfVectorFailure returns why a checker vector's observed value fails its
// expectation, or "" when it matches.
func cfVectorFailure(vector cfJSONObject) string {
	actual := cfAsObject(vector["actual"])
	secrets := cfAsStrings(vector["secrets"])
	expect := cfAsObject(vector["expect"])
	for _, key := range cfSortedKeys(expect) {
		if !cfKnownCheckerKeys[key] {
			return "unknown expectation key " + key
		}
		if problem := cfCheckerFailure(key, expect[key], actual, secrets); problem != "" {
			return problem
		}
	}
	return ""
}
