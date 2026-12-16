package alsoasked

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// This file holds the tree decoders that decoded every body before the typed
// wire structs of wire.go did: a body parsed into a generic tree, then copied
// into the models. They are the oracle of decode_differential_test.go and of
// the fuzz targets, which require the typed decoders to give the same models,
// and take about nine times the body's size in memory.
//
// The oracle reads its own scalars and JSON independently of the production
// helpers, so a bug shared by the typed and tree paths cannot hide: the two
// implementations must agree on the contract's rules, not just on a helper.

var oracleTimestampPattern = regexp.MustCompile(
	`^([0-9]{4})-([0-9]{2})-([0-9]{2})[Tt]([0-9]{2}):([0-9]{2}):([0-9]{2})(?:\.([0-9]+))?(?:[Zz]|([+-])([0-9]{2}):([0-9]{2}))$`,
)

func oracleObject(v any) jsonObject {
	if object, ok := v.(jsonObject); ok {
		return object
	}
	return nil
}

func oracleList(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return nil
}

func oracleText(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	return ""
}

func oracleOptionalText(v any) *string {
	text, ok := v.(string)
	if !ok {
		return nil
	}
	return &text
}

func oracleBool(v any) (flag, ok bool) {
	flag, ok = v.(bool)
	return flag, ok
}

func oracleOptionalBool(v any) *bool {
	flag, ok := v.(bool)
	if !ok {
		return nil
	}
	return &flag
}

func oracleTexts(v any) []string {
	list := oracleList(v)
	out := make([]string, len(list))
	for i, item := range list {
		out[i] = oracleText(item)
	}
	return out
}

func oracleFloat(v any) (float64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := strconv.ParseFloat(number.String(), 64)
	if err != nil || mathIsNotFinite(f) {
		return 0, false
	}
	return f, true
}

func mathIsNotFinite(f float64) bool {
	return f != f || f > 1.7976931348623157e308 || f < -1.7976931348623157e308
}

func oracleInteger(v any) (int64, bool) {
	number, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	text := number.String()
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, true
	}
	if !strings.ContainsAny(text, ".eE") || len(text) > 256 {
		return 0, false
	}
	mantissa := strings.TrimLeft(text, "-")
	if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
		exponent := mantissa[i+1:]
		if exponent != "" && (exponent[0] == '+' || exponent[0] == '-') {
			exponent = exponent[1:]
		}
		if len(strings.TrimLeft(exponent, "0")) > 3 {
			return 0, false
		}
		mantissa = mantissa[:i]
	}
	if strings.Trim(mantissa, "0.") == "" {
		return 0, true
	}
	rat, ok := new(big.Rat).SetString(text)
	if !ok || !rat.IsInt() || !rat.Num().IsInt64() {
		return 0, false
	}
	return rat.Num().Int64(), true
}

func oracleInt32(v any) (int64, bool) {
	n, ok := oracleInteger(v)
	if !ok || n < -(1<<31) || n >= 1<<31 {
		return 0, false
	}
	return n, true
}

func oracleTimestamp(v any) (time.Time, bool) {
	text, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	m := oracleTimestampPattern.FindStringSubmatch(text)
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
	offsetMinutes, offset := 0, 0
	if m[8] != "" {
		hours, _ := strconv.Atoi(m[9])
		offsetMinutes, _ = strconv.Atoi(m[10])
		offset = hours*60 + offsetMinutes
		if m[8] == "-" {
			offset = -offset
		}
	}
	if year < 1 || month < 1 || month > 12 || hour > 23 || minute > 59 || second > 59 ||
		offsetMinutes > 59 || offset >= 1440 || offset <= -1440 {
		return time.Time{}, false
	}
	local := time.Date(year, time.Month(month), day, hour, minute, second, nanos, time.UTC)
	if local.Day() != day || int(local.Month()) != month {
		return time.Time{}, false
	}
	utc := local.Add(-time.Duration(offset) * time.Minute)
	if utc.Year() < 1 || utc.Year() > 9999 {
		return time.Time{}, false
	}
	return utc, true
}

