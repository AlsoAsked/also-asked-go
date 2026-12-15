package alsoasked

import (
	"fmt"
	"iter"
	"time"
)

// Search is a search with its queries, as GetSearch, PerformSearch, StartSearch
// and WaitForSearch return it and as a webhook event carries it.
//
// Fields the API can send as null are pointers, nil when null or missing. A
// timestamp decodes only from an RFC 3339 date-time with Z or an offset, in
// UTC; any other form counts as missing: nil, or the Unix epoch where the field
// isn't a pointer. The JSON tags are the API's wire names, except that
// Coordinates is one field, coordinates, in place of the wire's latitude and
// longitude, and Meta is never serialised.
type Search struct {
	// ID is the search ID.
	ID string `json:"id"`
	// Language is the search language; nil on a deleted search.
	Language *Language `json:"language,omitzero"`
	// Region is the search region; nil on a deleted search.
	Region *Region `json:"region,omitzero"`
	// Coordinates are the coordinates the search was made for; nil unless the API
	// sent both a latitude and a longitude.
	Coordinates *Coordinates `json:"coordinates,omitzero"`
	// Status is the raw search status; nil on a deleted search. Use
	// [Search.IsComplete] rather than comparing it with a list of constants,
	// because the server can add statuses.
	Status *SearchStatus `json:"status,omitzero"`
	// Deleted is true for a deleted search; [Search.IsDeleted] says the same.
	Deleted bool `json:"deleted,omitzero"`
	// Depth is the search depth, 1 to 3; nil on a deleted search.
	Depth *int `json:"depth,omitzero"`
	// Cached is true when every term came from stored results; nil on a deleted
	// search.
	Cached *bool `json:"cached,omitzero"`
	// CreatedAt is when the search was created.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when the search last changed; on a deleted search, when it was
	// deleted.
	UpdatedAt time.Time `json:"updated_at"`
	// CachedAt is when the stored results were made; nil when the search used none.
	CachedAt *time.Time `json:"cached_at,omitzero"`
	// Queries holds one query per unique term, empty while the search runs and on a
	// deleted search. Match queries to terms by [Query.Term], not by index: the
	// server trims terms and merges those that become equal. It refuses
	// identical terms instead, with an [*APIError] matching [ErrValidation].
	Queries []Query `json:"queries"`
	// Meta is the response metadata of the call that returned the search; nil on a
	// search parsed from a webhook.
	Meta *ResponseMeta `json:"-"`

	// queriesSent is true when the API sent queries, which IsComplete reads for a
	// status it doesn't know.
	queriesSent bool
}

// IsComplete reports whether the search is complete: its status is success,
// no_results or error, or, for a status this version doesn't know, the API sent
// its queries. [SearchStatusQueueing], [SearchStatusPending],
// [SearchStatusRunning] and [SearchStatusFetching] are never complete, even
// with queries. A complete search can still hold failed queries.
func (s *Search) IsComplete() bool {
	if s.Status != nil {
		switch *s.Status {
		case SearchStatusSuccess, SearchStatusNoResults, SearchStatusError:
			return true
		case SearchStatusQueueing, SearchStatusPending, SearchStatusRunning, SearchStatusFetching:
			return false
		}
	}
	return s.queriesSent
}

// IsDeleted reports whether the search was deleted.
func (s *Search) IsDeleted() bool {
	return s.Deleted
}

// ResultsDepthFirst returns every result of every query in pre-order: each
// question, then its children, so printing every question is one loop.
func (s *Search) ResultsDepthFirst() iter.Seq[*Result] {
	return func(yield func(*Result) bool) {
		for i := range s.Queries {
			if !walkResults(s.Queries[i].Results, yield) {
				return
			}
		}
	}
}

// walkResults yields results and their descendants in pre-order; it returns
// false once yield does.
func walkResults(results []Result, yield func(*Result) bool) bool {
	for i := range results {
		result := &results[i]
		if !yield(result) || !walkResults(result.Results, yield) {
			return false
		}
	}
	return true
}

