package alsoasked

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxCount is 2^53 - 1, the largest integer every language holds exactly.
const maxCount = 9007199254740991

// maxReset is 9999-12-31T23:59:59Z in seconds, the last date every language
// formats.
const maxReset = 253402300799

var imfFixdate = regexp.MustCompile(
	`^(Mon|Tue|Wed|Thu|Fri|Sat|Sun), ([0-9]{2}) (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) ` +
		`([0-9]{4}) ([0-9]{2}):([0-9]{2}):([0-9]{2}) GMT$`,
)

var imfMonths = [...]string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// reply is one HTTP response with its body read.
type reply struct {
	status    int
	header    http.Header
	body      []byte
	arrivedAt time.Time
	typed     *typedBody
}

// typedBody is an error body read leniently: its string status and its object.
type typedBody struct {
	// kind is the body's status when it is a string.
	kind string
	// hasKind is true when status is a string.
	hasKind bool
	// object is the body when it is a JSON object, else nil.
	object map[string]any
}

// parsedBody returns the response body as an error body, parsed once.
func (r *reply) parsedBody() *typedBody {
	if r.typed == nil {
		r.typed = readTypedBody(r.body)
	}
	return r.typed
}

// isRedirect reports whether the status is a 3xx, which the SDK never follows.
func (r *reply) isRedirect() bool {
	return r.status >= 300 && r.status < 400
}

// value returns a header's value, matched case-insensitively. A header that
// occurs more than once is joined with a comma and a space, as Fetch does. A
// header whose fields are a single value (Allow, Location, Content-Type) uses
// singleValue, so a join counts as absent instead of being read.
func (r *reply) value(name string) (string, bool) {
	var values []string
	for key, vs := range r.header {
		if strings.EqualFold(key, name) {
			values = append(values, vs...)
		}
	}
	if len(values) == 0 {
		return "", false
	}
	return strings.Join(values, ", "), true
}

// singleValue returns a header's value only when it was sent exactly once. A
// header that occurs more than once counts as absent.
func (r *reply) singleValue(name string) (string, bool) {
	var value string
	count := 0
	for key, values := range r.header {
		if strings.EqualFold(key, name) {
			count += len(values)
			if len(values) > 0 {
				value = values[len(values)-1]
			}
		}
	}
	if count != 1 {
		return "", false
	}
	return value, true
}

// identifier returns an identifier header (X-Request-Id, CF-Ray), or "" when
// it is missing or empty, or holds a comma: a header that occurs more than
// once counts as missing.
func (r *reply) identifier(name string) string {
	v, ok := r.value(name)
	if !ok {
		return ""
	}
	return usableIdentifier(v)
}

// usableIdentifier returns value when it is non-empty and holds no comma.
func usableIdentifier(value string) string {
	if value == "" || strings.Contains(value, ",") {
		return ""
	}
	return value
}

// observedRayID returns the Ray ID an error reports: the usable CF-Ray header,
// or for an error response the Cloudflare JSON body's ray_id when it is a
// non-empty string without a comma. A 2xx body's ray_id is not a response Ray
// ID.
func (r *reply) observedRayID() string {
	if id := r.identifier("CF-Ray"); id != "" {
		return id
	}
	if r.status < http.StatusMultipleChoices {
		return ""
	}
	object := r.parsedBody().object
	if object == nil {
		return ""
	}
	value, ok := object["ray_id"].(string)
	if !ok {
		return ""
	}
	return usableIdentifier(value)
}

