package alsoasked

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// errDecode is a complete body that doesn't decode to the model the call needs.
var errDecode = errors.New("alsoasked: the body doesn't decode")

var rfc3339Timestamp = regexp.MustCompile(
	`^([0-9]{4})-([0-9]{2})-([0-9]{2})[Tt]([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]+))?(?:[Zz]|([+-])([0-9]{2}):([0-9]{2}))$`,
)

// jsonObject is a decoded JSON object.
type jsonObject = map[string]any

const maxOffsetMinutes = 24 * 60

// The bodies of the models are decoded by the typed wire structs of wire.go.
// The generic tree below is for what is small or has no fixed shape: an error
// body, a webhook body in the v1 format, which is normalised on a tree.

// parseJSON parses a body's JSON into a tree, keeping numbers as
// [json.Number]. A body that starts with a byte order mark isn't JSON text, and
// neither is one with invalid UTF-8.
func parseJSON(body []byte) (any, error) {
	if len(body) == 0 {
		return nil, errors.Join(errDecode, errors.New("empty body"))
	}
	if !utf8.Valid(body) {
		return nil, errors.Join(errDecode, errors.New("body isn't UTF-8"))
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, errors.Join(errDecode, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.Join(errDecode, errors.New("data after the JSON value"))
	}
	return value, nil
}

// readTypedBody reads the status of an error body, when it is a string, and
// the decoded object.
func readTypedBody(body []byte) *typedBody {
	value, err := parseJSON(body)
	if err != nil {
		return &typedBody{}
	}
	object, ok := value.(jsonObject)
	if !ok {
		return &typedBody{}
	}
	kind, hasKind := object["status"].(string)
	return &typedBody{kind: kind, hasKind: hasKind, object: object}
}

func asText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asOptionalText(v any) *string {
	if s, ok := v.(string); ok {
		return &s
	}
	return nil
}

func asBool(v any) (value, ok bool) {
	value, ok = v.(bool)
	return value, ok
}

// asObject returns v as an object, or nil when it isn't one.
func asObject(v any) jsonObject {
	if object, ok := v.(jsonObject); ok {
		return object
	}
	return nil
}

// asInteger reads a JSON number that holds an integer, `52` and `52.0` alike.
func asInteger(v any) (int64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	return integerLiteral([]byte(number))
}

func asFloat(v any) (float64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func asList(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

// parseTimestampText reads a wire timestamp: only an RFC 3339 date-time with Z
// or a numeric offset that names a real date and time, converted to UTC with
// its fraction truncated to nanoseconds.
func parseTimestampText(text string) (time.Time, bool) {
	m := rfc3339Timestamp.FindStringSubmatch(text)
	if m == nil {
		return time.Time{}, false
	}
	year, _ := strconv.Atoi(m[1])
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	hour, _ := strconv.Atoi(m[4])
	minute, _ := strconv.Atoi(m[5])
	second, _ := strconv.Atoi(m[6])
	fraction := m[7]
	if len(fraction) > 9 {
		fraction = fraction[:9]
	}
	nanos, _ := strconv.Atoi(fraction + strings.Repeat("0", 9-len(fraction)))
	offset, offsetMinutes := 0, 0
	if m[8] != "" {
		hours, _ := strconv.Atoi(m[9])
		offsetMinutes, _ = strconv.Atoi(m[10])
		offset = hours*60 + offsetMinutes
		if m[8] == "-" {
			offset = -offset
		}
	}
	if year < 1 || month < 1 || month > 12 || hour > 23 || minute > 59 || second > 59 ||
		offsetMinutes > 59 || offset >= maxOffsetMinutes || offset <= -maxOffsetMinutes {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, nanos, time.UTC)
	if t.Day() != day || int(t.Month()) != month {
		return time.Time{}, false
	}
	utc := t.Add(-time.Duration(offset) * time.Minute)
	if utc.Year() < 1 || utc.Year() > 9999 {
		return time.Time{}, false
	}
	return utc, true
}

// epoch is what a missing or unusable timestamp decodes to.
func epoch() time.Time {
	return time.Unix(0, 0).UTC()
}

// searchCommon is what Search and SearchSummary share on the wire.
type searchCommon struct {
	id          string
	language    *Language
	region      *Region
	coordinates *Coordinates
	status      *SearchStatus
	deleted     bool
	depth       *int
	cached      *bool
	createdAt   time.Time
	updatedAt   time.Time
	cachedAt    *time.Time
}

// requireObject returns the body as an object, or a decode error.
func requireObject(wire any) (jsonObject, error) {
	object, ok := wire.(jsonObject)
	if !ok {
		return nil, errors.Join(errDecode, errors.New("the body isn't a JSON object"))
	}
	return object, nil
}

// decodeFieldErrors decodes a validation error's errors array.
func decodeFieldErrors(wire any) []FieldError {
	items := asList(wire)
	out := make([]FieldError, len(items))
	for i, item := range items {
		data := asObject(item)
		out[i] = FieldError{Field: asOptionalText(data["field"]), Message: asText(data["message"])}
	}
	return out
}