// SearchSummary is a search history item, as ListSearches and IterateSearches
// return it: the search without its queries, with its terms. The API reference
// calls this schema Search.
type SearchSummary struct {
	// ID is the search ID.
	ID string `json:"id"`
	// Language is the search language; nil on a deleted search.
	Language *Language `json:"language,omitzero"`
	// Region is the search region; nil on a deleted search.
	Region *Region `json:"region,omitzero"`
	// Coordinates are the coordinates the search was made for; nil unless the API
	// sent both a latitude and a longitude.
	Coordinates *Coordinates `json:"coordinates,omitzero"`
	// Status is the raw search status; nil on a deleted search.
	Status *SearchStatus `json:"status,omitzero"`
	// Deleted is true for a deleted search; [SearchSummary.IsDeleted] says the
	// same.
	Deleted bool `json:"deleted,omitzero"`
	// Depth is the search depth, 1 to 3; nil on a deleted search.
	Depth *int `json:"depth,omitzero"`
	// Cached is true when every term came from stored results; nil on a deleted
	// search.
	Cached *bool `json:"cached,omitzero"`
	// CreatedAt is when the search was created.
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt is when the search last changed; on a deleted search, when it was
	// deleted.
	UpdatedAt time.Time `json:"updated_at"`
	// CachedAt is when the stored results were made; nil when the search used none.
	CachedAt *time.Time `json:"cached_at,omitzero"`
	// Terms are the search's terms, in the order they were sent.
	Terms []string `json:"terms"`
}

// IsDeleted reports whether the search was deleted. IterateSearches yields
// deleted searches too.
func (s *SearchSummary) IsDeleted() bool {
	return s.Deleted
}

// SearchPage is one page of the search history, newest first.
type SearchPage struct {
	// Results are the page's searches.
	Results []SearchSummary `json:"results"`
	// Total is the number of searches in the search history.
	Total int64 `json:"total"`
	// Page is the page number, from 1.
	Page int64 `json:"page"`
	// Meta is the response metadata; its RateLimit paces a long walk of the search
	// history.
	Meta *ResponseMeta `json:"-"`
}

// Query is the result of one term of a search.
type Query struct {
	// Term is the term as the server stored it: trimmed of whitespace and invisible
	// characters at the start and end. Trim your terms before matching queries to
	// them.
	Term string `json:"term"`
	// Status is the raw query status; "" when the API sent none, as a v1 webhook
	// body does for a query without results. Use [Query.IsSuccess] rather than
	// comparing it with a list of constants.
	Status QueryStatus `json:"status"`
	// LanguageFallback is true when the server searched the region's default
	// language instead; nil when the API didn't say.
	LanguageFallback *bool `json:"language_fallback,omitzero"`
	// RegionFallback is true when the server searched the language's default region
	// instead; nil when the API didn't say.
	RegionFallback *bool `json:"region_fallback,omitzero"`
	// Results are the term's questions. Status and IsSuccess are the only signals
	// for why it is empty, and a successful query can still have none.
	Results []Result `json:"results"`
}

// IsSuccess reports whether the query's status is success. A successful query
// can still have no results.
func (q *Query) IsSuccess() bool {
	return q.Status == QueryStatusSuccess
}

// ResultsDepthFirst returns the query's results in pre-order: each question,
// then its children.
func (q *Query) ResultsDepthFirst() iter.Seq[*Result] {
	return func(yield func(*Result) bool) {
		walkResults(q.Results, yield)
	}
}

