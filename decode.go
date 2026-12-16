package alsoasked

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"time"
	"unicode/utf8"
)

// errDecode is a complete body that doesn't decode to the model the call needs.
var errDecode = errors.New("alsoasked: the body doesn't decode")

// decodeJSONBody decodes one complete JSON body into value. A body that is
// empty, isn't UTF-8 or isn't one complete JSON value is a decode error.
func decodeJSONBody(body []byte, value any) error {
	if len(body) == 0 {
		return errors.Join(errDecode, errors.New("empty body"))
	}
	if !utf8.Valid(body) {
		return errors.Join(errDecode, errors.New("body isn't UTF-8"))
	}
	if err := json.Unmarshal(body, value); err != nil {
		return errors.Join(errDecode, err)
	}
	return nil
}

// isJSONObject reports whether the first byte after JSON whitespace opens an
// object.
func isJSONObject(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && trimmed[0] == '{'
}

// parseTimestampText reads a wire timestamp with the standard RFC 3339 parser,
// converted to UTC.
func parseTimestampText(text string) (time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		return time.Time{}, false
	}
	return parsed.UTC(), true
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

// errorStatus is a body's status field: a string for a typed API error, or a
// number for Cloudflare's own error body.
type errorStatus struct {
	text     string
	isString bool
	isNumber bool
}

// UnmarshalJSON reads the status and never fails.
func (s *errorStatus) UnmarshalJSON(b []byte) error {
	s.text, s.isString, s.isNumber = "", false, false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '"' {
		if text, ok := unmarshalString(trimmed); ok {
			s.text, s.isString = text, true
		}
		return nil
	}
	if trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9') {
		s.isNumber = true
	}
	return nil
}

// errorCode is an error body's error_code, a string or a number in Cloudflare
// bodies.
type errorCode struct {
	text string
	ok   bool
}

// UnmarshalJSON reads the code and never fails.
func (c *errorCode) UnmarshalJSON(b []byte) error {
	c.text, c.ok = "", false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '"' {
		if text, ok := unmarshalString(trimmed); ok {
			c.text, c.ok = text, true
		}
		return nil
	}
	if trimmed[0] == '-' || (trimmed[0] >= '0' && trimmed[0] <= '9') {
		var number json.Number
		if json.Unmarshal(trimmed, &number) == nil {
			text := number.String()
			if n, err := strconv.ParseInt(text, 10, 64); err == nil {
				c.text, c.ok = strconv.FormatInt(n, 10), true
			} else if f, err := strconv.ParseFloat(text, 64); err == nil &&
				!math.IsInf(f, 0) && !math.IsNaN(f) {
				c.text, c.ok = strconv.FormatFloat(f, 'f', -1, 64), true
			}
		}
	}
	return nil
}

// wireFieldError is one entry of a validation error's errors array.
type wireFieldError struct {
	Field   optText `json:"field"`
	Message optText `json:"message"`
}

// wireFieldErrors decodes an errors array leniently: a wrong-typed list is
// empty and a wrong-typed item is its default.
type wireFieldErrors []wireFieldError

// UnmarshalJSON reads the array and never fails.
func (l *wireFieldErrors) UnmarshalJSON(b []byte) error {
	*l = nil
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	_ = json.Unmarshal(trimmed, &items)
	out := make(wireFieldErrors, len(items))
	for i, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) > 0 && item[0] == '{' {
			_ = json.Unmarshal(item, &out[i])
		}
	}
	*l = out
	return nil
}

// wireErrorBody is the typed error body: its status, message, field errors,
// Cloudflare error code and body Ray ID.
type wireErrorBody struct {
	Status    errorStatus     `json:"status"`
	Message   optText         `json:"message"`
	Errors    wireFieldErrors `json:"errors"`
	ErrorCode errorCode       `json:"error_code"`
	RayID     optText         `json:"ray_id"`
}

// typedBody is an error body read leniently, parsed once.
type typedBody struct {
	isObject     bool
	kind         string
	hasKind      bool
	statusNumber bool
	message      string
	hasMessage   bool
	errorCode    string
	hasErrorCode bool
	rayID        string
	hasRayID     bool
	fieldErrors  wireFieldErrors
}

// readTypedBody reads an error body. Anything that isn't a JSON object is an
// empty body.
func readTypedBody(body []byte) *typedBody {
	if !isJSONObject(body) {
		return &typedBody{}
	}
	var wire wireErrorBody
	if err := decodeJSONBody(body, &wire); err != nil {
		return &typedBody{}
	}
	return &typedBody{
		isObject:     true,
		kind:         wire.Status.text,
		hasKind:      wire.Status.isString,
		statusNumber: wire.Status.isNumber,
		message:      wire.Message.s,
		hasMessage:   wire.Message.ok,
		errorCode:    wire.ErrorCode.text,
		hasErrorCode: wire.ErrorCode.ok,
		rayID:        wire.RayID.s,
		hasRayID:     wire.RayID.ok,
		fieldErrors:  wire.Errors,
	}
}

// decodeFieldErrors maps validation field errors to the public model.
func decodeFieldErrors(wire wireFieldErrors) []FieldError {
	out := make([]FieldError, len(wire))
	for i, item := range wire {
		out[i] = FieldError{Field: item.Field.ptr(), Message: item.Message.s}
	}
	return out
}
