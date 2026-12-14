package alsoasked

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// cfJSONObject is a decoded JSON object. Numbers stay [json.Number] until a
// check needs their value, so the written form of a request body survives.
type cfJSONObject = map[string]any

// cfDecodeJSON decodes data with its numbers as [json.Number].
func cfDecodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	return value, nil
}

// cfReadJSONFile reads and decodes a JSON file of the conformance
// repository.
func cfReadJSONFile(path string) (any, error) {
	data, err := os.ReadFile(path) //nolint:gosec // The runner reads the fixtures of its own submodule.
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	value, err := cfDecodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}

// cfAsObject returns v as a JSON object, or nil when it isn't one.
func cfAsObject(v any) cfJSONObject {
	if object, ok := v.(cfJSONObject); ok {
		return object
	}
	return nil
}

// cfAsList returns v as a JSON array, or nil when it isn't one.
func cfAsList(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

// cfAsString returns v as a string, or "" when it isn't one.
func cfAsString(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	return ""
}

// cfAsBool returns v as a bool, or false when it isn't one.
func cfAsBool(v any) bool {
	flag, ok := v.(bool)
	return ok && flag
}

// cfAsStrings returns the strings of a JSON array.
func cfAsStrings(v any) []string {
	var out []string
	for _, item := range cfAsList(v) {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// cfAsFloat returns the numeric value of v; ok is false when v isn't a
// number.
func cfAsFloat(v any) (float64, bool) {
	switch number := v.(type) {
	case json.Number:
		value, err := number.Float64()
		return value, err == nil
	case float64:
		return number, true
	case float32:
		return float64(number), true
	case int:
		return float64(number), true
	case int32:
		return float64(number), true
	case int64:
		return float64(number), true
	case uint64:
		return float64(number), true
	default:
		return 0, false
	}
}

// cfAsInt returns the integer value of v; ok is false when v isn't an
// integer.
func cfAsInt(v any) (int, bool) {
	value, ok := cfAsFloat(v)
	if !ok || value != math.Trunc(value) || math.Abs(value) > 1<<53 {
		return 0, false
	}
	return int(value), true
}

// cfIsIntegerLiteral reports whether a JSON number is written as an integer
// token.
func cfIsIntegerLiteral(number json.Number) bool {
	return !strings.ContainsAny(number.String(), ".eE")
}

// cfHas reports whether the object has the key.
func cfHas(object cfJSONObject, key string) bool {
	_, ok := object[key]
	return ok
}

// cfPick walks nested objects by key and returns nil when a step is missing.
func cfPick(v any, path ...string) any {
	for _, key := range path {
		object := cfAsObject(v)
		if object == nil {
			return nil
		}
		v = object[key]
	}
	return v
}

// cfSecondsOf converts seconds to a [time.Duration] by the runner's own
// arithmetic.
func cfSecondsOf(seconds float64) time.Duration {
	return time.Duration(math.Round(seconds * float64(time.Second)))
}

// cfFormatSeconds writes a duration as the contract's seconds, without
// noise.
func cfFormatSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64)
}
