package alsoasked

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"time"
)

// The wire types below are what the API's JSON is decoded into with
// encoding/json, before it is mapped once to the public models. Each field
// uses a lenient type whose UnmarshalJSON never fails, so a wrong-typed field
// decodes as if it were missing and the rest of the body still decodes.

// unmarshalString reads a JSON string.
func unmarshalString(b []byte) (string, bool) {
	b = bytes.TrimSpace(b)
	if len(b) == 0 || b[0] != '"' {
		return "", false
	}
	var text string
	if json.Unmarshal(b, &text) != nil {
		return "", false
	}
	return text, true
}

// optText is a JSON string; anything else, null included, is not ok.
type optText struct {
	s  string
	ok bool
}

// UnmarshalJSON reads the string and never fails.
func (t *optText) UnmarshalJSON(b []byte) error {
	t.s, t.ok = unmarshalString(b)
	return nil
}

// ptr returns the text, or nil where it was missing.
func (t optText) ptr() *string {
	if !t.ok {
		return nil
	}
	return &t.s
}

// optBool is a JSON boolean; anything else is not ok.
type optBool struct {
	v  bool
	ok bool
}

// UnmarshalJSON reads the boolean and never fails.
func (v *optBool) UnmarshalJSON(b []byte) error {
	v.v, v.ok = false, false
	switch string(bytes.TrimSpace(b)) {
	case "true":
		v.v, v.ok = true, true
	case "false":
		v.v, v.ok = false, true
	}
	return nil
}

// ptr returns the boolean, or nil where it was missing.
func (v optBool) ptr() *bool {
	if !v.ok {
		return nil
	}
	return &v.v
}

// optFloat is a finite JSON number; anything else is not ok.
type optFloat struct {
	f  float64
	ok bool
}

// UnmarshalJSON reads the number and never fails.
func (f *optFloat) UnmarshalJSON(b []byte) error {
	f.f, f.ok = 0, false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return nil
	}
	var value float64
	if json.Unmarshal(trimmed, &value) == nil && !math.IsInf(value, 0) && !math.IsNaN(value) {
		f.f, f.ok = value, true
	}
	return nil
}

// lenInt is a JSON integer in int64; anything else is not ok.
type lenInt struct {
	n  int64
	ok bool
}

// UnmarshalJSON reads the integer and never fails.
func (i *lenInt) UnmarshalJSON(b []byte) error {
	i.n, i.ok = 0, false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return nil
	}
	var n int64
	if json.Unmarshal(trimmed, &n) == nil {
		i.n, i.ok = n, true
	}
	return nil
}

// lenInt32 is a JSON integer in int32; anything else is not ok.
type lenInt32 struct {
	n  int64
	ok bool
}

// UnmarshalJSON reads the integer and never fails.
func (i *lenInt32) UnmarshalJSON(b []byte) error {
	i.n, i.ok = 0, false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
		return nil
	}
	var n int32
	if json.Unmarshal(trimmed, &n) == nil {
		i.n, i.ok = int64(n), true
	}
	return nil
}

// lenTime is a JSON string that holds an RFC 3339 timestamp; anything else is
// not ok.
type lenTime struct {
	t  time.Time
	ok bool
}

// UnmarshalJSON reads the timestamp and never fails.
func (t *lenTime) UnmarshalJSON(b []byte) error {
	t.t, t.ok = time.Time{}, false
	if text, ok := unmarshalString(b); ok {
		t.t, t.ok = parseTimestampText(text)
	}
	return nil
}

// orEpoch returns the time, or the epoch where the field was missing.
func (t lenTime) orEpoch() time.Time {
	if t.ok {
		return t.t
	}
	return epoch()
}

// optional returns the time, or nil where the field was missing.
func (t lenTime) optional() *time.Time {
	if !t.ok {
		return nil
	}
	return &t.t
}

// presentText is a field that is either absent, or present as a string or as
// something else: a webhook's event_id tells a v1.1 body from a v1 one.
type presentText struct {
	present  bool
	isString bool
	text     string
}

// UnmarshalJSON records the field and never fails; it also runs for null.
func (p *presentText) UnmarshalJSON(b []byte) error {
	p.present = true
	p.text, p.isString = unmarshalString(b)
	return nil
}

