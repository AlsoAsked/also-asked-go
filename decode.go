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

// parseJSON parses a response body's JSON, keeping numbers as [json.Number]. A
// body that starts with a byte order mark isn't JSON text, and neither is one
// with invalid UTF-8.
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

func asOptionalBool(v any) *bool {
	if b, ok := v.(bool); ok {
		return &b
	}
	return nil
}

// asInteger reads a JSON number that holds an integer, `52` and `52.0` alike.
func asInteger(v any) (int64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	if n, err := strconv.ParseInt(number.String(), 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || math.IsInf(f, 0) || f != math.Trunc(f) || math.Abs(f) >= 1<<63 {
		return 0, false
	}
	return int64(f), true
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

func asTexts(v any) []string {
	list := asList(v)
	out := make([]string, len(list))
	for i, item := range list {
		out[i] = asText(item)
	}
	return out
}

// parseTimestamp reads a wire timestamp that was decoded into a tree.
func parseTimestamp(v any) (time.Time, bool) {
	text, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	return parseTimestampText(text)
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
	return t.Add(-time.Duration(offset) * time.Minute), true
}

// epoch is what a missing or unusable timestamp decodes to.
func epoch() time.Time {
	return time.Unix(0, 0).UTC()
}

func timestampOrEpoch(v any) time.Time {
	if t, ok := parseTimestamp(v); ok {
		return t
	}
	return epoch()
}

func optionalTimestamp(v any) *time.Time {
	if t, ok := parseTimestamp(v); ok {
		return &t
	}
	return nil
}

func decodeResult(wire any) Result {
	data := asObject(wire)
	position := asList(data["position"])
	positions := make([]int, len(position))
	for i, item := range position {
		n, _ := asInteger(item)
		positions[i] = int(n)
	}
	aiOverview, _ := asBool(data["ai_overview"])
	return Result{
		Question:             asText(data["question"]),
		Position:             positions,
		AnswerExcerpt:        asOptionalText(data["answer_excerpt"]),
		AnswerHref:           asOptionalText(data["answer_href"]),
		AnswerPageTitle:      asOptionalText(data["answer_page_title"]),
		AiOverview:           aiOverview,
		AiOverviewHrefs:      asTexts(data["ai_overview_hrefs"]),
		AiOverviewPageTitles: asTexts(data["ai_overview_page_titles"]),
		Results:              decodeResults(data["results"]),
	}
}

func decodeResults(wire any) []Result {
	list := asList(wire)
	out := make([]Result, len(list))
	for i, item := range list {
		out[i] = decodeResult(item)
	}
	return out
}

func decodeQuery(wire any) Query {
	data := asObject(wire)
	return Query{
		Term:             asText(data["term"]),
		Status:           QueryStatus(asText(data["status"])),
		LanguageFallback: asOptionalBool(data["language_fallback"]),
		RegionFallback:   asOptionalBool(data["region_fallback"]),
		Results:          decodeResults(data["results"]),
	}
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

func decodeCoordinates(data jsonObject) *Coordinates {
	latitude, hasLatitude := asFloat(data["latitude"])
	longitude, hasLongitude := asFloat(data["longitude"])
	if !hasLatitude || !hasLongitude {
		return nil
	}
	return &Coordinates{Latitude: latitude, Longitude: longitude}
}

func decodeCommon(data jsonObject, id string) searchCommon {
	common := searchCommon{
		id:          id,
		coordinates: decodeCoordinates(data),
		createdAt:   timestampOrEpoch(data["created_at"]),
		updatedAt:   timestampOrEpoch(data["updated_at"]),
		cachedAt:    optionalTimestamp(data["cached_at"]),
		cached:      asOptionalBool(data["cached"]),
	}
	common.deleted, _ = asBool(data["deleted"])
	if s := asOptionalText(data["language"]); s != nil {
		language := Language(*s)
		common.language = &language
	}
	if s := asOptionalText(data["region"]); s != nil {
		region := Region(*s)
		common.region = &region
	}
	if s := asOptionalText(data["status"]); s != nil {
		status := SearchStatus(*s)
		common.status = &status
	}
	if n, ok := asInteger(data["depth"]); ok {
		depth := int(n)
		common.depth = &depth
	}
	return common
}

// requireObject returns the body as an object, or a decode error.
func requireObject(wire any) (jsonObject, error) {
	object, ok := wire.(jsonObject)
	if !ok {
		return nil, errors.Join(errDecode, errors.New("the body isn't a JSON object"))
	}
	return object, nil
}

// requireID returns the object's id, or a decode error when it isn't a string.
func requireID(data jsonObject, what string) (string, error) {
	id, ok := data["id"].(string)
	if !ok {
		return "", errors.Join(errDecode, errors.New("the response has no "+what+" id"))
	}
	return id, nil
}

// decodeSearch decodes a search, keeping whether queries was sent for
// IsComplete.
func decodeSearch(wire any, meta *ResponseMeta) (*Search, error) {
	data, err := requireObject(wire)
	if err != nil {
		return nil, err
	}
	id, err := requireID(data, "search")
	if err != nil {
		return nil, err
	}
	common := decodeCommon(data, id)
	queryList := asList(data["queries"])
	queries := make([]Query, len(queryList))
	for i, item := range queryList {
		queries[i] = decodeQuery(item)
	}
	return &Search{
		ID:          common.id,
		Language:    common.language,
		Region:      common.region,
		Coordinates: common.coordinates,
		Status:      common.status,
		Deleted:     common.deleted,
		Depth:       common.depth,
		Cached:      common.cached,
		CreatedAt:   common.createdAt,
		UpdatedAt:   common.updatedAt,
		CachedAt:    common.cachedAt,
		Queries:     queries,
		Meta:        meta,

		queriesSent: data["queries"] != nil,
	}, nil
}

func decodeSearchSummary(wire any) (SearchSummary, error) {
	data := asObject(wire)
	id, err := requireID(data, "search")
	if err != nil {
		return SearchSummary{}, err
	}
	common := decodeCommon(data, id)
	return SearchSummary{
		ID:          common.id,
		Language:    common.language,
		Region:      common.region,
		Coordinates: common.coordinates,
		Status:      common.status,
		Deleted:     common.deleted,
		Depth:       common.depth,
		Cached:      common.cached,
		CreatedAt:   common.createdAt,
		UpdatedAt:   common.updatedAt,
		CachedAt:    common.cachedAt,
		Terms:       asTexts(data["terms"]),
	}, nil
}

func decodeAccount(wire any, meta *ResponseMeta) (*Account, error) {
	data, err := requireObject(wire)
	if err != nil {
		return nil, err
	}
	id, err := requireID(data, "account")
	if err != nil {
		return nil, err
	}
	credits, _ := asInteger(data["credits"])
	planCredits, _ := asInteger(data["web_credits"])
	payAsYouGo, _ := asInteger(data["api_credits"])
	return &Account{
		ID:                id,
		Name:              asText(data["name"]),
		Email:             asText(data["email"]),
		PlanType:          PlanType(asText(data["plan_type"])),
		Credits:           credits,
		PlanCredits:       planCredits,
		PayAsYouGoCredits: payAsYouGo,
		CreditsResetAt:    timestampOrEpoch(data["credits_reset_at"]),
		RegisteredAt:      timestampOrEpoch(data["registered_at"]),
		Meta:              meta,
	}, nil
}

func decodePage(wire any, meta *ResponseMeta) (*SearchPage, error) {
	data, err := requireObject(wire)
	if err != nil {
		return nil, err
	}
	items := asList(data["results"])
	results := make([]SearchSummary, len(items))
	for i, item := range items {
		summary, err := decodeSearchSummary(item)
		if err != nil {
			return nil, err
		}
		results[i] = summary
	}
	total, _ := asInteger(data["total"])
	page, _ := asInteger(data["page"])
	return &SearchPage{Results: results, Total: total, Page: page, Meta: meta}, nil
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
