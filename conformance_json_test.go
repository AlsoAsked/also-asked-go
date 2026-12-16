package alsoasked_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// jsonObject is a decoded JSON object. Numbers stay [json.Number] until a
// check needs their value, so the written form of a request body survives.
type jsonObject = map[string]any

// decodeJSON decodes data with its numbers as [json.Number], and refuses
// trailing tokens after the value.
func decodeJSON(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("decode JSON: %w", err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("decode JSON: trailing data after the value")
	}
	return value, nil
}

// readJSONFile reads and decodes a JSON file of the conformance
// repository.
func readJSONFile(path string) (any, error) {
	data, err := os.ReadFile(path) //nolint:gosec // The runner reads the fixtures of its own submodule.
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	value, err := decodeJSON(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return value, nil
}

// asObject returns v as a JSON object, or nil when it isn't one.
func asObject(v any) jsonObject {
	if object, ok := v.(jsonObject); ok {
		return object
	}
	return nil
}

// asList returns v as a JSON array, or nil when it isn't one.
func asList(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

// asString returns v as a string, or "" when it isn't one.
func asString(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	return ""
}

// asBool returns v as a bool, or false when it isn't one.
func asBool(v any) bool {
	flag, ok := v.(bool)
	return ok && flag
}

// asStrings returns the strings of a JSON array.
func asStrings(v any) []string {
	var out []string
	for _, item := range asList(v) {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

// asFloat returns the numeric value of v; ok is false when v isn't a
// number.
func asFloat(v any) (float64, bool) {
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

// asInt returns the integer value of v; ok is false when v isn't an
// integer.
func asInt(v any) (int, bool) {
	value, ok := asFloat(v)
	if !ok || value != math.Trunc(value) || math.Abs(value) > 1<<53 {
		return 0, false
	}
	return int(value), true
}

// isIntegerLiteral reports whether a JSON number is written as an integer
// token.
func isIntegerLiteral(number json.Number) bool {
	return !strings.ContainsAny(number.String(), ".eE")
}

// has reports whether the object has the key.
func has(object jsonObject, key string) bool {
	_, ok := object[key]
	return ok
}

// pick walks nested objects by key and returns nil when a step is missing.
func pick(v any, path ...string) any {
	for _, key := range path {
		object := asObject(v)
		if object == nil {
			return nil
		}
		v = object[key]
	}
	return v
}

// secondsOf converts seconds to a [time.Duration] by the runner's own
// arithmetic.
func secondsOf(seconds float64) time.Duration {
	return time.Duration(math.Round(seconds * float64(time.Second)))
}

// formatSeconds writes a duration as the contract's seconds, without
// noise.
func formatSeconds(d time.Duration) string {
	return strconv.FormatFloat(d.Seconds(), 'f', -1, 64)
}