// textList is a JSON list of strings; anything else is empty, and a
// wrong-typed item is the empty string.
type textList []string

// UnmarshalJSON reads the list and never fails.
func (l *textList) UnmarshalJSON(b []byte) error {
	*l = nil
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	_ = json.Unmarshal(trimmed, &items)
	out := make(textList, len(items))
	for i, item := range items {
		if text, ok := unmarshalString(item); ok {
			out[i] = text
		}
	}
	*l = out
	return nil
}

// stringsOrEmpty returns the list, empty where it was nil.
func (l textList) stringsOrEmpty() []string {
	if l == nil {
		return []string{}
	}
	return []string(l)
}

// int32List is a JSON list of int32 integers; anything else is empty, and a
// wrong-typed item is the zero integer.
type int32List []lenInt32

// UnmarshalJSON reads the list and never fails.
func (l *int32List) UnmarshalJSON(b []byte) error {
	*l = nil
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	_ = json.Unmarshal(trimmed, &items)
	out := make(int32List, len(items))
	for i, item := range items {
		_ = out[i].UnmarshalJSON(item)
	}
	*l = out
	return nil
}

// resultList is a JSON list of results. bad is set where one item isn't an
// object or a nested results field isn't a list of objects, which only a v1
// webhook body refuses.
type resultList struct {
	items []wireResult
	bad   bool
}

// UnmarshalJSON reads the list and never fails.
func (l *resultList) UnmarshalJSON(b []byte) error {
	l.items, l.bad = nil, false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil
	}
	if trimmed[0] != '[' {
		l.bad = true
		return nil
	}
	var items []json.RawMessage
	_ = json.Unmarshal(trimmed, &items)
	l.items = make([]wireResult, len(items))
	for i, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) == 0 || item[0] != '{' {
			l.bad = true
			continue
		}
		if err := json.Unmarshal(item, &l.items[i]); err != nil {
			l.bad = true
		}
		l.bad = l.bad || l.items[i].Results.bad
	}
	return nil
}

// wireResult is a result.
type wireResult struct {
	Question             optText    `json:"question"`
	Position             int32List  `json:"position"`
	AnswerExcerpt        optText    `json:"answer_excerpt"`
	AnswerHref           optText    `json:"answer_href"`
	AnswerPageTitle      optText    `json:"answer_page_title"`
	AiOverview           optBool    `json:"ai_overview"`
	AiOverviewHrefs      textList   `json:"ai_overview_hrefs"`
	AiOverviewPageTitles textList   `json:"ai_overview_page_titles"`
	Results              resultList `json:"results"`
}

type wireQuery struct {
	Term             optText    `json:"term"`
	Status           optText    `json:"status"`
	LanguageFallback optBool    `json:"language_fallback"`
	RegionFallback   optBool    `json:"region_fallback"`
	Results          resultList `json:"results"`
}

// queryList is the queries field: sent is true when the wire sent a non-null
// value of any type, and bad records a queries or results value that can't be
// normalised for a v1 body.
type queryList struct {
	items []wireQuery
	sent  bool
	bad   bool
}

// UnmarshalJSON reads the list and never fails.
func (l *queryList) UnmarshalJSON(b []byte) error {
	l.items, l.sent, l.bad = nil, true, false
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		l.sent = false
		return nil
	}
	if trimmed[0] != '[' {
		l.bad = true
		return nil
	}
	var raw []json.RawMessage
	_ = json.Unmarshal(trimmed, &raw)
	l.items = make([]wireQuery, len(raw))
	for i, item := range raw {
		item = bytes.TrimSpace(item)
		if len(item) == 0 || item[0] != '{' {
			l.bad = true
			continue
		}
		if err := json.Unmarshal(item, &l.items[i]); err != nil {
			l.bad = true
		}
		l.bad = l.bad || l.items[i].Results.bad
	}
	return nil
}