func oracleTimestampOrEpoch(v any) time.Time {
	if t, ok := oracleTimestamp(v); ok {
		return t
	}
	return time.Unix(0, 0).UTC()
}

func oracleOptionalTimestamp(v any) *time.Time {
	if t, ok := oracleTimestamp(v); ok {
		return &t
	}
	return nil
}

func oracleDecodeResult(wire any) Result {
	data := oracleObject(wire)
	position := oracleList(data["position"])
	positions := make([]int, len(position))
	for i, item := range position {
		n, _ := oracleInt32(item)
		positions[i] = int(n)
	}
	aiOverview, _ := oracleBool(data["ai_overview"])
	return Result{
		Question:             oracleText(data["question"]),
		Position:             positions,
		AnswerExcerpt:        oracleOptionalText(data["answer_excerpt"]),
		AnswerHref:           oracleOptionalText(data["answer_href"]),
		AnswerPageTitle:      oracleOptionalText(data["answer_page_title"]),
		AiOverview:           aiOverview,
		AiOverviewHrefs:      oracleTexts(data["ai_overview_hrefs"]),
		AiOverviewPageTitles: oracleTexts(data["ai_overview_page_titles"]),
		Results:              oracleDecodeResults(data["results"]),
	}
}

func oracleDecodeResults(wire any) []Result {
	list := oracleList(wire)
	out := make([]Result, len(list))
	for i, item := range list {
		out[i] = oracleDecodeResult(item)
	}
	return out
}

func oracleDecodeQuery(wire any) Query {
	data := oracleObject(wire)
	return Query{
		Term:             oracleText(data["term"]),
		Status:           QueryStatus(oracleText(data["status"])),
		LanguageFallback: oracleOptionalBool(data["language_fallback"]),
		RegionFallback:   oracleOptionalBool(data["region_fallback"]),
		Results:          oracleDecodeResults(data["results"]),
	}
}

func oracleDecodeCoordinates(data jsonObject) *Coordinates {
	latitude, hasLatitude := oracleFloat(data["latitude"])
	longitude, hasLongitude := oracleFloat(data["longitude"])
	if !hasLatitude || !hasLongitude {
		return nil
	}
	return &Coordinates{Latitude: latitude, Longitude: longitude}
}

func oracleDecodeCommon(data jsonObject, id string) searchCommon {
	common := searchCommon{
		id:          id,
		coordinates: oracleDecodeCoordinates(data),
		createdAt:   oracleTimestampOrEpoch(data["created_at"]),
		updatedAt:   oracleTimestampOrEpoch(data["updated_at"]),
		cachedAt:    oracleOptionalTimestamp(data["cached_at"]),
		cached:      oracleOptionalBool(data["cached"]),
	}
	common.deleted, _ = oracleBool(data["deleted"])
	if s := oracleOptionalText(data["language"]); s != nil {
		language := Language(*s)
		common.language = &language
	}
	if s := oracleOptionalText(data["region"]); s != nil {
		region := Region(*s)
		common.region = &region
	}
	if s := oracleOptionalText(data["status"]); s != nil {
		status := SearchStatus(*s)
		common.status = &status
	}
	if n, ok := oracleInt32(data["depth"]); ok {
		depth := int(n)
		common.depth = &depth
	}
	return common
}

// oracleRequireID returns the object's id, or a decode error when it isn't a
// string.
func oracleRequireID(data jsonObject, what string) (string, error) {
	id, ok := data["id"].(string)
	if !ok {
		return "", errors.Join(errDecode, errors.New("the response has no "+what+" id"))
	}
	return id, nil
}

// oracleRequireObject returns the body as an object, or a decode error.
func oracleRequireObject(wire any) (jsonObject, error) {
	object, ok := wire.(jsonObject)
	if !ok {
		return nil, errors.Join(errDecode, errors.New("the body isn't a JSON object"))
	}
	return object, nil
}

