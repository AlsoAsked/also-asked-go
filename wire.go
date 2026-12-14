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

// The wire types below are what the API's JSON is decoded into, before it is
// mapped once to the public models. They are lenient the way the contract
// asks, and a field of the wrong type is never an error. encoding/json skips a
// plain string, bool or list field of the wrong type and leaves its zero
// value, but it allocates a pointer before it finds the mismatch, and it
// refuses an integer written 52.0, so the optional fields and the numbers use
// the types here, whose UnmarshalJSON never fails.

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

// integerLiteral reads a JSON number that holds an integer, 52 and 52.0 alike.
func integerLiteral(b []byte) (int64, bool) {
	if len(b) == 0 || (b[0] != '-' && (b[0] < '0' || b[0] > '9')) {
		return 0, false
	}
	if n, err := strconv.ParseInt(string(b), 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(string(b), 64)
	if err != nil || math.IsInf(f, 0) || f != math.Trunc(f) || math.Abs(f) >= 1<<63 {
		return 0, false
	}
	return int64(f), true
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

type wireResult struct {
	Question             string       `json:"question"`
	Position             []lenInt     `json:"position"`
	AnswerExcerpt        optText      `json:"answer_excerpt"`
	AnswerHref           optText      `json:"answer_href"`
	AnswerPageTitle      optText      `json:"answer_page_title"`
	AiOverview           bool         `json:"ai_overview"`
	AiOverviewHrefs      []string     `json:"ai_overview_hrefs"`
	AiOverviewPageTitles []string     `json:"ai_overview_page_titles"`
	Results              []wireResult `json:"results"`
}

type wireQuery struct {
	Term             string       `json:"term"`
	Status           string       `json:"status"`
	LanguageFallback optBool      `json:"language_fallback"`
	RegionFallback   optBool      `json:"region_fallback"`
	Results          []wireResult `json:"results"`
}

// wireSearchBase is what a search and a search history item share.
type wireSearchBase struct {
	ID        optText  `json:"id"`
	Language  optText  `json:"language"`
	Region    optText  `json:"region"`
	Latitude  optFloat `json:"latitude"`
	Longitude optFloat `json:"longitude"`
	Status    optText  `json:"status"`
	Deleted   bool     `json:"deleted"`
	Depth     lenInt   `json:"depth"`
	Cached    optBool  `json:"cached"`
	CreatedAt lenTime  `json:"created_at"`
	UpdatedAt lenTime  `json:"updated_at"`
	CachedAt  lenTime  `json:"cached_at"`
}

// wireSearch is a search. Queries is a pointer so that a queries the API sent,
// whatever its type, shows apart from one it left out or sent as null.
type wireSearch struct {
	wireSearchBase

	Queries *[]wireQuery `json:"queries"`
}

type wireSummary struct {
	wireSearchBase

	Terms []string `json:"terms"`
}

type wirePage struct {
	Results []wireSummary `json:"results"`
	Total   lenInt        `json:"total"`
	Page    lenInt        `json:"page"`
}

type wireAccount struct {
	ID             optText `json:"id"`
	Name           string  `json:"name"`
	Email          string  `json:"email"`
	PlanType       string  `json:"plan_type"`
	Credits        lenInt  `json:"credits"`
	WebCredits     lenInt  `json:"web_credits"`
	APICredits     lenInt  `json:"api_credits"`
	CreditsResetAt lenTime `json:"credits_reset_at"`
	RegisteredAt   lenTime `json:"registered_at"`
}

// wireWebhook is a v1.1 webhook body: the search, and the envelope's fields.
type wireWebhook struct {
	wireSearch

	EventID     presentText `json:"event_id"`
	EventType   optText     `json:"event_type"`
	Environment optText     `json:"environment"`
}

// unmarshalWire decodes a JSON object body into a wire type. A body that is
// empty, isn't UTF-8, doesn't start with an object (a byte order mark included)
// or isn't one complete JSON value is refused; a field of the wrong type is
// skipped, as encoding/json does.
func unmarshalWire(body []byte, wire any) error {
	if len(body) == 0 {
		return errors.Join(errDecode, errors.New("empty body"))
	}
	if !utf8.Valid(body) {
		return errors.Join(errDecode, errors.New("body isn't UTF-8"))
	}
	if !startsWithObject(body) {
		return errors.Join(errDecode, errors.New("the body isn't a JSON object"))
	}
	err := json.Unmarshal(body, wire)
	var typeErr *json.UnmarshalTypeError
	if err != nil && !errors.As(err, &typeErr) {
		return errors.Join(errDecode, err)
	}
	return nil
}

// startsWithObject reports whether the first byte after JSON whitespace opens
// an object.
func startsWithObject(body []byte) bool {
	for _, b := range body {
		switch b {
		case ' ', '\t', '\n', '\r':
		default:
			return b == '{'
		}
	}
	return false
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
		deleted:   w.Deleted,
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

func mapResults(wire []wireResult) []Result {
	out := make([]Result, len(wire))
	for i := range wire {
		w := &wire[i]
		position := make([]int, len(w.Position))
		for j, p := range w.Position {
			position[j] = int(p.n)
		}
		out[i] = Result{
			Question:             w.Question,
			Position:             position,
			AnswerExcerpt:        w.AnswerExcerpt.ptr(),
			AnswerHref:           w.AnswerHref.ptr(),
			AnswerPageTitle:      w.AnswerPageTitle.ptr(),
			AiOverview:           w.AiOverview,
			AiOverviewHrefs:      orEmpty(w.AiOverviewHrefs),
			AiOverviewPageTitles: orEmpty(w.AiOverviewPageTitles),
			Results:              mapResults(w.Results),
		}
	}
	return out
}

func mapQueries(wire []wireQuery) []Query {
	out := make([]Query, len(wire))
	for i := range wire {
		w := &wire[i]
		out[i] = Query{
			Term:             w.Term,
			Status:           QueryStatus(w.Status),
			LanguageFallback: w.LanguageFallback.ptr(),
			RegionFallback:   w.RegionFallback.ptr(),
			Results:          mapResults(w.Results),
		}
	}
	return out
}

// search maps a decoded wire search to the public model.
func (w *wireSearch) search(meta *ResponseMeta) (*Search, error) {
	common, err := w.common("search")
	if err != nil {
		return nil, err
	}
	var queries []wireQuery
	if w.Queries != nil {
		queries = *w.Queries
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
		Queries:     mapQueries(queries),
		Meta:        meta,

		queriesSent: w.Queries != nil,
	}, nil
}

// readSearch decodes a search body.
func readSearch(body []byte, meta *ResponseMeta) (*Search, error) {
	var wire wireSearch
	if err := unmarshalWire(body, &wire); err != nil {
		return nil, err
	}
	return wire.search(meta)
}

// readAccount decodes the account body.
func readAccount(body []byte, meta *ResponseMeta) (*Account, error) {
	var wire wireAccount
	if err := unmarshalWire(body, &wire); err != nil {
		return nil, err
	}
	if !wire.ID.ok {
		return nil, errors.Join(errDecode, errors.New("the response has no account id"))
	}
	return &Account{
		ID:                wire.ID.s,
		Name:              wire.Name,
		Email:             wire.Email,
		PlanType:          PlanType(wire.PlanType),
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
	if err := unmarshalWire(body, &wire); err != nil {
		return nil, err
	}
	results := make([]SearchSummary, len(wire.Results))
	for i := range wire.Results {
		w := &wire.Results[i]
		common, err := w.common("search")
		if err != nil {
			return nil, err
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
// body, which has no event_id, is normalised on a JSON tree first.
func readWebhook(raw []byte) (*WebhookEvent, error) {
	var wire wireWebhook
	if err := unmarshalWire(raw, &wire); err != nil {
		return nil, err
	}
	if !wire.ID.ok || (wire.EventID.present && !wire.EventID.isString) {
		return nil, errWebhookBody
	}
	if !wire.EventID.present {
		return readWebhookV1(raw)
	}
	search, err := wire.search(nil)
	if err != nil {
		return nil, err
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

// readWebhookV1 normalises a v1 body on a JSON tree, and decodes the result.
func readWebhookV1(raw []byte) (*WebhookEvent, error) {
	tree, err := parseJSON(raw)
	if err != nil {
		return nil, err
	}
	body, err := requireObject(tree)
	if err != nil {
		return nil, err
	}
	normalised, err := normaliseV1(body)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(normalised)
	if err != nil {
		return nil, errors.Join(errWebhookBody, err)
	}
	search, err := readSearch(data, nil)
	if err != nil {
		return nil, err
	}
	return &WebhookEvent{Format: WebhookFormatV1, Search: *search}, nil
}