// wireSearchBase is what a search and a search history item share.
type wireSearchBase struct {
	ID        optText  `json:"id"`
	Language  optText  `json:"language"`
	Region    optText  `json:"region"`
	Latitude  optFloat `json:"latitude"`
	Longitude optFloat `json:"longitude"`
	Status    optText  `json:"status"`
	Deleted   optBool  `json:"deleted"`
	Depth     lenInt32 `json:"depth"`
	Cached    optBool  `json:"cached"`
	CreatedAt lenTime  `json:"created_at"`
	UpdatedAt lenTime  `json:"updated_at"`
	CachedAt  lenTime  `json:"cached_at"`
}

// wireSearch is a search.
type wireSearch struct {
	wireSearchBase

	Queries queryList `json:"queries"`
}

type wireSummary struct {
	wireSearchBase

	Terms textList `json:"terms"`
}

// summaryList is a JSON list of search history items; a non-object item is
// skipped.
type summaryList []wireSummary

// UnmarshalJSON reads the list and never fails.
func (l *summaryList) UnmarshalJSON(b []byte) error {
	*l = nil
	trimmed := bytes.TrimSpace(b)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil
	}
	var items []json.RawMessage
	_ = json.Unmarshal(trimmed, &items)
	out := make(summaryList, 0, len(items))
	for _, item := range items {
		item = bytes.TrimSpace(item)
		if len(item) == 0 || item[0] != '{' {
			continue
		}
		var summary wireSummary
		if json.Unmarshal(item, &summary) == nil {
			out = append(out, summary)
		}
	}
	*l = out
	return nil
}

type wirePage struct {
	Results summaryList `json:"results"`
	Total   lenInt      `json:"total"`
	Page    lenInt      `json:"page"`
}

type wireAccount struct {
	ID             optText `json:"id"`
	Name           optText `json:"name"`
	Email          optText `json:"email"`
	PlanType       optText `json:"plan_type"`
	Credits        lenInt  `json:"credits"`
	WebCredits     lenInt  `json:"web_credits"`
	APICredits     lenInt  `json:"api_credits"`
	CreditsResetAt lenTime `json:"credits_reset_at"`
	RegisteredAt   lenTime `json:"registered_at"`
}

// wireWebhook is a webhook body: the search, and the envelope's fields.
type wireWebhook struct {
	wireSearch

	EventID     presentText `json:"event_id"`
	EventType   optText     `json:"event_type"`
	Environment optText     `json:"environment"`
}

func (w *wireSearchBase) common(what string) (searchCommon, error) {
	if !w.ID.ok {
		return searchCommon{}, errors.Join(errDecode, errors.New("the response has no "+what+" id"))
	}
	common := searchCommon{
		id:        w.ID.s,
		deleted:   w.Deleted.v,
		cached:    w.Cached.ptr(),
		createdAt: w.CreatedAt.orEpoch(),
		updatedAt: w.UpdatedAt.orEpoch(),
		cachedAt:  w.CachedAt.optional(),
	}
	if w.Latitude.ok && w.Longitude.ok {
		common.coordinates = &Coordinates{Latitude: w.Latitude.f, Longitude: w.Longitude.f}
	}
	if w.Language.ok {
		language := Language(w.Language.s)
		common.language = &language
	}
	if w.Region.ok {
		region := Region(w.Region.s)
		common.region = &region
	}
	if w.Status.ok {
		status := SearchStatus(w.Status.s)
		common.status = &status
	}
	if w.Depth.ok {
		depth := int(w.Depth.n)
		common.depth = &depth
	}
	return common, nil
}

// mapResult maps a result whose position is the one given.
func mapResult(w *wireResult, position []int, children []Result) Result {
	return Result{
		Question:             w.Question.s,
		Position:             position,
		AnswerExcerpt:        w.AnswerExcerpt.ptr(),
		AnswerHref:           w.AnswerHref.ptr(),
		AnswerPageTitle:      w.AnswerPageTitle.ptr(),
		AiOverview:           w.AiOverview.v,
		AiOverviewHrefs:      w.AiOverviewHrefs.stringsOrEmpty(),
		AiOverviewPageTitles: w.AiOverviewPageTitles.stringsOrEmpty(),
		Results:              children,
	}
}

func mapResults(wire []wireResult) []Result {
	out := make([]Result, len(wire))
	for i := range wire {
		w := &wire[i]
		position := make([]int, len(w.Position))
		for j, p := range w.Position {
			position[j] = int(p.n)
		}
		out[i] = mapResult(w, position, mapResults(w.Results.items))
	}
	return out
}