// Result is one question ("People also ask") and the questions found under it.
type Result struct {
	// Question is the question.
	Question string `json:"question"`
	// Position is the question's place in the tree, one index per level, from 1.
	Position []int `json:"position"`
	// AnswerExcerpt is the answer's text; nil when the API sent none.
	AnswerExcerpt *string `json:"answer_excerpt,omitzero"`
	// AnswerHref is the URL of the answer's page; nil when the API sent none.
	AnswerHref *string `json:"answer_href,omitzero"`
	// AnswerPageTitle is the title of the answer's page; nil when the API sent
	// none.
	AnswerPageTitle *string `json:"answer_page_title,omitzero"`
	// AiOverview is true when the answer is an AI overview.
	AiOverview bool `json:"ai_overview,omitzero"`
	// AiOverviewHrefs are the URLs the AI overview cites.
	AiOverviewHrefs []string `json:"ai_overview_hrefs"`
	// AiOverviewPageTitles are the titles of the pages the AI overview cites.
	AiOverviewPageTitles []string `json:"ai_overview_page_titles"`
	// Results are the questions found under this one.
	Results []Result `json:"results"`
}

// ResultsDepthFirst returns this result's children and their descendants in
// pre-order, without the result itself.
func (r *Result) ResultsDepthFirst() iter.Seq[*Result] {
	return func(yield func(*Result) bool) {
		walkResults(r.Results, yield)
	}
}

// Account is the account the API key belongs to. Its fmt forms leave out Email
// and Name.
type Account struct {
	// ID is the account ID.
	ID string `json:"id"`
	// Name is the account holder's name.
	Name string `json:"name"`
	// Email is the account's email address.
	Email string `json:"email"`
	// PlanType is the account's plan.
	PlanType PlanType `json:"plan_type"`
	// Credits are the spendable credits: PlanCredits plus PayAsYouGoCredits.
	Credits int64 `json:"credits"`
	// PlanCredits are the plan's credits (wire name web_credits), which reset at
	// CreditsResetAt.
	PlanCredits int64 `json:"web_credits"`
	// PayAsYouGoCredits are the pay-as-you-go credits (wire name api_credits),
	// which don't reset.
	PayAsYouGoCredits int64 `json:"api_credits"`
	// CreditsResetAt is when the plan's credits next reset.
	CreditsResetAt time.Time `json:"credits_reset_at"`
	// RegisteredAt is when the account was registered.
	RegisteredAt time.Time `json:"registered_at"`
	// Meta is the response metadata of the call that returned the account.
	Meta *ResponseMeta `json:"-"`
}

// Format writes the account for the fmt verbs (%v, %+v, %#v and %s) without its
// Email and Name, whether it is printed as a value, through a pointer, in a
// slice or in a struct field.
func (a Account) Format(f fmt.State, verb rune) {
	reset, registered := a.CreditsResetAt.Format(time.RFC3339), a.RegisteredAt.Format(time.RFC3339)
	switch {
	case verb == 'v' && f.Flag('#'):
		_, _ = fmt.Fprintf(f, "alsoasked.Account{ID:%q, PlanType:%q, Credits:%d, PlanCredits:%d, "+
			"PayAsYouGoCredits:%d, CreditsResetAt:%q, RegisteredAt:%q}",
			a.ID, string(a.PlanType), a.Credits, a.PlanCredits, a.PayAsYouGoCredits, reset, registered)
	case f.Flag('+'):
		_, _ = fmt.Fprintf(f, "{ID:%s PlanType:%s Credits:%d PlanCredits:%d PayAsYouGoCredits:%d "+
			"CreditsResetAt:%s RegisteredAt:%s}",
			a.ID, a.PlanType, a.Credits, a.PlanCredits, a.PayAsYouGoCredits, reset, registered)
	default:
		_, _ = fmt.Fprintf(f, "{%s %s %d %d %d %s %s}",
			a.ID, a.PlanType, a.Credits, a.PlanCredits, a.PayAsYouGoCredits, reset, registered)
	}
}