// oracleParseJSON parses a body independently of the production parser.
func oracleParseJSON(raw []byte) (any, error) {
	if len(raw) == 0 {
		return nil, errors.Join(errDecode, errors.New("empty body"))
	}
	if !utf8.Valid(raw) {
		return nil, errors.Join(errDecode, errors.New("body isn't UTF-8"))
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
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

// decodeSearch decodes a search, keeping whether queries was sent for
// IsComplete.
func decodeSearch(wire any, meta *ResponseMeta) (*Search, error) {
	data, err := oracleRequireObject(wire)
	if err != nil {
		return nil, err
	}
	id, err := oracleRequireID(data, "search")
	if err != nil {
		return nil, err
	}
	common := oracleDecodeCommon(data, id)
	queryList := oracleList(data["queries"])
	queries := make([]Query, len(queryList))
	for i, item := range queryList {
		queries[i] = oracleDecodeQuery(item)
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
	data := oracleObject(wire)
	id, err := oracleRequireID(data, "search")
	if err != nil {
		return SearchSummary{}, err
	}
	common := oracleDecodeCommon(data, id)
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
		Terms:       oracleTexts(data["terms"]),
	}, nil
}

func decodeAccount(wire any, meta *ResponseMeta) (*Account, error) {
	data, err := oracleRequireObject(wire)
	if err != nil {
		return nil, err
	}
	id, err := oracleRequireID(data, "account")
	if err != nil {
		return nil, err
	}
	credits, _ := oracleInteger(data["credits"])
	planCredits, _ := oracleInteger(data["web_credits"])
	payAsYouGo, _ := oracleInteger(data["api_credits"])
	return &Account{
		ID:                id,
		Name:              oracleText(data["name"]),
		Email:             oracleText(data["email"]),
		PlanType:          PlanType(oracleText(data["plan_type"])),
		Credits:           credits,
		PlanCredits:       planCredits,
		PayAsYouGoCredits: payAsYouGo,
		CreditsResetAt:    oracleTimestampOrEpoch(data["credits_reset_at"]),
		RegisteredAt:      oracleTimestampOrEpoch(data["registered_at"]),
		Meta:              meta,
	}, nil
}

func decodePage(wire any, meta *ResponseMeta) (*SearchPage, error) {
	data, err := oracleRequireObject(wire)
	if err != nil {
		return nil, err
	}
	items := oracleList(data["results"])
	results := make([]SearchSummary, len(items))
	for i, item := range items {
		summary, summaryErr := decodeSearchSummary(item)
		if summaryErr != nil {
			return nil, summaryErr
		}
		results[i] = summary
	}
	total, _ := oracleInteger(data["total"])
	page, _ := oracleInteger(data["page"])
	return &SearchPage{Results: results, Total: total, Page: page, Meta: meta}, nil
}

// decodeWebhook decodes an authentic webhook body into its event envelope.
func decodeWebhook(raw []byte) (*WebhookEvent, error) {
	wire, err := oracleParseJSON(raw)
	if err != nil {
		return nil, err
	}
	body, err := oracleRequireObject(wire)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"event_id", "id"} {
		if value, present := body[name]; present {
			if _, isString := value.(string); !isString {
				return nil, errWebhookBody
			}
		}
	}
	_, hasEventID := body["event_id"]
	if !hasEventID {
		if body, err = normaliseV1(body); err != nil {
			return nil, err
		}
	}
	search, err := decodeSearch(body, nil)
	if err != nil {
		return nil, err
	}
	event := &WebhookEvent{Format: WebhookFormatV1, Search: *search}
	if hasEventID {
		event.Format = WebhookFormatV11
		event.EventID = oracleOptionalText(body["event_id"])
		if s := oracleOptionalText(body["event_type"]); s != nil {
			eventType := WebhookEventType(*s)
			event.Type = &eventType
		}
		if s := oracleOptionalText(body["environment"]); s != nil {
			environment := Environment(*s)
			event.Environment = &environment
		}
	}
	return event, nil
}