func mapQueries(wire []wireQuery) []Query {
	out := make([]Query, len(wire))
	for i := range wire {
		w := &wire[i]
		out[i] = Query{
			Term:             w.Term.s,
			Status:           QueryStatus(w.Status.s),
			LanguageFallback: w.LanguageFallback.ptr(),
			RegionFallback:   w.RegionFallback.ptr(),
			Results:          mapResults(w.Results.items),
		}
	}
	return out
}

// search maps a decoded wire search to the public model.
func (w *wireSearch) search(meta *ResponseMeta) (*Search, error) {
	return w.build(meta, mapQueries(w.Queries.items), w.Queries.sent)
}

// build maps a wire search with the queries and whether the body sent them.
func (w *wireSearch) build(meta *ResponseMeta, queries []Query, queriesSent bool) (*Search, error) {
	common, err := w.common("search")
	if err != nil {
		return nil, err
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

		queriesSent: queriesSent,
	}, nil
}

// readSearch decodes a search body.
func readSearch(body []byte, meta *ResponseMeta) (*Search, error) {
	var wire wireSearch
	if err := decodeJSONBody(body, &wire); err != nil {
		return nil, err
	}
	return wire.search(meta)
}

// readAccount decodes the account body.
func readAccount(body []byte, meta *ResponseMeta) (*Account, error) {
	var wire wireAccount
	if err := decodeJSONBody(body, &wire); err != nil {
		return nil, err
	}
	if !wire.ID.ok {
		return nil, errors.Join(errDecode, errors.New("the response has no account id"))
	}
	return &Account{
		ID:                wire.ID.s,
		Name:              wire.Name.s,
		Email:             wire.Email.s,
		PlanType:          PlanType(wire.PlanType.s),
		Credits:           wire.Credits.n,
		PlanCredits:       wire.WebCredits.n,
		PayAsYouGoCredits: wire.APICredits.n,
		CreditsResetAt:    wire.CreditsResetAt.orEpoch(),
		RegisteredAt:      wire.RegisteredAt.orEpoch(),
		Meta:              meta,
	}, nil
}

// readPage decodes one page of the search history.
func readPage(body []byte, meta *ResponseMeta) (*SearchPage, error) {
	var wire wirePage
	if err := decodeJSONBody(body, &wire); err != nil {
		return nil, err
	}
	results := make([]SearchSummary, len(wire.Results))
	for i := range wire.Results {
		w := &wire.Results[i]
		common, commonErr := w.common("search")
		if commonErr != nil {
			return nil, commonErr
		}
		results[i] = SearchSummary{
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
			Terms:       w.Terms.stringsOrEmpty(),
		}
	}
	return &SearchPage{Results: results, Total: wire.Total.n, Page: wire.Page.n, Meta: meta}, nil
}

// readWebhook decodes an authentic webhook body into its event envelope. A v1
// body, which has no event_id, is normalised first.
func readWebhook(raw []byte) (*WebhookEvent, error) {
	var wire wireWebhook
	if err := decodeJSONBody(raw, &wire); err != nil {
		return nil, errWebhookBody
	}
	if !wire.ID.ok || (wire.EventID.present && !wire.EventID.isString) {
		return nil, errWebhookBody
	}
	v1 := !wire.EventID.present
	var (
		queries []Query
		sent    bool
		err     error
	)
	if v1 {
		queries, sent, err = v1Normalised(&wire, raw)
	} else {
		queries, sent = mapQueries(wire.Queries.items), wire.Queries.sent
	}
	if err != nil {
		return nil, err
	}
	search, err := wire.build(nil, queries, sent)
	if err != nil {
		return nil, err
	}
	if v1 {
		return &WebhookEvent{Format: WebhookFormatV1, Search: *search}, nil
	}
	eventID := wire.EventID.text
	event := &WebhookEvent{Format: WebhookFormatV11, EventID: &eventID, Search: *search}
	if wire.EventType.ok {
		eventType := WebhookEventType(wire.EventType.s)
		event.Type = &eventType
	}
	if wire.Environment.ok {
		environment := Environment(wire.Environment.s)
		event.Environment = &environment
	}
	return event, nil
}
