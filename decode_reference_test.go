package alsoasked

import (
	"errors"
	"time"
)

// This file holds the tree decoders that decoded every body before the typed
// wire structs of wire.go did: a body parsed into a generic tree, then copied
// into the models. They are the oracle of decode_differential_test.go and of
// the fuzz targets, which require the typed decoders to give the same models,
// and take about nine times the body's size in memory.

func asOptionalBool(v any) *bool {
	if b, ok := v.(bool); ok {
		return &b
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
		summary, summaryErr := decodeSearchSummary(item)
		if summaryErr != nil {
			return nil, summaryErr
		}
		results[i] = summary
	}
	total, _ := asInteger(data["total"])
	page, _ := asInteger(data["page"])
	return &SearchPage{Results: results, Total: total, Page: page, Meta: meta}, nil
}

// decodeWebhook decodes an authentic webhook body into its event envelope.
func decodeWebhook(raw []byte) (*WebhookEvent, error) {
	wire, err := parseJSON(raw)
	if err != nil {
		return nil, err
	}
	body, err := requireObject(wire)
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
		event.EventID = asOptionalText(body["event_id"])
		if s := asOptionalText(body["event_type"]); s != nil {
			eventType := WebhookEventType(*s)
			event.Type = &eventType
		}
		if s := asOptionalText(body["environment"]); s != nil {
			environment := Environment(*s)
			event.Environment = &environment
		}
	}
	return event, nil
}
