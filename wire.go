package alsoasked

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"
	"time"
)

// The wire types below are what the API's JSON is decoded into, before it is
// mapped once to the public models. They are lenient the way the contract
// asks, and a field of the wrong type is never an error: each field has a type
// whose UnmarshalJSON never fails, and wirescan.go reads the keys exactly.

// stringLiteral reads a JSON string.
func stringLiteral(b []byte) (string, bool) {
	if len(b) < 2 || b[0] != '"' {
		return "", false
	}
	// A string without an escape is its own text: the body is valid UTF-8
	// and json has checked it is one JSON value.
	if !bytes.ContainsRune(b, '\\') {
		return string(b[1 : len(b)-1]), true
	}
	var text string
	if json.Unmarshal(b, &text) != nil {
		return "", false
	}
	return text, true
}

// integerLiteral reads a JSON number that holds an integer in int64,
// 52, 52.0 and 1.1e2 alike. A fraction or a value outside int64 isn't one.
func integerLiteral(b []byte) (int64, bool) {
	if len(b) == 0 || (b[0] != '-' && (b[0] < '0' || b[0] > '9')) {
		return 0, false
	}
	text := string(b)
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		return n, true
	}
	if !strings.ContainsAny(text, ".eE") {
		return 0, false
	}
	if len(text) > 256 {
		return 0, false
	}
	// A zero mantissa is zero whatever the exponent.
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

// int32Literal reads a JSON number that holds an integer in int32.
func int32Literal(b []byte) (int64, bool) {
	n, ok := integerLiteral(b)
	if !ok || n < -(1<<31) || n > 1<<31-1 {
		return 0, false
	}
	return n, true
}

// optText is a JSON string; anything else, null included, is not ok.
type optText struct {
	s  string
	ok bool
}

// UnmarshalJSON reads the string and never fails.
func (t *optText) UnmarshalJSON(b []byte) error {
	t.s, t.ok = stringLiteral(b)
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
	switch string(b) {
	case "true":
		v.v, v.ok = true, true
	case "false":
		v.v, v.ok = false, true
	default:
		v.v, v.ok = false, false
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
	if len(b) == 0 || (b[0] != '-' && (b[0] < '0' || b[0] > '9')) {
		return nil
	}
	if v, err := strconv.ParseFloat(string(b), 64); err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) {
		f.f, f.ok = v, true
	}
	return nil
}

// lenInt is a JSON number that holds an integer; anything else is not ok.
type lenInt struct {
	n  int64
	ok bool
}

// UnmarshalJSON reads the number and never fails.
func (i *lenInt) UnmarshalJSON(b []byte) error {
	i.n, i.ok = integerLiteral(b)
	return nil
}

// lenInt32 is a JSON number that holds an int32 integer; anything else is not ok.
type lenInt32 struct {
	n  int64
	ok bool
}

// UnmarshalJSON reads the number and never fails.
func (i *lenInt32) UnmarshalJSON(b []byte) error {
	i.n, i.ok = int32Literal(b)
	return nil
}

// lenTime is a JSON string that holds an RFC 3339 timestamp with Z or a
// numeric offset; anything else is not ok.
type lenTime struct {
	t  time.Time
	ok bool
}

// UnmarshalJSON reads the timestamp and never fails.
func (t *lenTime) UnmarshalJSON(b []byte) error {
	t.t, t.ok = time.Time{}, false
	if text, ok := stringLiteral(b); ok {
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
	p.text, p.isString = stringLiteral(b)
	return nil
}

// wireResult is a result. bad is set where its own list of results, or one
// below it, isn't a list of objects, which only a v1 webhook body refuses.
type wireResult struct {
	Question             optText
	Position             []lenInt32
	AnswerExcerpt        optText
	AnswerHref           optText
	AnswerPageTitle      optText
	AiOverview           optBool
	AiOverviewHrefs      []string
	AiOverviewPageTitles []string
	Results              []wireResult

	bad bool
}

type wireQuery struct {
	Term             optText
	Status           optText
	LanguageFallback optBool
	RegionFallback   optBool
	Results          []wireResult

	// raws is the JSON text of each result of Results, for a v1 body to
	// find the copies in.
	raws [][]byte
	bad  bool
}

// wireSearchBase is what a search and a search history item share.
type wireSearchBase struct {
	ID        optText
	Language  optText
	Region    optText
	Latitude  optFloat
	Longitude optFloat
	Status    optText
	Deleted   optBool
	Depth     lenInt32
	Cached    optBool
	CreatedAt lenTime
	UpdatedAt lenTime
	CachedAt  lenTime
}

// wireSearch is a search. QueriesSent tells a queries the API sent, whatever
// its type, from one it left out or sent as null; bad is as for a result.
type wireSearch struct {
	wireSearchBase

	Queries     []wireQuery
	QueriesSent bool
	bad         bool
}

type wireSummary struct {
	wireSearchBase

	Terms []string
}

type wirePage struct {
	Results []wireSummary
	Total   lenInt
	Page    lenInt
}

type wireAccount struct {
	ID             optText
	Name           optText
	Email          optText
	PlanType       optText
	Credits        lenInt
	WebCredits     lenInt
	APICredits     lenInt
	CreditsResetAt lenTime
	RegisteredAt   lenTime
}

// wireWebhook is a webhook body: the search, and the envelope's fields.
type wireWebhook struct {
	wireSearch

	EventID     presentText
	EventType   optText
	Environment optText
}

// orEmpty returns a decoded list of strings, empty where it was null or absent.
func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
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
		AiOverviewHrefs:      orEmpty(w.AiOverviewHrefs),
		AiOverviewPageTitles: orEmpty(w.AiOverviewPageTitles),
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
		out[i] = mapResult(w, position, mapResults(w.Results))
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
			Results:          mapResults(w.Results),
		}
	}
	return out
}

// search maps a decoded wire search to the public model.
func (w *wireSearch) search(meta *ResponseMeta) (*Search, error) {
	return w.build(meta, mapQueries(w.Queries), w.QueriesSent)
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
	s, err := openBody(body)
	if err != nil {
		return nil, err
	}
	var wire wireSearch
	s.search(&wire)
	return wire.search(meta)
}

// readAccount decodes the account body.
func readAccount(body []byte, meta *ResponseMeta) (*Account, error) {
	s, err := openBody(body)
	if err != nil {
		return nil, err
	}
	var wire wireAccount
	s.account(&wire)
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
	s, err := openBody(body)
	if err != nil {
		return nil, err
	}
	var wire wirePage
	s.page(&wire)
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
			Terms:       orEmpty(w.Terms),
		}
	}
	return &SearchPage{Results: results, Total: wire.Total.n, Page: wire.Page.n, Meta: meta}, nil
}

// readWebhook decodes an authentic webhook body into its event envelope. A v1
// body, which has no event_id, is normalised first.
func readWebhook(raw []byte) (*WebhookEvent, error) {
	s, err := openBody(raw)
	if err != nil {
		return nil, err
	}
	var wire wireWebhook
	s.webhook(&wire)
	if !wire.ID.ok || (wire.EventID.present && !wire.EventID.isString) {
		return nil, errWebhookBody
	}
	v1 := !wire.EventID.present
	var (
		queries []Query
		sent    bool
	)
	if v1 {
		queries, sent, err = v1Normalised(&wire)
	} else {
		queries, sent = mapQueries(wire.Queries), wire.QueriesSent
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