// Coordinates are a latitude and longitude in degrees. As a search input they
// make the API search from that place; the server checks the ranges, and the
// SDK rejects NaN and infinities.
type Coordinates struct {
	// Latitude in degrees, -90 to 90.
	Latitude float64 `json:"latitude"`
	// Longitude in degrees, -180 to 180.
	Longitude float64 `json:"longitude"`
}

// RateLimit is the rate-limit window of a response, from its X-RateLimit-*
// headers.
type RateLimit struct {
	// Limit is the number of requests the window allows.
	Limit int64 `json:"limit"`
	// Remaining is the number of requests left in the window.
	Remaining int64 `json:"remaining"`
	// ResetAt is when the window ends. It isn't a retry time: after a 429, wait for
	// the error's RetryAfter.
	ResetAt time.Time `json:"reset_at"`
}

// FieldError is one validation failure of a 422 response, in
// [APIError.FieldErrors].
type FieldError struct {
	// Field is the wire name of the input, such as terms.3 or notify_webhooks; nil
	// when the API named none.
	Field *string `json:"field,omitzero"`
	// Message says what is wrong with the input.
	Message string `json:"message"`
}

// ResponseMeta is the metadata of a response: the IDs to give support, the
// credits and the rate limit. On PerformSearch and WaitForSearch it is the last
// response's, with IdempotencyKey and Replayed from the POST. A header that is
// missing, sent more than once or unusable counts as absent: its field is "" or
// nil.
type ResponseMeta struct {
	// RequestID is the X-Request-Id header; "" when the response had none.
	RequestID string `json:"request_id,omitzero"`
	// RayID is the CF-Ray header, or an error response's Cloudflare JSON ray_id
	// when it is a non-empty string without a comma and no usable header was
	// sent; "" when the response had neither.
	RayID string `json:"ray_id,omitzero"`
	// Credits is the X-AlsoAsked-Credits header, the credits left; nil when the
	// response had none.
	Credits *int64 `json:"credits,omitzero"`
	// RateLimit is the rate-limit window; nil when any of its headers is missing.
	RateLimit *RateLimit `json:"rate_limit,omitzero"`
	// IdempotencyKey is the key POST /search was sent with; "" for other calls.
	IdempotencyKey string `json:"idempotency_key,omitzero"`
	// Replayed is true when POST /search returned the search an earlier request
	// with the same key created, without charging again: the
	// Idempotent-Replayed header, trimmed, is true in any case. It is false for
	// any other value and on calls that sent no POST; PerformSearch's polls carry
	// the POST's value.
	Replayed bool `json:"replayed,omitzero"`
}

// WebhookEvent is a verified webhook delivery, as [VerifyWebhook] and
// [VerifyWebhookRequest] return it.
type WebhookEvent struct {
	// EventID identifies the event; the same on every retry of a delivery, so
	// deduplicate on it. Nil for a v1 body.
	EventID *string `json:"event_id,omitzero"`
	// Format is the body format, v1.1 or v1. The SDK derives it (v1.1 when the
	// body has an event_id), so its JSON name is the SDK's own.
	Format WebhookFormat `json:"format"`
	// Type is the signed body's event type (wire name event_type); nil for a v1
	// body. Branch on Search.Status, not on it.
	Type *WebhookEventType `json:"event_type,omitzero"`
	// Environment is the API the search was made on; nil for a v1 body. Ignore
	// events from the environment your app isn't set up for, because one signing
	// key signs both.
	Environment *Environment `json:"environment,omitzero"`
	// Search is the search the event is about, as GetSearch would return it,
	// without Meta.
	Search Search `json:"search"`
}

// SearchInputs are the terms and options a POST /search was sent with, in
// [SearchOutcomeUnknownError].
type SearchInputs struct {
	// Terms are the terms as sent, in order.
	Terms []string `json:"terms"`
	// Options are the options the call passed, as sent. Its IdempotencyKey is
	// always "": the key is the error's IdempotencyKey.
	Options SearchOptions `json:"options"`
}