// undecodedEncoding returns the Content-Encoding of a 2xx that the HTTP stack
// left undecoded, or "": the stack removes the header of a body it decoded.
func (r *reply) undecodedEncoding() string {
	v, ok := r.value("Content-Encoding")
	if !ok || r.status < 200 || r.status >= 300 {
		return ""
	}
	for token := range strings.SplitSeq(v, ",") {
		token = strings.TrimSpace(token)
		if token != "" && !strings.EqualFold(token, "identity") {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// allDigits reports whether s is a non-empty run of ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseIMFFixdate parses an IMF-fixdate strictly: the exact form, a date and
// time that exist, and the weekday of that date.
func parseIMFFixdate(value string) (time.Time, bool) {
	m := imfFixdate.FindStringSubmatch(value)
	if m == nil {
		return time.Time{}, false
	}
	day, _ := strconv.Atoi(m[2])
	year, _ := strconv.Atoi(m[4])
	hour, _ := strconv.Atoi(m[5])
	minute, _ := strconv.Atoi(m[6])
	second, _ := strconv.Atoi(m[7])
	month := 0
	for i, name := range imfMonths {
		if name == m[3] {
			month = i + 1
		}
	}
	if year < 1 || hour > 23 || minute > 59 || second > 59 {
		return time.Time{}, false
	}
	t := time.Date(year, time.Month(month), day, hour, minute, second, 0, time.UTC)
	if t.Day() != day || int(t.Month()) != month || t.Weekday().String()[:3] != m[1] {
		return time.Time{}, false
	}
	return t, true
}

// clampRetryAfter clamps a delay to 0 … 365 days.
func clampRetryAfter(d time.Duration) time.Duration {
	return min(maxRetryAfter, max(0, d))
}

// parseRetryAfter reads Retry-After as delta-seconds or an IMF-fixdate
// measured against the response's Date, and clamps it to 0 … 365 days. now is
// the local clock, used when the response has no valid IMF-fixdate Date.
func parseRetryAfter(r *reply, now time.Time) (time.Duration, bool) {
	value, ok := r.value("Retry-After")
	if !ok {
		return 0, false
	}
	if allDigits(value) {
		digits := strings.TrimLeft(value, "0")
		if len(digits) > len(strconv.Itoa(int(maxRetryAfter/time.Second))) {
			return maxRetryAfter, true
		}
		if digits == "" {
			return 0, true
		}
		seconds, _ := strconv.ParseInt(digits, 10, 64)
		return clampRetryAfter(time.Duration(seconds) * time.Second), true
	}
	retryAt, ok := parseIMFFixdate(value)
	if !ok {
		return 0, false
	}
	base := now
	if dateValue, has := r.value("Date"); has {
		if date, valid := parseIMFFixdate(dateValue); valid {
			base = date
		}
	}
	return clampRetryAfter(retryAt.Sub(base)), true
}

// integerHeader reads a header that must be digits and at most limit;
// anything else counts as missing.
func (r *reply) integerHeader(name string, limit int64) (int64, bool) {
	value, ok := r.value(name)
	if !ok || !allDigits(value) {
		return 0, false
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n > limit {
		return 0, false
	}
	return n, true
}

// responseMeta builds the metadata from the headers; a missing header is
// left out, never zero-filled.
func (r *reply) responseMeta(idempotencyKey string, replayed bool) *ResponseMeta {
	meta := &ResponseMeta{
		RequestID:      r.identifier("X-Request-Id"),
		RayID:          r.identifier("CF-Ray"),
		IdempotencyKey: idempotencyKey,
		Replayed:       replayed,
	}
	if credits, ok := r.integerHeader("X-AlsoAsked-Credits", maxCount); ok {
		meta.Credits = &credits
	}
	limit, hasLimit := r.integerHeader("X-RateLimit-Limit", maxCount)
	remaining, hasRemaining := r.integerHeader("X-RateLimit-Remaining", maxCount)
	reset, hasReset := r.integerHeader("X-RateLimit-Reset", maxReset)
	if hasLimit && hasRemaining && hasReset {
		meta.RateLimit = &RateLimit{Limit: limit, Remaining: remaining, ResetAt: time.Unix(reset, 0).UTC()}
	}
	return meta
}

// isReplayed reports whether an Idempotent-Replayed value means a replay:
// true, trimmed of spaces and tabs, compared ASCII case-insensitively.
func isReplayed(r *reply) bool {
	value, ok := r.value("Idempotent-Replayed")
	return ok && strings.EqualFold(strings.Trim(value, " \t"), "true")
}

// metaOf returns the response's metadata with the search's key and whether
// the server replayed it, filling in a body Ray ID for an error response.
func metaOf(r *reply, key string, replayed bool) *ResponseMeta {
	meta := r.responseMeta(key, replayed)
	if meta.RayID == "" {
		meta.RayID = r.observedRayID()
	}
	return meta
}
